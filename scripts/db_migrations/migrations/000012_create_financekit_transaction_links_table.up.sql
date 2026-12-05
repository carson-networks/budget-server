CREATE TABLE financekit_transaction_links (
    financekit_transaction_id UUID PRIMARY KEY,
    transaction_id            UUID NOT NULL REFERENCES transactions(id) ON DELETE CASCADE,
    account_id                UUID NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    merchant_category_code    INTEGER,
    created_at                TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at                TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX idx_financekit_transaction_links_transaction_id ON financekit_transaction_links(transaction_id);
CREATE INDEX idx_financekit_transaction_links_account_id ON financekit_transaction_links(account_id);
