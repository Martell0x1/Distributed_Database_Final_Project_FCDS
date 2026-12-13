# RoachBank: A Distributed Banking Transfer System on CockroachDB

**Course:** Distributed Database Systems, Fall 2026, Faculty of Computers and Data Sciences, Alexandria University

**Professor:** Dr. Hatem · **TAs:** Eng. Zeina Sherif, Eng. Aly Sewelam

**Topic:** Simple banking transfer system

**Repository:** <https://github.com/Martell0x1/Distributed_Database_Final_Project_FCDS>

| # | Team member | Student ID |
|---|---|---|
| 1 | | |
| 2 | | |
| 3 | | |
| 4 | | |
| 5 | | |
| 6 | | |

---

## 1. Overview

RoachBank is a small banking back end exposed as a REST API. Customers open
accounts, deposit and withdraw money, and transfer money between accounts. The
data lives in a **4-node CockroachDB v23.1 cluster**. Every piece of data is
stored as three Raft replicas, so the system keeps working when any single node
fails.

The project requirements and where each one is met:

| Requirement | Where it is met |
|---|---|
| Schema designed for a distributed DB | Section 3: random UUID keys, hash-sharded time index, `STORING` indexes, pre-split ranges, constraints as invariants |
| 2-4 nodes | 4 nodes (`docker-compose.yaml`), replication factor 3 |
| Retry on failed serialization | Section 4.1: `internal/database/retry.go` |
| Idempotent sends | Section 4.2: `Idempotency-Key` on every write, exactly-once semantics |
| Connection failover | Section 4.3: HAProxy readiness checks, multi-host DSN, pool recycling |
| Load test, all nodes utilised | Section 5.2: per-node SQL/KV metrics during load |
| Take a node down while running | Sections 5.3-5.5: SIGKILL, graceful drain, HAProxy failure; 0 failed requests |
| Multiple insertions at the same time | Section 5.1: concurrent bulk inserts, same-email and same-key races |

## 2. Architecture

![System architecture](architecture.png)

* **Clients** (the `loadtest` tool, `curl`, ...) talk HTTP/JSON to the API and
  attach an `Idempotency-Key` to every write.
* **The RoachBank API** (Go 1.25, `net/http`, `pgx/v5` connection pool) applies
  the schema at startup and runs every database operation through a retry loop.
* **HAProxy 3.4** balances SQL connections round-robin across the nodes. Its
  health check is CockroachDB's readiness endpoint (`/health?ready=1`), so a node
  that is starting, draining or dead receives no traffic.
* **CockroachDB v23.1.30**: four nodes started with
  `--join=cockroach1,...,cockroach4`. The data is split into ranges of roughly
  512 MiB. Each range has three replicas on different nodes, kept in sync with
  Raft. One replica, the *leaseholder*, serves reads and coordinates writes. A
  write commits when a Raft quorum (2 of 3) has persisted it.

Because every range needs only 2 of its 3 replicas to keep working, the cluster
survives the loss of any one node. With four nodes and three replicas per range,
the cluster can also re-create the missing replicas on the surviving nodes if a
node stays down (after `server.time_until_store_dead`, 5 minutes by default).

## 3. Database schema

![Entity-relationship diagram](erd.png)

| Table | Purpose |
|---|---|
| `customers` | Bank customers; `email` is unique |
| `accounts` | One balance per account (`DECIMAL(19,4)`, `CHECK (balance >= 0)`) |
| `transfers` | One row per transfer; `idempotency_key` is unique |
| `account_transactions` | Append-only ledger: `debit`/`credit` rows per transfer, `deposit`/`withdrawal` rows with their own idempotency key |

The full DDL is in `src/migrations/001_initial_schema.sql`. Every statement
there is idempotent, so the API applies it on every start.

### 3.1 Design decisions for a distributed database

1. **Random UUID primary keys (`gen_random_uuid()`).** CockroachDB stores rows
   sorted by primary key and splits the key space into ranges. A sequential key
   (`SERIAL`, a timestamp) would send every new row to the last range, so a
   single leaseholder node would absorb all inserts (a hotspot). Random UUIDs
   spread inserts uniformly over all ranges and therefore over all nodes.
   Entities created with an idempotency key get a UUID *derived from the key*
   (SHA-256, formatted as UUIDv4). These are just as random, and they make
   duplicate inserts collide on the primary key (Section 4.2).

2. **Hash-sharded index for time-ordered access.** Listing recent transfers
   needs an index on `created_at`, which increases monotonically. It is declared
   `USING HASH`, so CockroachDB prefixes the index key with a hash bucket and
   spreads consecutive timestamps over 16 ranges instead of one.

3. **Covering secondary indexes (`STORING`).** For example,
   `account_transactions (account_id, created_at DESC) STORING (...)` answers
   "latest ledger entries of an account" with a single range scan. No second
   lookup into the primary index is needed, and that primary index may have its
   leaseholder on a different node.

4. **Invariants are constraints, not application code.** No negative balances
   (`CHECK`), positive amounts, no self-transfer, one transfer per idempotency
   key (`UNIQUE`), and foreign keys between all tables. Several API instances
   connected to different gateway nodes can race freely. The serializable
   transaction plus the constraint guarantees that the invariant holds.

5. **Exact money arithmetic.** `DECIMAL(19,4)` in the database and decimal
   strings in JSON. No `float64` is ever involved.

6. **Ledger plus balance.** The balance is denormalised on `accounts` for O(1)
   reads, and every change also writes a ledger row in the same transaction.
   `GET /stats` checks in one consistent snapshot that the sum of all balances
   equals total deposits minus withdrawals.

7. **Replication and pre-splitting** (`002_distribute_ranges.sql`).
   `num_replicas = 3` is set explicitly on the database. The three hot tables
   are pre-split at UUID boundaries `40.., 80.., c0..` and `SCATTER`ed, so from
   the first second their leaseholders are spread over the nodes instead of
   waiting for load-based splitting.

Leaseholder placement of the `roachbank` ranges at test time
(`scripts/cluster_status.sh`):

| node | 1 | 2 | 3 | 4 |
|---|---|---|---|---|
| roachbank leaseholders | 2 | 6 | 3 | 4 |

## 4. Handling failed transactions

### 4.1 Retrying serialization failures

CockroachDB runs every transaction at `SERIALIZABLE` isolation. When two
transactions conflict in a way that cannot be serialised, one of them is aborted
with SQLSTATE **40001**. Examples are `RETRY_SERIALIZABLE`,
`RETRY_WRITE_TOO_OLD`, and `ABORT_REASON_*` after a deadlock or a push. Retrying
it is the client's job (see the *Transaction Retry Error Reference*).

`database.ExecuteTx` wraps the whole transaction in `database.Retry`:

```go
func ExecuteTx(ctx context.Context, pool *pgxpool.Pool, fn func(ctx context.Context, tx pgx.Tx) error) error {
    return Retry(ctx, func(ctx context.Context) error {
        tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
        if err != nil { return err }
        defer rollback(tx)
        if err := fn(ctx, tx); err != nil { return err }
        return tx.Commit(ctx)
    })
}
```

`Retry` classifies each error (`Classify`) and only repeats transient ones:

| Error | Class | Action |
|---|---|---|
| `40001` serialization failure | Serialization | retry the whole transaction |
| `40003` statement completion unknown (ambiguous commit) | Ambiguous | retry (safe because writes are idempotent) |
| `08xxx`, `57P01` admin shutdown, `57P02`, `57P03`, EOF, connection reset/refused, broken pipe | Connection | retry on a fresh pooled connection |
| attempt exceeded its 6 s deadline (stuck on a dead node) | Timeout | retry |
| constraint violations, not found, insufficient funds, ... | business | **never** retried; mapped to 4xx |

The retry policy works like this:

* Up to 15 attempts.
* Exponential backoff starting at 20 ms and capped at 2 s, with *full jitter*,
  so a crowd of conflicting clients does not retry in lock-step.
* Each attempt has its own 6 s deadline, inside a 25 s per-request deadline.

The counters are exposed on `GET /metrics`, which is how the test results below
report retries.

**Reducing the number of retries.** The transfer transaction does the debit,
the credit, the `transfers` insert and both ledger inserts in **one SQL
statement**, using data-modifying CTEs. Row locks are therefore held only for
one statement plus `COMMIT`. A first version used `SELECT ... FOR UPDATE`
followed by four statements. Under the same load, that version spent an
average of 2.6 s waiting on locks. The single-statement version cut median
latency from 440 ms to 300 ms. The insufficient-funds case needs no extra read:
the `CHECK (balance >= 0)` aborts the statement, and the error (`23514`) is
mapped to HTTP 422.

### 4.2 Idempotent sends

Retrying is only safe if running an operation twice has the same effect as
running it once. This is not just about clients double-clicking. When a
connection dies during `COMMIT`, the client cannot know whether the commit
happened: this is the *ambiguous result*, `40003` or a plain connection error.
Our retry loop resends in that situation, so the operation **must** be
idempotent.

Every money movement requires an `Idempotency-Key` header:

1. Inside the transaction, the first statement looks up the key
   (`transfers.idempotency_key` / `account_transactions.idempotency_key`, both
   `UNIQUE`). If it exists and the payload matches, the stored result is
   returned with `200 OK` and `Idempotent-Replayed: true`. If the payload
   differs, the API returns `409 Conflict`.
2. Otherwise the transfer is executed. The row's primary key is derived from the
   key.
3. If two requests with the same key race, both may miss the lookup. One then
   fails on the unique or primary key (`23505`) or gets a `40001`. The loser
   re-runs the transaction, finds the winner's row, and returns it as a replay.

Customers and accounts accept an optional key in the same way: the row id is
derived from the key. Email uniqueness is enforced independently by the
`customers_email_key` constraint, which returns `409`.

Because every write is idempotent, **the client can also resend safely**. The
`loadtest` client resends with the same key on any 5xx or network error. The
API answers `503 + Retry-After` only when its own retries are exhausted.

### 4.3 Connection failover

Failover is handled at three layers:

1. **HAProxy** (`haproxy/haproxy.cfg`):
    * `option httpchk GET /health?ready=1` on port 8080, checked every 2 s; a
     node is marked down after 2 failures. A draining node returns 503, so new
     sessions stop going to it before it exits.
    * `on-marked-down shutdown-sessions` closes the open sessions of a dead
     node. Clients get an immediate connection error instead of hanging until a
     TCP timeout.
    * Addresses are re-resolved through Docker DNS (`resolvers docker`,
     `init-addr last,libc,none`), so HAProxy starts even if a node is down and
     picks it up again after a restart.
2. **Multi-host connection string**:
   `postgresql://root@haproxy:26257,cockroach1:26257,...,cockroach4:26257/roachbank`.
   pgx tries the hosts in order when it opens a connection. If HAProxy itself
   fails, new connections go straight to the nodes.
3. **Pool and retry loop**:
    * Broken connections are discarded by the pool, and the retry loop re-runs
     the operation on a fresh connection.
    * `HealthCheckPeriod = 5s` prunes dead idle connections.
    * `MaxConnLifetime = 5m ± 1m` jitter recycles connections. This rebalances
     the pool onto nodes that come back after a failure.

The nodes run with `stop_grace_period: 60s`, so `docker stop` lets CockroachDB
drain (transfer its leases away and finish in-flight SQL) instead of being
SIGKILLed after Docker's default 10 s.

## 5. Testing and results

`src/cmd/loadtest` is a purpose-built Go load generator. It runs inside the
Compose network via `scripts/loadtest.sh`. Each run has these phases:

1. **Concurrent insertions** (Section 5.1).
2. **Transfer load.** *W* workers move random amounts between random accounts
   for a fixed duration. 10% of successful transfers are immediately resent with
   the same key and must come back as replays of the same transfer id. Each
   second, the tool prints committed/s, failed/s, resends, and p50/p99 latency.
3. **Invariant checks:**
    * The sum of the test accounts' balances is unchanged.
    * Rows in `transfers` created during the run equal the number of distinct
     successful keys (exactly-once).
    * `GET /stats` reports a consistent global ledger.
4. **Per-node utilisation.** Before and after the run, the tool connects to
   *each* node directly and reads `crdb_internal.node_metrics`:
    * `sql.query.count`: SQL statements for which the node was the gateway.
    * `sql.txn.commit.count`: committed transactions.
    * `exec.success`: KV batches executed as leaseholder.
    * `replicas.leaseholders`.
    * CPU.

**Test environment.** All 4 nodes, HAProxy, the API and the load generator run
on **one laptop**: 8 cores and 7.5 GB RAM, of which about 4 GB was in swap
during the tests. Disk fsync p99 was about 110 ms and Raft log-commit p99 was
about 340 ms (from `storage.wal.fsync.latency`). Every committed transfer needs
several Raft round trips that each wait for an fsync, so absolute throughput
(50-65 transfers/s) is bounded by this disk, not by CPU (15-22% per node). On
separate machines with SSDs the same code would be much faster. The point of the
tests is *correctness and availability under failure*, and the relative
behaviour of the nodes.

Raw outputs of every run are in `results/`.

### 5.1 Concurrent insertions

Every run starts with these three tests:

| Test | Result |
|---|---|
| 1000 customers + 1000 accounts + 1000 deposits created by 48 concurrent workers | done in 14.8 s, all succeeded |
| 20 simultaneous inserts with the **same email**, different keys | **1 created, 19 rejected (409)** |
| 20 simultaneous sends with the **same idempotency key** | **1 created, 19 replayed, 1 distinct id** |

The unique constraint, evaluated in serializable transactions across different
gateway nodes, admits exactly one winner. Idempotent races converge on a single
row.

### 5.2 Load test and node utilisation

`scripts/loadtest.sh -accounts 1000 -workers 48 -duration 60s`
(`results/load1000.txt`):

| Metric | Value |
|---|---|
| Successful transfers | 3,997 (64.7/s) |
| Failed requests | **0** |
| Duplicate resends detected as replays | 378 / 378 |
| Latency p50 / p95 / p99 | 626 / 1239 / 1848 ms |
| Server-side retries (serialization / timeout) | 72 / 9 |
| Invariants (money conserved, exactly-once, ledger consistent) | **all PASS** |

| Node | SQL statements (gateway) | Share of SQL | Commits | KV batches (leaseholder) | CPU |
|---|---|---|---|---|---|
| 1 | 8,440 | 26.9% | 1,980 | 49,519 | 18.0% |
| 2 | 6,517 | 20.8% | 1,547 | 13,873 | 13.8% |
| 3 | 11,308 | 36.1% | 2,669 | 45,488 | 19.5% |
| 4 | 5,085 | 16.2% | 1,200 | 32,811 | 14.5% |

All four nodes do real work in both layers:

* **SQL gateway layer.** HAProxy spreads connections round-robin, so every node
  parses, plans and coordinates transactions. The shares are not exactly 25%
  because pooled connections are long-lived and busy ones run more statements.
  In the shorter baseline run (`results/baseline.txt`, 100 accounts) the shares
  were 24.2 / 30.1 / 24.0 / 21.6%.
* **KV / storage layer.** Every node serves KV batches as leaseholder for its
  share of the pre-split, scattered ranges, and every node stores replicas of
  all tables.

### 5.3 Stress test: node crash (SIGKILL) under load

`scripts/node_failure_test.sh cockroach2 kill`: 500 accounts, 32 workers, 90 s.
`cockroach2` (node 3) is killed at t≈20 s and restarted at t≈70 s
(`results/node_failure_kill_full.txt`).

![Throughput during failures](failover_timelines.png)

| Metric | Value |
|---|---|
| Successful transfers | 5,625 (62.1/s) |
| **Failed requests seen by the client** | **0** |
| Client resends needed | 0 |
| Duplicate resends detected | 536 / 536 |
| Server-side retries | 11 connection, 12 timeout, 1 ambiguous commit, 55 serialization |
| Invariants | **all PASS** |

What happened:

* For about **4-5 s** after the kill, throughput dropped to zero. Requests whose
  ranges had their lease on node 3 had to wait until node 3's liveness record
  expired (TTL 9 s in v23.1, counted from the node's last heartbeat) and a
  surviving replica acquired the lease through Raft. Those requests were not lost: they timed out per attempt or got
  connection errors and were retried by the API.
* Within 6 s, throughput was back to the pre-failure level and stayed there with
  3 of 4 nodes. HAProxy marked `cockroach2` down
  (`MAINT (resolution)`) and redistributed sessions to the other nodes.
* The **ambiguous commit** retry is the interesting case. A transaction's
  `COMMIT` was in flight when the node died. The retry found the transfer's
  idempotency key already committed and returned it as a replay. Without
  idempotency, this would have been either a lost or a duplicated transfer.
* When the node restarted, it rejoined automatically, caught up through Raft,
  and was marked up by HAProxy again. Leases flow back to it gradually through
  CockroachDB's lease rebalancing, and pooled connections return to it as they
  are recycled.

### 5.4 Stress test: graceful node shutdown under load

`scripts/node_failure_test.sh cockroach4 stop`: 75 s, `cockroach4` (node 4)
receives SIGTERM at t≈15 s (`results/node_failure_stop_full.txt`).

| Metric | Value |
|---|---|
| Successful transfers | 4,269 (56.6/s) |
| Failed requests | **0** |
| Lowest 1-second throughput | 30/s (no zero-throughput second) |
| Latency p50 / p99 / max | 463 / 1565 / 3379 ms |
| Invariants | **all PASS** |

When draining, the node:

1. Reports *not ready*, so HAProxy stops sending it new sessions.
2. Transfers its leases to other replicas while it can still serve them.
3. Lets in-flight statements finish.
4. Closes its client connections with `57P01 admin_shutdown`, which the API
   retries on another node.

So no request waits for lease expiry. With Docker's default 10 s stop timeout,
the node was SIGKILLed before it finished draining and a 3 s stall appeared. Our
first run showed exactly that, which is why we set `stop_grace_period: 60s`.

### 5.5 Stress test: load balancer failure

`scripts/node_failure_test.sh cockroach-haproxy kill`: HAProxy is killed at
t≈11 s and restarted at t≈43 s (`results/haproxy_failure_full.txt`).

| Metric | Value |
|---|---|
| Successful transfers | 2,581 (56.5/s) |
| Failed requests | **0** |
| Server-side connection retries | 32 |
| Invariants | **all PASS** |

Every connection through HAProxy broke at once. The API retried each affected
transaction on a new connection. Because the connection string lists the nodes
after `haproxy`, the new connections went directly to `cockroach1`. Throughput
shows no visible dip (bottom panel of the figure).

### 5.6 Contention test: hot accounts

`scripts/loadtest.sh -accounts 50 -hot 4 -workers 32 -duration 30s`: all
transfers go between only 4 accounts (`results/hotspot.log`).

| Metric | Value |
|---|---|
| Successful transfers | 377 (11.6/s) |
| Failed requests | **0** |
| Serialization retries (40001) during the run | 84 |
| Latency p50 / p99 | 2.27 / 8.5 s |
| Invariants | **all PASS** |

This is the worst case for any database: every transaction conflicts with
almost every other one. CockroachDB queues writers on the row locks and aborts
some transactions with `40001`. The retry loop absorbs every abort. Throughput
falls to what serial execution on 4 rows allows, but correctness is unaffected.
In a real bank, single accounts this hot (for example, a merchant settlement
account) would be split into several sub-account rows.

## 6. Discussion and lessons learned

* **The retry loop is not optional.** Even at moderate load we observed 40001
  errors in every run, and hundreds under contention or failures. A client
  without a retry loop would have returned errors to users in every test.
* **Retries require idempotency.** Connection failures during `COMMIT` are
  ambiguous. We saw one during the SIGKILL test. Keying every write by an
  idempotency key turns "at least once" retries into "exactly once" effects. The
  load tester proves this by counting transfer rows against distinct successful
  keys.
* **Keep transactions short.** Collapsing the transfer into one statement
  reduced lock hold time and the number of round trips. That reduced lock waits,
  serialization retries and latency.
* **Graceful drain matters.** A drained node causes no stall. A crashed node
  causes a stall of a few seconds while its leases expire. Process supervisors
  must allow enough time for the drain.
* **Failover needs active health checks plus session termination.** Without
  `on-marked-down shutdown-sessions` and per-attempt deadlines, requests on a
  dead node's connections would hang until TCP timeouts (minutes).
* **Rebalancing after recovery is gradual.** A restarted node gets its leases
  back over minutes, and long-lived pooled connections stay where they are until
  they are recycled. Bounding `MaxConnLifetime` is what lets the pool rebalance.
* **Licensing.** Recent v23.1 patch releases throttle unlicensed clusters 7 days
  after initialisation. The init job installs `COCKROACH_LICENSE` from `.env` if
  one is provided.

## 7. How to reproduce

```bash
docker compose up -d --build
scripts/cluster_status.sh
scripts/demo.sh
scripts/loadtest.sh -accounts 1000 -workers 48 -duration 60s
scripts/node_failure_test.sh cockroach2 kill
scripts/node_failure_test.sh cockroach4 stop
scripts/node_failure_test.sh cockroach-haproxy kill
scripts/loadtest.sh -accounts 50 -hot 4 -workers 32 -duration 30s -dup 0
```

## 8. References

1. CockroachDB, *Transaction Retry Error Reference*. <https://www.cockroachlabs.com/docs/stable/transaction-retry-error-reference>
2. CockroachDB, *Transaction Retry Error Example*. <https://www.cockroachlabs.com/docs/stable/transaction-retry-error-example>
3. CockroachDB, *Hash-sharded Indexes*, *Replication Layer*, *Node Shutdown*. <https://www.cockroachlabs.com/docs/v23.1/>
4. psycopg 3 documentation: transactions and errors. <https://www.psycopg.org/psycopg3/docs/> (the same retry/idempotency concepts, applied here with Go/pgx)
5. pgx v5. <https://github.com/jackc/pgx>
6. HAProxy 3.4 Starter Guide. <https://docs.haproxy.org/3.4/intro.html>
7. D. Ongaro, J. Ousterhout, *In Search of an Understandable Consensus Algorithm (Raft)*. <https://raft.github.io/>
