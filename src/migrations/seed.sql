-- Optional demo data for RoachBank. Balances in the ledger match account
-- balances, so the money-conservation check in /stats stays consistent.
-- Run with:
--   docker exec -i cockroach1 ./cockroach sql --insecure -d roachbank < src/migrations/seed.sql

UPSERT INTO customers (id, full_name, email, phone) VALUES
    ('11111111-1111-4111-8111-111111111111', 'Alice Smith', 'alice@example.com', '+20-100-000-0001'),
    ('22222222-2222-4222-8222-222222222222', 'Bob Jones',   'bob@example.com',   '+20-100-000-0002'),
    ('33333333-3333-4333-8333-333333333333', 'Carol White', 'carol@example.com', NULL);

UPSERT INTO accounts (id, customer_id, account_number, balance, currency) VALUES
    ('a1111111-1111-4111-8111-111111111111', '11111111-1111-4111-8111-111111111111', '100000000001', 1000, 'USD'),
    ('a2222222-2222-4222-8222-222222222222', '11111111-1111-4111-8111-111111111111', '100000000002', 5000, 'USD'),
    ('b1111111-1111-4111-8111-111111111111', '22222222-2222-4222-8222-222222222222', '200000000001', 2500, 'USD'),
    ('c1111111-1111-4111-8111-111111111111', '33333333-3333-4333-8333-333333333333', '300000000001',  100, 'USD');

UPSERT INTO account_transactions (id, account_id, idempotency_key, type, amount, balance_after) VALUES
    ('d0000000-0000-4000-8000-000000000001', 'a1111111-1111-4111-8111-111111111111', 'seed-dep-1', 'deposit', 1000, 1000),
    ('d0000000-0000-4000-8000-000000000002', 'a2222222-2222-4222-8222-222222222222', 'seed-dep-2', 'deposit', 5000, 5000),
    ('d0000000-0000-4000-8000-000000000003', 'b1111111-1111-4111-8111-111111111111', 'seed-dep-3', 'deposit', 2500, 2500),
    ('d0000000-0000-4000-8000-000000000004', 'c1111111-1111-4111-8111-111111111111', 'seed-dep-4', 'deposit',  100,  100);
