-- RoachBank application schema for CockroachDB v23.1
-- Source: src/migrations/001_initial_schema.sql and 002_distribute_ranges.sql

-- RoachBank schema (CockroachDB v23.1)
--
-- Design notes for a distributed deployment:
--   * Every primary key is a random UUID (gen_random_uuid). Sequential keys
--     (SERIAL / timestamps) would send every insert to the single range that
--     holds the "end" of the keyspace, creating a write hotspot on one node.
--     Random UUIDs spread inserts uniformly over all ranges / leaseholders.
--   * Time-ordered lookups use HASH-SHARDED indexes, which prefix the key with
--     a hash bucket so that monotonically increasing timestamps are spread
--     over several ranges instead of one.
--   * Secondary indexes STORE the columns their queries need, so a lookup is
--     served by a single index range without a join back to the primary index
--     (which could live on another node).
--   * Invariants (no negative balances, positive amounts, one transfer per
--     idempotency key) are enforced by CHECK / UNIQUE constraints, so they
--     hold even if two app instances race on different gateway nodes.
--
-- Every statement is idempotent so the API can apply this file at startup.

CREATE TABLE IF NOT EXISTS customers (
    id         UUID        NOT NULL DEFAULT gen_random_uuid(),
    full_name  STRING      NOT NULL,
    email      STRING      NOT NULL,
    phone      STRING      NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT customers_pkey PRIMARY KEY (id),
    CONSTRAINT customers_email_key UNIQUE (email),
    CONSTRAINT customers_email_format CHECK (email LIKE '%_@_%')
);

CREATE TABLE IF NOT EXISTS accounts (
    id             UUID          NOT NULL DEFAULT gen_random_uuid(),
    customer_id    UUID          NOT NULL,
    account_number STRING        NOT NULL,
    balance        DECIMAL(19,4) NOT NULL DEFAULT 0,
    currency       STRING(3)     NOT NULL DEFAULT 'USD',
    status         STRING        NOT NULL DEFAULT 'active',
    created_at     TIMESTAMPTZ   NOT NULL DEFAULT now(),
    updated_at     TIMESTAMPTZ   NOT NULL DEFAULT now(),
    CONSTRAINT accounts_pkey PRIMARY KEY (id),
    CONSTRAINT accounts_customer_fk FOREIGN KEY (customer_id) REFERENCES customers (id),
    CONSTRAINT accounts_account_number_key UNIQUE (account_number),
    CONSTRAINT accounts_balance_non_negative CHECK (balance >= 0),
    CONSTRAINT accounts_status_valid CHECK (status IN ('active', 'frozen', 'closed')),
    INDEX accounts_customer_idx (customer_id) STORING (account_number, balance, currency, status)
);

CREATE TABLE IF NOT EXISTS transfers (
    id              UUID          NOT NULL DEFAULT gen_random_uuid(),
    idempotency_key STRING        NOT NULL,
    from_account_id UUID          NOT NULL,
    to_account_id   UUID          NOT NULL,
    amount          DECIMAL(19,4) NOT NULL,
    currency        STRING(3)     NOT NULL,
    status          STRING        NOT NULL DEFAULT 'completed',
    created_at      TIMESTAMPTZ   NOT NULL DEFAULT now(),
    CONSTRAINT transfers_pkey PRIMARY KEY (id),
    CONSTRAINT transfers_from_fk FOREIGN KEY (from_account_id) REFERENCES accounts (id),
    CONSTRAINT transfers_to_fk FOREIGN KEY (to_account_id) REFERENCES accounts (id),
    CONSTRAINT transfers_idempotency_key_key UNIQUE (idempotency_key),
    CONSTRAINT transfers_amount_positive CHECK (amount > 0),
    CONSTRAINT transfers_distinct_accounts CHECK (from_account_id != to_account_id),
    CONSTRAINT transfers_status_valid CHECK (status IN ('completed', 'failed')),
    INDEX transfers_from_idx (from_account_id, created_at DESC) STORING (to_account_id, amount, currency, status),
    INDEX transfers_to_idx (to_account_id, created_at DESC) STORING (from_account_id, amount, currency, status),
    INDEX transfers_created_idx (created_at DESC) USING HASH
);

-- Ledger: one row per balance change. transfer_id is NULL for deposits and
-- withdrawals, whose idempotency key is stored on the row itself.
CREATE TABLE IF NOT EXISTS account_transactions (
    id              UUID          NOT NULL DEFAULT gen_random_uuid(),
    account_id      UUID          NOT NULL,
    transfer_id     UUID          NULL,
    idempotency_key STRING        NULL,
    type            STRING        NOT NULL,
    amount          DECIMAL(19,4) NOT NULL,
    balance_after   DECIMAL(19,4) NOT NULL,
    created_at      TIMESTAMPTZ   NOT NULL DEFAULT now(),
    CONSTRAINT account_transactions_pkey PRIMARY KEY (id),
    CONSTRAINT account_transactions_account_fk FOREIGN KEY (account_id) REFERENCES accounts (id),
    CONSTRAINT account_transactions_transfer_fk FOREIGN KEY (transfer_id) REFERENCES transfers (id),
    CONSTRAINT account_transactions_idempotency_key_key UNIQUE (idempotency_key),
    CONSTRAINT account_transactions_type_valid CHECK (type IN ('debit', 'credit', 'deposit', 'withdrawal')),
    CONSTRAINT account_transactions_amount_positive CHECK (amount > 0),
    INDEX account_transactions_account_idx (account_id, created_at DESC) STORING (transfer_id, type, amount, balance_after),
    INDEX account_transactions_transfer_idx (transfer_id)
);

-- Keep 3 replicas of every range (Raft quorum = 2): the cluster keeps serving
-- reads and writes with any single node down.
ALTER DATABASE roachbank CONFIGURE ZONE USING num_replicas = 3;

-- Pre-split the hot tables on UUID boundaries and scatter the resulting ranges
-- so leaseholders (and therefore KV read/write work) are spread over all nodes
-- from the start, instead of waiting for load-based splitting to kick in.
-- Re-running a split at an existing boundary is a no-op, so this is idempotent.

ALTER TABLE accounts SPLIT AT VALUES
    ('40000000-0000-0000-0000-000000000000'::UUID),
    ('80000000-0000-0000-0000-000000000000'::UUID),
    ('c0000000-0000-0000-0000-000000000000'::UUID);

ALTER TABLE transfers SPLIT AT VALUES
    ('40000000-0000-0000-0000-000000000000'::UUID),
    ('80000000-0000-0000-0000-000000000000'::UUID),
    ('c0000000-0000-0000-0000-000000000000'::UUID);

ALTER TABLE account_transactions SPLIT AT VALUES
    ('40000000-0000-0000-0000-000000000000'::UUID),
    ('80000000-0000-0000-0000-000000000000'::UUID),
    ('c0000000-0000-0000-0000-000000000000'::UUID);

ALTER TABLE accounts SCATTER;
ALTER TABLE transfers SCATTER;
ALTER TABLE account_transactions SCATTER;

