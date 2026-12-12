package planner

import (
	"maps"
	"slices"
)

func planDeletedIDs(plan *SyncPlan, in PlanInput, deleted map[string]struct{}) {
	for _, id := range in.DeletedIDs {
		if _, already := deleted[id]; already {
			continue
		}
		existing, ok := in.Existing[id]
		if !ok {
			continue
		}
		plan.Deletes = append(plan.Deletes, DeleteOp{
			ExternalID:    id,
			TransactionID: existing.TransactionID,
		})
		deleted[id] = struct{}{}
		plan.Counts.Deleted++
	}
}

func planReconcile(plan *SyncPlan, in PlanInput, deleted map[string]struct{}) {
	if !in.Reconcile {
		return
	}
	present := make(map[string]struct{}, len(in.PresentIDs))
	for _, id := range in.PresentIDs {
		present[id] = struct{}{}
	}
	for _, id := range slices.Sorted(maps.Keys(in.Existing)) {
		if _, already := deleted[id]; already {
			continue
		}
		if _, ok := present[id]; ok {
			continue
		}
		existing := in.Existing[id]
		if in.SyncCutoffDate != nil && existing.Date.Before(*in.SyncCutoffDate) {
			continue
		}
		plan.Deletes = append(plan.Deletes, DeleteOp{
			ExternalID:    id,
			TransactionID: existing.TransactionID,
		})
		deleted[id] = struct{}{}
		plan.Counts.Deleted++
	}
}
