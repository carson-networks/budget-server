package planner

import (
	"maps"
	"slices"
)

func (r *planRun) applyDeletedIDs() {
	for _, id := range r.in.DeletedIDs {
		if _, already := r.deleted[id]; already {
			continue
		}
		existing, ok := r.in.Existing[id]
		if !ok {
			continue
		}
		r.recordDelete(id, existing.TransactionID)
	}
}

func (r *planRun) applyReconcile() {
	if !r.in.Reconcile {
		return
	}
	present := make(map[string]struct{}, len(r.in.PresentIDs))
	for _, id := range r.in.PresentIDs {
		present[id] = struct{}{}
	}
	for _, id := range slices.Sorted(maps.Keys(r.in.Existing)) {
		if _, already := r.deleted[id]; already {
			continue
		}
		if _, ok := present[id]; ok {
			continue
		}
		existing := r.in.Existing[id]
		if r.in.SyncCutoffDate != nil && existing.Date.Before(*r.in.SyncCutoffDate) {
			continue
		}
		r.recordDelete(id, existing.TransactionID)
	}
}
