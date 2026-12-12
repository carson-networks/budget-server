package planner

func (p *SyncPlanner) applyBalance() {
	if p.in.Balance == nil {
		return
	}
	if p.in.ExistingBalanceAsOf != nil && p.in.Balance.AsOf.Before(*p.in.ExistingBalanceAsOf) {
		return
	}
	bal := *p.in.Balance
	p.plan.Balance = &bal
}

func (p *SyncPlanner) applyCreditLimit() {
	if p.in.CreditLimit == nil {
		return
	}
	v := *p.in.CreditLimit
	p.plan.CreditLimit = &v
}
