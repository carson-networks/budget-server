ALTER TABLE financekit_account_links
    ADD COLUMN transaction_token BYTEA,
    ADD COLUMN sync_version BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN needs_reconcile BOOLEAN NOT NULL DEFAULT FALSE,
    DROP COLUMN IF EXISTS resync_started_at;
