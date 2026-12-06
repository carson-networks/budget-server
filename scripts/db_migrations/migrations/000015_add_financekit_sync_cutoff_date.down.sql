ALTER TABLE financekit_transaction_links
    DROP COLUMN financekit_account_id;

ALTER TABLE financekit_account_links
    DROP COLUMN sync_cutoff_date;
