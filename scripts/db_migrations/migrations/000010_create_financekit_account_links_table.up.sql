CREATE TABLE financekit_account_links (
    financekit_account_id UUID PRIMARY KEY,
    account_id            UUID NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    api_key_id            UUID NOT NULL REFERENCES api_keys(id),
    institution_name      TEXT NOT NULL,
    resync_started_at     TIMESTAMPTZ,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_financekit_account_links_account_id ON financekit_account_links(account_id);
