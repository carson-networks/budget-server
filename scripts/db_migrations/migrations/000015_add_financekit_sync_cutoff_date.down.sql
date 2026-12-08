DROP INDEX IF EXISTS idx_transactions_account_id_transaction_date;

ALTER TABLE financekit_transaction_links
    DROP COLUMN wallet_transaction_date,
    DROP COLUMN wallet_description,
    DROP COLUMN wallet_transaction_name,
    DROP COLUMN wallet_amount,
    DROP COLUMN financekit_account_id;

DROP INDEX IF EXISTS idx_financekit_account_links_active_owner;

ALTER TABLE financekit_account_links
    DROP COLUMN pending_initial_sync,
    DROP COLUMN is_owner,
    DROP COLUMN sync_cutoff_date;
