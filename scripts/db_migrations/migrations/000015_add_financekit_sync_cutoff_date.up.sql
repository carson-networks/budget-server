ALTER TABLE financekit_account_links
    ADD COLUMN sync_cutoff_date TIMESTAMPTZ;

ALTER TABLE financekit_transaction_links
    ADD COLUMN financekit_account_id UUID REFERENCES financekit_account_links(financekit_account_id) ON DELETE SET NULL;
