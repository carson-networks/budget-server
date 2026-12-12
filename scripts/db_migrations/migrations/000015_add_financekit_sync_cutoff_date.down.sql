ALTER TABLE financekit_transaction_links
    DROP COLUMN IF EXISTS financekit_account_id;

ALTER TABLE financekit_account_links
    DROP COLUMN IF EXISTS sync_cutoff_date;
