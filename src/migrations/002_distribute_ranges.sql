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
