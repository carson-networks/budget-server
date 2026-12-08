package financekit

import (
	"time"

	"github.com/gofrs/uuid/v5"
)

type AccountLink struct {
	FinanceKitAccountID uuid.UUID
	AccountID           uuid.UUID
	APIKeyID            uuid.UUID
	InstitutionName     string
	TransactionToken    []byte
	SyncVersion         int64
	NeedsReconcile      bool
	SyncCutoffDate      *time.Time
	Inactive            bool
	PendingInitialSync  bool
}

type TransactionLink struct {
	FinanceKitTransactionID uuid.UUID
	TransactionID           uuid.UUID
	AccountID               uuid.UUID
	FinanceKitAccountID     *uuid.UUID
	MerchantCategoryCode    *int32
	CreatedAt               time.Time
	UpdatedAt               time.Time
}

type TransactionLinkWithDate struct {
	FinanceKitTransactionID uuid.UUID
	TransactionID           uuid.UUID
	TransactionDate         time.Time
}
