-- RoachBank initial schema
-- CockroachDB compatible
--
-- Four tables:
--   customers        - bank customers
--   accounts         - customer accounts with current balance
--   transfers        - atomic money transfers between accounts
--   account_transactions - ledger of every debit/credit entry
--
-- A transfer is atomic: it either commits entirely (one row in transfers
-- plus two rows in account_transactions and both balance updates) or rolls
-- back entirely.

-- Enable the pgcrypto extension for gen_random_uuid() (built into CockroachDB,
-- but kept explicit for portability).
CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TABLE customers (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name VARCHAR NOT NULL,
    email VARCHAR UNIQUE NOT NULL,
    created_at TIMESTAMP NOT NULL DEFAULT now()
);

CREATE TABLE accounts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    customer_id UUID NOT NULL REFERENCES customers(id),
    balance DECIMAL(19, 4) NOT NULL DEFAULT 0,
    currency VARCHAR NOT NULL DEFAULT 'USD',
    created_at TIMESTAMP NOT NULL DEFAULT now()
);

CREATE TABLE transfers (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    source_account_id UUID NOT NULL REFERENCES accounts(id),
    destination_account_id UUID NOT NULL REFERENCES accounts(id),
    amount DECIMAL(19, 4) NOT NULL,
    idempotency_key VARCHAR UNIQUE NOT NULL,
    created_at TIMESTAMP NOT NULL DEFAULT now()
);

CREATE TABLE account_transactions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id UUID NOT NULL REFERENCES accounts(id),
    transfer_id UUID REFERENCES transfers(id),
    type VARCHAR NOT NULL CHECK (type IN ('DEBIT', 'CREDIT')),
    amount DECIMAL(19, 4) NOT NULL,
    created_at TIMESTAMP NOT NULL DEFAULT now()
);

-- Indexes for common lookups and FK joins.
CREATE INDEX idx_accounts_customer_id ON accounts(customer_id);

CREATE INDEX idx_transfers_source_account_id ON transfers(source_account_id);
CREATE INDEX idx_transfers_destination_account_id ON transfers(destination_account_id);
CREATE INDEX idx_transfers_idempotency_key ON transfers(idempotency_key);

CREATE INDEX idx_account_transactions_account_id ON account_transactions(account_id);
CREATE INDEX idx_account_transactions_transfer_id ON account_transactions(transfer_id);

-- Optional: prevent negative balances at the application layer, but a DB-level
-- check can catch outright negative balances if desired.
-- ALTER TABLE accounts ADD CONSTRAINT accounts_balance_nonnegative CHECK (balance >= 0);
