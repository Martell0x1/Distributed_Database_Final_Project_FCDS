-- Seed data for RoachBank
-- Matches the ACTUAL running schema exactly.
-- Run with:
--   docker run --rm --network host \
--     -v "$(pwd)/src/migrations:/migrations" \
--     cockroachdb/cockroach:v23.1.30 \
--     sql --insecure --host=localhost:26257 -f /migrations/seed.sql

TRUNCATE account_transactions, transfers, accounts, customers CASCADE;

WITH c1 AS (
    INSERT INTO customers (full_name, email, phone) VALUES ('Alice Smith', 'alice@example.com', '+1-555-0101') RETURNING id
),
c2 AS (
    INSERT INTO customers (full_name, email, phone) VALUES ('Bob Jones', 'bob@example.com', '+1-555-0102') RETURNING id
),
c3 AS (
    INSERT INTO customers (full_name, email, phone) VALUES ('Carol White', 'carol@example.com', '+1-555-0103') RETURNING id
),
a1 AS (
    INSERT INTO accounts (customer_id, account_number, balance, currency, status)
    SELECT id, 'ACC-1001', 1000.00, 'USD', 'active' FROM c1 RETURNING id
),
a2 AS (
    INSERT INTO accounts (customer_id, account_number, balance, currency, status)
    SELECT id, 'ACC-1002', 5000.00, 'USD', 'active' FROM c1 RETURNING id
),
a3 AS (
    INSERT INTO accounts (customer_id, account_number, balance, currency, status)
    SELECT id, 'ACC-2001', 2500.00, 'USD', 'active' FROM c2 RETURNING id
),
a4 AS (
    INSERT INTO accounts (customer_id, account_number, balance, currency, status)
    SELECT id, 'ACC-3001', 100.00, 'USD', 'active' FROM c3 RETURNING id
),
t1 AS (
    INSERT INTO transfers (from_account_id, to_account_id, amount, currency, status, reference_id)
    SELECT a1.id, a3.id, 100.00, 'USD', 'completed', 'txn-001' FROM a1, a3 RETURNING id
),
t2 AS (
    INSERT INTO transfers (from_account_id, to_account_id, amount, currency, status, reference_id)
    SELECT a2.id, a4.id, 50.00, 'USD', 'completed', 'txn-002' FROM a2, a4 RETURNING id
)
INSERT INTO account_transactions (account_id, transfer_id, type, amount, balance_after)
SELECT a1.id, t1.id, 'debit', 100.00, 900.00 FROM a1, t1
UNION ALL
SELECT a3.id, t1.id, 'credit', 100.00, 2600.00 FROM a3, t1
UNION ALL
SELECT a2.id, t2.id, 'debit', 50.00, 4950.00 FROM a2, t2
UNION ALL
SELECT a4.id, t2.id, 'credit', 50.00, 150.00 FROM a4, t2;
