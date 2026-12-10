-- RoachBank initial schema
-- CockroachDB compatible
-- Matches the actual running database (customers.full_name, accounts.account_number,
-- transfers.from_account_id/to_account_id/status/reference_id, etc.)

-- Enable the pgcrypto extension for gen_random_uuid() (built into CockroachDB,
-- but kept explicit for portability).
CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TABLE customers (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    full_name STRING NOT NULL,
    email STRING UNIQUE NOT NULL,
    phone STRING,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE accounts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    customer_id UUID NOT NULL REFERENCES customers(id),
    account_number STRING NOT NULL UNIQUE,
    balance DECIMAL(19, 4) NOT NULL DEFAULT 0,
    currency STRING NOT NULL DEFAULT 'USD',
    status STRING NOT NULL DEFAULT 'active',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE transfers (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    from_account_id UUID NOT NULL REFERENCES accounts(id),
    to_account_id UUID NOT NULL REFERENCES accounts(id),
    amount DECIMAL(19, 4) NOT NULL,
    currency STRING NOT NULL DEFAULT 'USD',
    status STRING NOT NULL DEFAULT 'pending',
    reference_id STRING UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE account_transactions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    account_id UUID NOT NULL REFERENCES accounts(id),
    transfer_id UUID REFERENCES transfers(id),
    type STRING NOT NULL CHECK (type IN ('debit', 'credit')),
    amount DECIMAL(19, 4) NOT NULL,
    balance_after DECIMAL(19, 4),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Indexes for common lookups and FK joins.
CREATE INDEX idx_accounts_customer_id ON accounts(customer_id);

CREATE INDEX idx_transfers_from_account_id ON transfers(from_account_id);
CREATE INDEX idx_transfers_to_account_id ON transfers(to_account_id);
CREATE INDEX idx_transfers_reference_id ON transfers(reference_id);

CREATE INDEX idx_account_transactions_account_id ON account_transactions(account_id);
CREATE INDEX idx_account_transactions_transfer_id ON account_transactions(transfer_id);
