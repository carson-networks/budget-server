package planner

import (
	"maps"
	"slices"
)

func (p *SyncPlanner) applyDeletedIDs() {
	for _, id := range p.in.DeletedIDs {
		if _, already := p.deleted[id]; already {
			continue
		}
		if _, rekeyed := p.rekeyed[id]; rekeyed {
			continue
		}
		existing, ok := p.in.Existing[id]
		if !ok {
			continue
		}
		p.recordDelete(id, existing.TransactionID)
	}
}

func (p *SyncPlanner) applyReconcile() {
	if !p.in.Reconcile {
		return
	}
	present := make(map[string]struct{}, len(p.in.PresentIDs))
	for _, id := range p.in.PresentIDs {
		present[id] = struct{}{}
	}
	for _, id := range slices.Sorted(maps.Keys(p.in.Existing)) {
		if _, already := p.deleted[id]; already {
			continue
		}
		if _, rekeyed := p.rekeyed[id]; rekeyed {
			continue
		}
		if _, ok := present[id]; ok {
			continue
		}
		existing := p.in.Existing[id]
		if p.in.SyncCutoffDate != nil && existing.Date.Before(*p.in.SyncCutoffDate) {
			continue
		}
		p.recordDelete(id, existing.TransactionID)
	}
}
