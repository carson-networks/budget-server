ALTER TABLE financekit_account_links
    ADD COLUMN sync_cutoff_date TIMESTAMPTZ,
    ADD COLUMN is_owner BOOLEAN NOT NULL DEFAULT TRUE,
    ADD COLUMN pending_initial_sync BOOLEAN NOT NULL DEFAULT FALSE;

WITH ranked AS (
    SELECT financekit_account_id,
           ROW_NUMBER() OVER (
               PARTITION BY account_id
               ORDER BY created_at DESC, financekit_account_id DESC
           ) AS rn
    FROM financekit_account_links
)
UPDATE financekit_account_links AS l
SET is_owner = FALSE
FROM ranked AS r
WHERE l.financekit_account_id = r.financekit_account_id
  AND r.rn > 1;

CREATE UNIQUE INDEX idx_financekit_account_links_active_owner
    ON financekit_account_links(account_id)
    WHERE is_owner;

ALTER TABLE financekit_transaction_links
    ADD COLUMN financekit_account_id UUID REFERENCES financekit_account_links(financekit_account_id) ON DELETE SET NULL,
    ADD COLUMN wallet_amount DECIMAL(100, 4),
    ADD COLUMN wallet_transaction_name TEXT,
    ADD COLUMN wallet_description TEXT,
    ADD COLUMN wallet_transaction_date TIMESTAMPTZ;

CREATE INDEX idx_transactions_account_id_transaction_date
    ON transactions(account_id, transaction_date);
