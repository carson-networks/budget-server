ALTER TABLE syncs
    DROP COLUMN IF EXISTS last_synced_at;

ALTER TABLE accounts
    DROP COLUMN IF EXISTS balance_as_of,
    DROP COLUMN IF EXISTS credit_limit;
