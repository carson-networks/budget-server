package planner

func (r *planRun) applyTransactions() {
	for _, tx := range dedupeTransactions(r.in.Transactions) {
		existing, linked := r.in.Existing[tx.ExternalID]

		if tx.Rejected {
			if linked {
				r.recordDelete(tx.ExternalID, existing.TransactionID)
			}
			continue
		}

		if linked {
			if transactionsEqual(existing, tx) {
				r.plan.Counts.Unchanged++
				continue
			}
			r.plan.Updates = append(r.plan.Updates, UpdateOp{
				ExternalID:    tx.ExternalID,
				TransactionID: existing.TransactionID,
				Amount:        tx.Amount,
				Name:          tx.Name,
				MerchantName:  tx.MerchantName,
				Date:          tx.Date,
				Pending:       tx.Pending,
			})
			r.plan.Counts.Updated++
			continue
		}

		if r.in.SyncCutoffDate != nil && !tx.Pending && tx.Date.Before(*r.in.SyncCutoffDate) {
			r.plan.Counts.Unchanged++
			continue
		}

		r.plan.Inserts = append(r.plan.Inserts, InsertOp{
			ExternalID:   tx.ExternalID,
			Amount:       tx.Amount,
			Name:         tx.Name,
			MerchantName: tx.MerchantName,
			Date:         tx.Date,
			Pending:      tx.Pending,
		})
		r.plan.Counts.Inserted++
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
