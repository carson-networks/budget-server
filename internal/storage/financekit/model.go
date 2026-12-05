package financekit

import (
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
}
