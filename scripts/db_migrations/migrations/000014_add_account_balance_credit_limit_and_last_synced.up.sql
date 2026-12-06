ALTER TABLE accounts
    ADD COLUMN credit_limit DECIMAL(100,4);

ALTER TABLE syncs
    ADD COLUMN last_synced_at TIMESTAMPTZ,
    ADD COLUMN balance_as_of TIMESTAMPTZ;
