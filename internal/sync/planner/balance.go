package planner

import (
	"time"

	"github.com/shopspring/decimal"
)

func planBalance(bal *BalanceInput, existingAsOf *time.Time) *BalanceOp {
	if bal == nil {
		return nil
	}
	if existingAsOf != nil && bal.AsOf.Before(*existingAsOf) {
		return nil
	}
	return &BalanceOp{
		Amount: bal.Amount,
		AsOf:   bal.AsOf,
	}
}

func planCreditLimit(limit *decimal.Decimal) *decimal.Decimal {
	if limit == nil {
		return nil
	}
	v := *limit
	return &v
}
