package planner

import (
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"
)

type IncomingTransaction struct {
	ExternalID   string
	Amount       decimal.Decimal
	Name         string
	MerchantName *string
	Date         time.Time
	Pending      bool
	Rejected     bool
}

type ExistingTransaction struct {
	ExternalID    string
	TransactionID uuid.UUID
	Amount        decimal.Decimal
	Name          string
	MerchantName  *string
	Date          time.Time
	Pending       bool
}

type BalanceInput struct {
	Amount decimal.Decimal
	AsOf   time.Time
}

type PlanInput struct {
	Transactions        []IncomingTransaction
	DeletedIDs          []string
	Reconcile           bool
	PresentIDs          []string
	SyncCutoffDate      *time.Time
	Balance             *BalanceInput
	ExistingBalanceAsOf *time.Time
	CreditLimit         *decimal.Decimal
	Existing            map[string]ExistingTransaction
}

type InsertOp struct {
	ExternalID   string
	Amount       decimal.Decimal
	Name         string
	MerchantName *string
	Date         time.Time
	Pending      bool
}

type UpdateOp struct {
	ExternalID    string
	TransactionID uuid.UUID
	Amount        decimal.Decimal
	Name          string
	MerchantName  *string
	Date          time.Time
	Pending       bool
}

type DeleteOp struct {
	ExternalID    string
	TransactionID uuid.UUID
}

type BalanceOp struct {
	Amount decimal.Decimal
	AsOf   time.Time
}

type Counts struct {
	Inserted  int
	Updated   int
	Deleted   int
	Unchanged int
}

type SyncPlan struct {
	Inserts     []InsertOp
	Updates     []UpdateOp
	Deletes     []DeleteOp
	Balance     *BalanceOp
	CreditLimit *decimal.Decimal
	Counts      Counts
}
