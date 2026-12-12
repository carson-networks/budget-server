package planner

import "time"

func (p *SyncPlanner) applyTransactions() {
	for _, tx := range dedupeTransactions(p.in.Transactions) {
		existing, linked := p.in.Existing[tx.ExternalID]

		if tx.Rejected {
			if linked {
				p.recordDelete(tx.ExternalID, existing.TransactionID)
			}
			continue
		}

		if linked {
			if transactionsEqual(existing.Transaction, tx.Transaction) {
				p.plan.Counts.Unchanged++
				continue
			}
			p.plan.Updates = append(p.plan.Updates, LinkedTransaction{
				Transaction:   tx.Transaction,
				TransactionID: existing.TransactionID,
			})
			p.plan.Counts.Updated++
			continue
		}

		if p.in.SyncCutoffDate != nil && !tx.Pending && tx.Date.Before(*p.in.SyncCutoffDate) {
			p.plan.Counts.Unchanged++
			continue
		}

		if cand, ok := p.claimUnclaimed(tx.Transaction); ok {
			p.plan.Rekeys = append(p.plan.Rekeys, RekeyOp{
				OldExternalID: cand.ExternalID,
				NewExternalID: tx.ExternalID,
				TransactionID: cand.TransactionID,
			})
			if transactionsEqual(cand.Transaction, tx.Transaction) {
				p.plan.Counts.Unchanged++
			} else {
				p.plan.Updates = append(p.plan.Updates, LinkedTransaction{
					Transaction:   tx.Transaction,
					TransactionID: cand.TransactionID,
				})
				p.plan.Counts.Updated++
			}
			continue
		}

		p.plan.Inserts = append(p.plan.Inserts, tx.Transaction)
		p.plan.Counts.Inserted++
	}
}

func (p *SyncPlanner) claimUnclaimed(tx Transaction) (LinkedTransaction, bool) {
	for _, cand := range p.in.Unclaimed {
		if _, used := p.rekeyed[cand.ExternalID]; used {
			continue
		}
		if cand.Amount.Equal(tx.Amount) && sameCalendarDate(cand.Date, tx.Date) && cand.Name == tx.Name {
			p.rekeyed[cand.ExternalID] = struct{}{}
			return cand, true
		}
	}
	return LinkedTransaction{}, false
}

func sameCalendarDate(a, b time.Time) bool {
	ay, am, ad := a.UTC().Date()
	by, bm, bd := b.UTC().Date()
	return ay == by && am == bm && ad == bd
}

// dedupeTransactions collapses duplicate ExternalIDs using last-write-wins in first-seen order.
func dedupeTransactions(txs []IncomingTransaction) []IncomingTransaction {
	if len(txs) <= 1 {
		return txs
	}
	indexByID := make(map[string]int, len(txs))
	deduped := make([]IncomingTransaction, 0, len(txs))
	for _, tx := range txs {
		if idx, seen := indexByID[tx.ExternalID]; seen {
			deduped[idx] = tx
			continue
		}
		indexByID[tx.ExternalID] = len(deduped)
		deduped = append(deduped, tx)
	}
	return deduped
}

func transactionsEqual(a, b Transaction) bool {
	return a.Amount.Equal(b.Amount) &&
		a.Name == b.Name &&
		stringPtrEqual(a.MerchantName, b.MerchantName) &&
		a.Date.Equal(b.Date) &&
		a.Pending == b.Pending
}

func stringPtrEqual(a, b *string) bool {
	if a == nil && b == nil {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	return *a == *b
}
