package planner

func (r *planRun) applyBalance() {
	if r.in.Balance == nil {
		return
	}
	if r.in.ExistingBalanceAsOf != nil && r.in.Balance.AsOf.Before(*r.in.ExistingBalanceAsOf) {
		return
	}
	r.plan.Balance = &BalanceOp{
		Amount: r.in.Balance.Amount,
		AsOf:   r.in.Balance.AsOf,
	}
}

func (r *planRun) applyCreditLimit() {
	if r.in.CreditLimit == nil {
		return
	}
	v := *r.in.CreditLimit
	r.plan.CreditLimit = &v
}
