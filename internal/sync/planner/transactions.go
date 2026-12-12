package planner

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
			if transactionsEqual(existing, tx) {
				p.plan.Counts.Unchanged++
				continue
			}
			p.plan.Updates = append(p.plan.Updates, UpdateOp{
				ExternalID:    tx.ExternalID,
				TransactionID: existing.TransactionID,
				Amount:        tx.Amount,
				Name:          tx.Name,
				MerchantName:  tx.MerchantName,
				Date:          tx.Date,
				Pending:       tx.Pending,
			})
			p.plan.Counts.Updated++
			continue
		}

		if p.in.SyncCutoffDate != nil && !tx.Pending && tx.Date.Before(*p.in.SyncCutoffDate) {
			p.plan.Counts.Unchanged++
			continue
		}

		p.plan.Inserts = append(p.plan.Inserts, InsertOp{
			ExternalID:   tx.ExternalID,
			Amount:       tx.Amount,
			Name:         tx.Name,
			MerchantName: tx.MerchantName,
			Date:         tx.Date,
			Pending:      tx.Pending,
		})
		p.plan.Counts.Inserted++
	}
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

func transactionsEqual(a ExistingTransaction, b IncomingTransaction) bool {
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
