ALTER TABLE financekit_account_links
    ADD COLUMN sync_cutoff_date TIMESTAMPTZ;

ALTER TABLE financekit_transaction_links
    ADD COLUMN financekit_account_id UUID;
