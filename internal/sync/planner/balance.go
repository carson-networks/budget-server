package planner

func (p *SyncPlanner) applyBalance() {
	if p.in.Balance == nil {
		return
	}
	if p.in.ExistingBalanceAsOf != nil && p.in.Balance.AsOf.Before(*p.in.ExistingBalanceAsOf) {
		return
	}
	p.plan.Balance = &BalanceOp{
		Amount: p.in.Balance.Amount,
		AsOf:   p.in.Balance.AsOf,
	}
}

func (p *SyncPlanner) applyCreditLimit() {
	if p.in.CreditLimit == nil {
		return
	}
	v := *p.in.CreditLimit
	p.plan.CreditLimit = &v
}
