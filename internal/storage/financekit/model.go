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
	ResyncStartedAt     *time.Time
	CreatedAt           time.Time
}
