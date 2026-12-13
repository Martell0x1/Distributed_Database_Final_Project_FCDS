# RoachBank: a distributed banking transfer system on CockroachDB

Distributed Database Systems (Fall 2026), Faculty of Computers and Data Sciences,
Alexandria University. This is the **simple banking transfer system** topic.

RoachBank is a REST API in Go (pgx v5). It runs on a **4-node CockroachDB v23.1
cluster** behind **HAProxy**, all under Docker Compose. It handles failed
transactions in three ways:

* **Retry on serialization failure.** Every transaction runs in a retry loop with
  exponential backoff and jitter. The loop retries on SQLSTATE `40001`
  (`RETRY_SERIALIZABLE`, `RETRY_WRITE_TOO_OLD`, ...), on `40003` (ambiguous
  result), and on connection or timeout errors.
* **Idempotent sends.** Every write takes an `Idempotency-Key`. You can resend a
  request as many times as you like, concurrently or after a lost response, and
  it is applied **exactly once**. A resend returns `200` with the header
  `Idempotent-Replayed: true`.
* **Connection failover.** HAProxy only routes to nodes that report ready
  (`/health?ready=1`) and closes sessions on nodes it marks down. The connection
  string also lists every node, so the app still connects if HAProxy itself
  fails. Broken connections are replaced and the operation is retried.

The PDF report is [`docs/REPORT.pdf`](docs/REPORT.pdf); its source is
[`docs/REPORT.md`](docs/REPORT.md). The schema is
[`src/migrations/001_initial_schema.sql`](src/migrations/001_initial_schema.sql),
and the ERD is in [`docs/erd.png`](docs/erd.png) and [`erd.mermaid`](erd.mermaid).

![Architecture](docs/architecture.png)

## Repository layout

| Path | What |
|---|---|
| `docker-compose.yaml` | 4 CockroachDB nodes, init job, HAProxy, API |
| `haproxy/haproxy.cfg` | Load balancer with readiness health checks |
| `src/cmd/api` | REST API entry point |
| `src/cmd/loadtest` | Load / stress tester with correctness checks and per-node metrics |
| `src/internal/database` | Connection pool, migrations, **retry logic** (`retry.go`) |
| `src/internal/bank` | Business logic: customers, accounts, deposits, transfers, idempotency |
| `src/internal/api` | HTTP handlers and error mapping |
| `src/migrations` | Schema (`001`), range pre-splitting (`002`), optional seed data |
| `scripts/` | Demo, cluster status, load test, node-failure test |
| `docs/` | Report, ERD, architecture diagram |
| `results/` | Raw output of the load and failure tests used in the report |

## Quick start

Requirements: Docker with Compose v2. Go 1.25 is only needed if you want to run
the API outside Docker.

```bash
cp .env.example .env          # optional: add a COCKROACH_LICENSE
docker compose up -d --build  # 4 nodes + init + HAProxy + API (migrations run on API start)
scripts/cluster_status.sh     # liveness, ranges, leaseholders, HAProxy backends
scripts/demo.sh               # curl walkthrough of every endpoint
```

| Service | URL |
|---|---|
| REST API | http://localhost:3030 |
| CockroachDB console (nodes 1-4) | http://localhost:8080 ... :8083 |
| HAProxy stats | http://localhost:8404/stats |
| SQL via HAProxy | `postgresql://root@localhost:26257/roachbank?sslmode=disable` |
| SQL on node *n* directly | ports 26258 ... 26261 |

> **License note.** Recent CockroachDB v23.1 patch releases throttle a cluster
> without a license 7 days after `cockroach init`. Either put a free license in
> `.env` as `COCKROACH_LICENSE=...`, or recreate the cluster before the demo with
> `docker compose down -v && docker compose up -d --build`.

## REST API

All bodies are JSON. Amounts are decimal strings or numbers (up to 4 decimal
places) and are always returned as strings, so money never goes through float
rounding.

| Method & path | Description |
|---|---|
| `GET /health` | DB connectivity and the CockroachDB node that served the query |
| `GET /cluster` | Node liveness, replica and lease counts |
| `GET /metrics` | Transaction attempts and retries by reason, pool stats |
| `GET /stats` | Global totals plus a consistency check (balances = deposits - withdrawals) |
| `POST /customers` | `{full_name, email, phone?}` |
| `GET /customers/{id}` · `GET /customers/{id}/accounts` | |
| `POST /accounts` | `{customer_id, currency?}`; opens an account with balance 0 |
| `GET /accounts/{id}` · `GET /accounts/{id}/transactions?limit=` | balance and ledger |
| `POST /accounts/{id}/deposit` · `POST /accounts/{id}/withdraw` | `{amount}`; **Idempotency-Key required** |
| `POST /transfers` | `{from_account_id, to_account_id, amount}`; **Idempotency-Key required** |
| `GET /transfers/{id}` | |

You can pass the idempotency key either as the `Idempotency-Key` header or as an
`idempotency_key` body field. It is optional when creating customers and
accounts, and required for money movements.

| Status | Meaning |
|---|---|
| `201` | Created |
| `200` + `Idempotent-Replayed: true` | Key already applied; the original result is returned |
| `400` | Validation error |
| `404` | Account or customer not found |
| `409` | Email taken, or idempotency key reused with a different payload |
| `422` | Insufficient funds, inactive account, or currency mismatch |
| `503` + `Retry-After` | Retries exhausted; safe to resend with the same key |

```bash
curl -X POST localhost:3030/transfers -H 'Content-Type: application/json' \
  -H 'Idempotency-Key: 7d1c...' \
  -d '{"from_account_id":"...","to_account_id":"...","amount":"25.00"}'
```

## Load and stress tests

```bash
# Concurrent insertions plus transfers, with per-node utilisation and invariant checks
scripts/loadtest.sh -accounts 1000 -workers 48 -duration 60s

# Take a node down under load (kill = SIGKILL crash, stop = graceful drain), then restart it
scripts/node_failure_test.sh cockroach2 kill
scripts/node_failure_test.sh cockroach4 stop

# Load balancer failure: the app falls back to direct node connections
scripts/node_failure_test.sh cockroach-haproxy kill

# Hot accounts: force write contention and serialization retries
scripts/loadtest.sh -accounts 50 -hot 4 -workers 32 -duration 30s -dup 0
```

Each run ends with a `PASS` or `FAIL` verdict based on these checks:

* Concurrent same-email inserts produce exactly one row.
* Concurrent same-key sends produce exactly one row; the rest are replays.
* 10% of transfers are deliberately resent and must be detected as replays.
* The sum of the test accounts' balances is unchanged (money is conserved).
* The number of transfer rows equals the number of successful keys (exactly-once).
* The global ledger is consistent.

## Running the API outside Docker

```bash
cd src
cp ../.env.example .env   # DATABASE_URL lists HAProxy plus every node
go run ./cmd/api          # applies migrations, then listens on $PORT
go run ./cmd/loadtest -api http://localhost:3030 -duration 30s
```
