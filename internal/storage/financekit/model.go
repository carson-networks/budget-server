package financekit

import (
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"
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
	WalletAmount            *decimal.Decimal
	WalletTransactionName   *string
	WalletDescription       *string
	WalletTransactionDate   *time.Time
	CreatedAt               time.Time
	UpdatedAt               time.Time
}

type TransactionLinkWithDate struct {
	FinanceKitTransactionID uuid.UUID
	TransactionID           uuid.UUID
	TransactionDate         time.Time
	Pending                 bool
}

type UnclaimedPendingLink struct {
	TransactionLink
	Amount          decimal.Decimal
	TransactionName string
	TransactionDate time.Time
}
