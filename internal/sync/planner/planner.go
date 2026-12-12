package planner

import "github.com/gofrs/uuid/v5"

// SyncPlanner computes pure, deterministic sync operations from incoming data and existing state.
type SyncPlanner struct{}

func New() *SyncPlanner {
	return &SyncPlanner{}
}

// Plan computes the concrete inserts, updates, deletes, and account changes for a sync batch.
func (SyncPlanner) Plan(in PlanInput) SyncPlan {
	r := &planRun{
		in:      in,
		deleted: make(map[string]struct{}),
	}
	r.applyTransactions()
	r.applyDeletedIDs()
	r.applyReconcile()
	r.applyBalance()
	r.applyCreditLimit()
	return r.plan
}

type planRun struct {
	in      PlanInput
	plan    SyncPlan
	deleted map[string]struct{}
}

func (r *planRun) recordDelete(externalID string, txID uuid.UUID) {
	r.plan.Deletes = append(r.plan.Deletes, DeleteOp{
		ExternalID:    externalID,
		TransactionID: txID,
	})
	r.deleted[externalID] = struct{}{}
	r.plan.Counts.Deleted++
}
