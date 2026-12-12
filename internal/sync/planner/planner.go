package planner

// Plan computes the concrete inserts, updates, deletes, and account changes for a sync batch.
func Plan(in PlanInput) SyncPlan {
	var plan SyncPlan
	deleted := make(map[string]struct{})

	planTransactions(&plan, in, deleted)
	planDeletedIDs(&plan, in, deleted)
	planReconcile(&plan, in, deleted)

	plan.Balance = planBalance(in.Balance, in.ExistingBalanceAsOf)
	plan.CreditLimit = planCreditLimit(in.CreditLimit)

	return plan
}
