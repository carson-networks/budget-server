package planner

func planTransactions(plan *SyncPlan, in PlanInput, deleted map[string]struct{}) {
	for _, tx := range dedupeTransactions(in.Transactions) {
		existing, linked := in.Existing[tx.ExternalID]

		if tx.Rejected {
			if linked {
				plan.Deletes = append(plan.Deletes, DeleteOp{
					ExternalID:    tx.ExternalID,
					TransactionID: existing.TransactionID,
				})
				deleted[tx.ExternalID] = struct{}{}
				plan.Counts.Deleted++
			}
			continue
		}

		if linked {
			if transactionsEqual(existing, tx) {
				plan.Counts.Unchanged++
				continue
			}
			plan.Updates = append(plan.Updates, UpdateOp{
				ExternalID:    tx.ExternalID,
				TransactionID: existing.TransactionID,
				Amount:        tx.Amount,
				Name:          tx.Name,
				MerchantName:  tx.MerchantName,
				Date:          tx.Date,
				Pending:       tx.Pending,
			})
			plan.Counts.Updated++
			continue
		}

		if in.SyncCutoffDate != nil && !tx.Pending && tx.Date.Before(*in.SyncCutoffDate) {
			plan.Counts.Unchanged++
			continue
		}

		plan.Inserts = append(plan.Inserts, InsertOp{
			ExternalID:   tx.ExternalID,
			Amount:       tx.Amount,
			Name:         tx.Name,
			MerchantName: tx.MerchantName,
			Date:         tx.Date,
			Pending:      tx.Pending,
		})
		plan.Counts.Inserted++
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
