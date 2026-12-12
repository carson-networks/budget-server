package planner

import "github.com/gofrs/uuid/v5"

// SyncPlanner computes pure, deterministic sync operations for a single sync batch.
type SyncPlanner struct {
	in      PlanInput
	plan    SyncPlan
	deleted map[string]struct{}
	rekeyed map[string]struct{}
}

func New(in PlanInput) *SyncPlanner {
	return &SyncPlanner{in: in}
}

// Plan computes the concrete inserts, updates, deletes, and account changes for the batch.
func (p *SyncPlanner) Plan() SyncPlan {
	p.plan = SyncPlan{}
	p.deleted = make(map[string]struct{})
	p.rekeyed = make(map[string]struct{})

	p.applyTransactions()
	p.applyDeletedIDs()
	p.applyReconcile()
	p.applyBalance()
	p.applyCreditLimit()

	return p.plan
}

func (p *SyncPlanner) recordDelete(externalID string, txID uuid.UUID) {
	p.plan.Deletes = append(p.plan.Deletes, DeleteOp{
		ExternalID:    externalID,
		TransactionID: txID,
	})
	p.deleted[externalID] = struct{}{}
	p.plan.Counts.Deleted++
}
