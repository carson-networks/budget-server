ALTER TABLE financekit_account_links
    ADD COLUMN resync_started_at TIMESTAMPTZ,
    DROP COLUMN IF EXISTS needs_reconcile,
    DROP COLUMN IF EXISTS sync_version,
    DROP COLUMN IF EXISTS transaction_token;
