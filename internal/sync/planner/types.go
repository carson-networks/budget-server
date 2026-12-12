package planner

import (
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"
)

type Transaction struct {
	ExternalID   string
	Amount       decimal.Decimal
	Name         string
	MerchantName *string
	Date         time.Time
	Pending      bool
}

type IncomingTransaction struct {
	Transaction
	Rejected bool
}

type LinkedTransaction struct {
	Transaction
	TransactionID uuid.UUID
}

type Balance struct {
	Amount decimal.Decimal
	AsOf   time.Time
}

type PlanInput struct {
	Transactions        []IncomingTransaction
	DeletedIDs          []string
	Reconcile           bool
	PresentIDs          []string
	SyncCutoffDate      *time.Time
	Balance             *Balance
	ExistingBalanceAsOf *time.Time
	CreditLimit         *decimal.Decimal
	Existing            map[string]LinkedTransaction
	Unclaimed           []LinkedTransaction
}

type RekeyOp struct {
	OldExternalID string
	NewExternalID string
	TransactionID uuid.UUID
}

type DeleteOp struct {
	ExternalID    string
	TransactionID uuid.UUID
}

type Counts struct {
	Inserted  int
	Updated   int
	Deleted   int
	Unchanged int
}

type SyncPlan struct {
	Inserts     []Transaction
	Rekeys      []RekeyOp
	Updates     []LinkedTransaction
	Deletes     []DeleteOp
	Balance     *Balance
	CreditLimit *decimal.Decimal
	Counts      Counts
}
