package planner

import (
	"testing"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func strPtr(s string) *string { return &s }

func timePtr(t time.Time) *time.Time { return &t }

func decPtr(s string) *decimal.Decimal {
	d := decimal.RequireFromString(s)
	return &d
}

func TestPlanTransactions(t *testing.T) {
	txID := uuid.Must(uuid.NewV4())
	baseTime := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	cutoff := time.Date(2026, 5, 10, 0, 0, 0, 0, time.UTC)
	beforeCutoff := time.Date(2026, 5, 9, 23, 59, 59, 0, time.UTC)
	otherTZ := baseTime.In(time.FixedZone("CDT", -5*3600))

	baseTx := Transaction{
		ExternalID:   "ext-1",
		Amount:       decimal.RequireFromString("-25.50"),
		Name:         "Coffee Shop",
		MerchantName: strPtr("Coffee Shop"),
		Date:         baseTime,
		Pending:      false,
	}
	baseExisting := LinkedTransaction{
		Transaction:   baseTx,
		TransactionID: txID,
	}

	tests := []struct {
		name string
		in   PlanInput
		want SyncPlan
	}{
		{
			name: "insert unlinked transaction",
			in: PlanInput{
				Transactions: []IncomingTransaction{
					{
						Transaction: Transaction{
							ExternalID:   "ext-new",
							Amount:       decimal.RequireFromString("-12.34"),
							Name:         "Bakery",
							MerchantName: strPtr("Bakery"),
							Date:         baseTime,
							Pending:      true,
						},
					},
				},
			},
			want: SyncPlan{
				Inserts: []Transaction{
					{
						ExternalID:   "ext-new",
						Amount:       decimal.RequireFromString("-12.34"),
						Name:         "Bakery",
						MerchantName: strPtr("Bakery"),
						Date:         baseTime,
						Pending:      true,
					},
				},
				Counts: Counts{Inserted: 1},
			},
		},
		{
			name: "skip unlinked booked transaction before cutoff",
			in: PlanInput{
				SyncCutoffDate: timePtr(cutoff),
				Transactions: []IncomingTransaction{
					{
						Transaction: Transaction{
							ExternalID: "ext-old",
							Amount:     decimal.RequireFromString("-10.00"),
							Name:       "Old Store",
							Date:       beforeCutoff,
							Pending:    false,
						},
					},
				},
			},
			want: SyncPlan{
				Counts: Counts{Unchanged: 1},
			},
		},
		{
			name: "insert unlinked pending transaction before cutoff",
			in: PlanInput{
				SyncCutoffDate: timePtr(cutoff),
				Transactions: []IncomingTransaction{
					{
						Transaction: Transaction{
							ExternalID: "ext-pending-old",
							Amount:     decimal.RequireFromString("-10.00"),
							Name:       "Pending Store",
							Date:       beforeCutoff,
							Pending:    true,
						},
					},
				},
			},
			want: SyncPlan{
				Inserts: []Transaction{
					{
						ExternalID: "ext-pending-old",
						Amount:     decimal.RequireFromString("-10.00"),
						Name:       "Pending Store",
						Date:       beforeCutoff,
						Pending:    true,
					},
				},
				Counts: Counts{Inserted: 1},
			},
		},
		{
			name: "insert unlinked booked transaction on cutoff boundary",
			in: PlanInput{
				SyncCutoffDate: timePtr(cutoff),
				Transactions: []IncomingTransaction{
					{
						Transaction: Transaction{
							ExternalID: "ext-boundary",
							Amount:     decimal.RequireFromString("-10.00"),
							Name:       "Boundary Store",
							Date:       cutoff,
							Pending:    false,
						},
					},
				},
			},
			want: SyncPlan{
				Inserts: []Transaction{
					{
						ExternalID: "ext-boundary",
						Amount:     decimal.RequireFromString("-10.00"),
						Name:       "Boundary Store",
						Date:       cutoff,
						Pending:    false,
					},
				},
				Counts: Counts{Inserted: 1},
			},
		},
		{
			name: "unchanged linked transaction with equivalent decimal scale and timezone",
			in: PlanInput{
				Existing: map[string]LinkedTransaction{"ext-1": baseExisting},
				Transactions: []IncomingTransaction{
					{
						Transaction: Transaction{
							ExternalID:   "ext-1",
							Amount:       decimal.RequireFromString("-25.5"),
							Name:         "Coffee Shop",
							MerchantName: strPtr("Coffee Shop"),
							Date:         otherTZ,
							Pending:      false,
						},
					},
				},
			},
			want: SyncPlan{
				Counts: Counts{Unchanged: 1},
			},
		},
		{
			name: "update linked transaction when amount differs",
			in: PlanInput{
				Existing: map[string]LinkedTransaction{"ext-1": baseExisting},
				Transactions: []IncomingTransaction{
					{
						Transaction: Transaction{
							ExternalID:   "ext-1",
							Amount:       decimal.RequireFromString("-28.00"),
							Name:         "Coffee Shop",
							MerchantName: strPtr("Coffee Shop"),
							Date:         baseTime,
							Pending:      false,
						},
					},
				},
			},
			want: SyncPlan{
				Updates: []LinkedTransaction{
					{
						Transaction: Transaction{
							ExternalID:   "ext-1",
							Amount:       decimal.RequireFromString("-28.00"),
							Name:         "Coffee Shop",
							MerchantName: strPtr("Coffee Shop"),
							Date:         baseTime,
							Pending:      false,
						},
						TransactionID: txID,
					},
				},
				Counts: Counts{Updated: 1},
			},
		},
		{
			name: "update linked transaction when name differs",
			in: PlanInput{
				Existing: map[string]LinkedTransaction{"ext-1": baseExisting},
				Transactions: []IncomingTransaction{
					{
						Transaction: Transaction{
							ExternalID:   "ext-1",
							Amount:       decimal.RequireFromString("-25.50"),
							Name:         "Renamed Shop",
							MerchantName: strPtr("Coffee Shop"),
							Date:         baseTime,
							Pending:      false,
						},
					},
				},
			},
			want: SyncPlan{
				Updates: []LinkedTransaction{
					{
						Transaction: Transaction{
							ExternalID:   "ext-1",
							Amount:       decimal.RequireFromString("-25.50"),
							Name:         "Renamed Shop",
							MerchantName: strPtr("Coffee Shop"),
							Date:         baseTime,
							Pending:      false,
						},
						TransactionID: txID,
					},
				},
				Counts: Counts{Updated: 1},
			},
		},
		{
			name: "update linked transaction when merchant name changes from non-nil to nil",
			in: PlanInput{
				Existing: map[string]LinkedTransaction{"ext-1": baseExisting},
				Transactions: []IncomingTransaction{
					{
						Transaction: Transaction{
							ExternalID:   "ext-1",
							Amount:       decimal.RequireFromString("-25.50"),
							Name:         "Coffee Shop",
							MerchantName: nil,
							Date:         baseTime,
							Pending:      false,
						},
					},
				},
			},
			want: SyncPlan{
				Updates: []LinkedTransaction{
					{
						Transaction: Transaction{
							ExternalID:   "ext-1",
							Amount:       decimal.RequireFromString("-25.50"),
							Name:         "Coffee Shop",
							MerchantName: nil,
							Date:         baseTime,
							Pending:      false,
						},
						TransactionID: txID,
					},
				},
				Counts: Counts{Updated: 1},
			},
		},
		{
			name: "update linked transaction when date differs",
			in: PlanInput{
				Existing: map[string]LinkedTransaction{"ext-1": baseExisting},
				Transactions: []IncomingTransaction{
					{
						Transaction: Transaction{
							ExternalID:   "ext-1",
							Amount:       decimal.RequireFromString("-25.50"),
							Name:         "Coffee Shop",
							MerchantName: strPtr("Coffee Shop"),
							Date:         baseTime.Add(time.Hour),
							Pending:      false,
						},
					},
				},
			},
			want: SyncPlan{
				Updates: []LinkedTransaction{
					{
						Transaction: Transaction{
							ExternalID:   "ext-1",
							Amount:       decimal.RequireFromString("-25.50"),
							Name:         "Coffee Shop",
							MerchantName: strPtr("Coffee Shop"),
							Date:         baseTime.Add(time.Hour),
							Pending:      false,
						},
						TransactionID: txID,
					},
				},
				Counts: Counts{Updated: 1},
			},
		},
		{
			name: "update linked transaction when pending differs",
			in: PlanInput{
				Existing: map[string]LinkedTransaction{"ext-1": baseExisting},
				Transactions: []IncomingTransaction{
					{
						Transaction: Transaction{
							ExternalID:   "ext-1",
							Amount:       decimal.RequireFromString("-25.50"),
							Name:         "Coffee Shop",
							MerchantName: strPtr("Coffee Shop"),
							Date:         baseTime,
							Pending:      true,
						},
					},
				},
			},
			want: SyncPlan{
				Updates: []LinkedTransaction{
					{
						Transaction: Transaction{
							ExternalID:   "ext-1",
							Amount:       decimal.RequireFromString("-25.50"),
							Name:         "Coffee Shop",
							MerchantName: strPtr("Coffee Shop"),
							Date:         baseTime,
							Pending:      true,
						},
						TransactionID: txID,
					},
				},
				Counts: Counts{Updated: 1},
			},
		},
		{
			name: "rejected linked transaction emits delete",
			in: PlanInput{
				Existing: map[string]LinkedTransaction{"ext-1": baseExisting},
				Transactions: []IncomingTransaction{
					{
						Transaction: Transaction{ExternalID: "ext-1"},
						Rejected:    true,
					},
				},
			},
			want: SyncPlan{
				Deletes: []DeleteOp{
					{ExternalID: "ext-1", TransactionID: txID},
				},
				Counts: Counts{Deleted: 1},
			},
		},
		{
			name: "rejected unlinked transaction is skipped",
			in: PlanInput{
				Transactions: []IncomingTransaction{
					{
						Transaction: Transaction{ExternalID: "ext-unknown"},
						Rejected:    true,
					},
				},
			},
			want: SyncPlan{},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := New(tc.in).Plan()
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestPlanDeletesAndReconcile(t *testing.T) {
	txID1 := uuid.Must(uuid.NewV4())
	txID2 := uuid.Must(uuid.NewV4())
	txID3 := uuid.Must(uuid.NewV4())
	cutoff := time.Date(2026, 5, 10, 0, 0, 0, 0, time.UTC)

	existing := map[string]LinkedTransaction{
		"ext-a": {Transaction: Transaction{ExternalID: "ext-a", Date: cutoff.Add(-24 * time.Hour)}, TransactionID: txID1},
		"ext-b": {Transaction: Transaction{ExternalID: "ext-b", Date: cutoff}, TransactionID: txID2},
		"ext-c": {Transaction: Transaction{ExternalID: "ext-c", Date: cutoff.Add(24 * time.Hour)}, TransactionID: txID3},
	}

	tests := []struct {
		name string
		in   PlanInput
		want SyncPlan
	}{
		{
			name: "delete existing IDs and skip unknown or duplicate IDs",
			in: PlanInput{
				Existing:   existing,
				DeletedIDs: []string{"ext-b", "ext-unknown", "ext-b"},
			},
			want: SyncPlan{
				Deletes: []DeleteOp{
					{ExternalID: "ext-b", TransactionID: txID2},
				},
				Counts: Counts{Deleted: 1},
			},
		},
		{
			name: "do not double-delete ID already rejected in transactions",
			in: PlanInput{
				Existing: existing,
				Transactions: []IncomingTransaction{
					{Transaction: Transaction{ExternalID: "ext-b"}, Rejected: true},
				},
				DeletedIDs: []string{"ext-b"},
			},
			want: SyncPlan{
				Deletes: []DeleteOp{
					{ExternalID: "ext-b", TransactionID: txID2},
				},
				Counts: Counts{Deleted: 1},
			},
		},
		{
			name: "reconcile disabled ignores present IDs",
			in: PlanInput{
				Existing:   existing,
				Reconcile:  false,
				PresentIDs: []string{"ext-a"},
			},
			want: SyncPlan{},
		},
		{
			name: "reconcile deletes missing IDs in sorted order without double-deleting",
			in: PlanInput{
				Existing:   existing,
				DeletedIDs: []string{"ext-b"},
				Reconcile:  true,
				PresentIDs: []string{"ext-c"},
			},
			want: SyncPlan{
				Deletes: []DeleteOp{
					{ExternalID: "ext-b", TransactionID: txID2},
					{ExternalID: "ext-a", TransactionID: txID1},
				},
				Counts: Counts{Deleted: 2},
			},
		},
		{
			name: "reconcile with cutoff keeps pre-cutoff existing transactions",
			in: PlanInput{
				Existing:       existing,
				SyncCutoffDate: timePtr(cutoff),
				Reconcile:      true,
				PresentIDs:     []string{"ext-c"},
			},
			want: SyncPlan{
				Deletes: []DeleteOp{
					{ExternalID: "ext-b", TransactionID: txID2},
				},
				Counts: Counts{Deleted: 1},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := New(tc.in).Plan()
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestPlanBalanceAndCreditLimit(t *testing.T) {
	t1 := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)
	t2 := t1.Add(time.Hour)
	t0 := t1.Add(-time.Hour)

	tests := []struct {
		name string
		in   PlanInput
		want SyncPlan
	}{
		{
			name: "nil balance and nil credit limit",
			in:   PlanInput{},
			want: SyncPlan{},
		},
		{
			name: "balance emitted when no existing as-of",
			in: PlanInput{
				Balance: &Balance{
					Amount: decimal.RequireFromString("150.00"),
					AsOf:   t1,
				},
			},
			want: SyncPlan{
				Balance: &Balance{
					Amount: decimal.RequireFromString("150.00"),
					AsOf:   t1,
				},
			},
		},
		{
			name: "balance emitted when newer than existing as-of",
			in: PlanInput{
				Balance: &Balance{
					Amount: decimal.RequireFromString("175.00"),
					AsOf:   t2,
				},
				ExistingBalanceAsOf: timePtr(t1),
			},
			want: SyncPlan{
				Balance: &Balance{
					Amount: decimal.RequireFromString("175.00"),
					AsOf:   t2,
				},
			},
		},
		{
			name: "balance emitted when equal to existing as-of",
			in: PlanInput{
				Balance: &Balance{
					Amount: decimal.RequireFromString("175.00"),
					AsOf:   t1,
				},
				ExistingBalanceAsOf: timePtr(t1),
			},
			want: SyncPlan{
				Balance: &Balance{
					Amount: decimal.RequireFromString("175.00"),
					AsOf:   t1,
				},
			},
		},
		{
			name: "stale balance skipped when older than existing as-of",
			in: PlanInput{
				Balance: &Balance{
					Amount: decimal.RequireFromString("100.00"),
					AsOf:   t0,
				},
				ExistingBalanceAsOf: timePtr(t1),
			},
			want: SyncPlan{},
		},
		{
			name: "credit limit passed through",
			in: PlanInput{
				CreditLimit: decPtr("5000.00"),
			},
			want: SyncPlan{
				CreditLimit: decPtr("5000.00"),
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := New(tc.in).Plan()
			assert.Equal(t, tc.want, got)
			if tc.in.CreditLimit != nil {
				require.NotNil(t, got.CreditLimit)
				assert.NotSame(t, tc.in.CreditLimit, got.CreditLimit)
			}
		})
	}
}

func TestPlanDeduplication(t *testing.T) {
	txID := uuid.Must(uuid.NewV4())
	baseTime := time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name string
		in   PlanInput
		want SyncPlan
	}{
		{
			name: "last write wins in deterministic first-seen order",
			in: PlanInput{
				Transactions: []IncomingTransaction{
					{Transaction: Transaction{ExternalID: "ext-1", Amount: decimal.RequireFromString("-10.00"), Name: "First", Date: baseTime, Pending: true}},
					{Transaction: Transaction{ExternalID: "ext-2", Amount: decimal.RequireFromString("-20.00"), Name: "Second", Date: baseTime}},
					{Transaction: Transaction{ExternalID: "ext-1", Amount: decimal.RequireFromString("-15.00"), Name: "Updated First", Date: baseTime, Pending: false}},
				},
			},
			want: SyncPlan{
				Inserts: []Transaction{
					{ExternalID: "ext-1", Amount: decimal.RequireFromString("-15.00"), Name: "Updated First", Date: baseTime, Pending: false},
					{ExternalID: "ext-2", Amount: decimal.RequireFromString("-20.00"), Name: "Second", Date: baseTime},
				},
				Counts: Counts{Inserted: 2},
			},
		},
		{
			name: "later rejection supersedes earlier insert for unlinked transaction",
			in: PlanInput{
				Transactions: []IncomingTransaction{
					{Transaction: Transaction{ExternalID: "ext-1", Amount: decimal.RequireFromString("-10.00"), Name: "Temp", Date: baseTime}},
					{Transaction: Transaction{ExternalID: "ext-1"}, Rejected: true},
				},
			},
			want: SyncPlan{},
		},
		{
			name: "later rejection supersedes earlier update for linked transaction",
			in: PlanInput{
				Existing: map[string]LinkedTransaction{
					"ext-1": {Transaction: Transaction{ExternalID: "ext-1", Amount: decimal.RequireFromString("-10.00"), Name: "Old", Date: baseTime}, TransactionID: txID},
				},
				Transactions: []IncomingTransaction{
					{Transaction: Transaction{ExternalID: "ext-1", Amount: decimal.RequireFromString("-12.00"), Name: "New", Date: baseTime}},
					{Transaction: Transaction{ExternalID: "ext-1"}, Rejected: true},
				},
			},
			want: SyncPlan{
				Deletes: []DeleteOp{
					{ExternalID: "ext-1", TransactionID: txID},
				},
				Counts: Counts{Deleted: 1},
			},
		},
		{
			name: "later normal transaction supersedes earlier rejection",
			in: PlanInput{
				Transactions: []IncomingTransaction{
					{Transaction: Transaction{ExternalID: "ext-1"}, Rejected: true},
					{Transaction: Transaction{ExternalID: "ext-1", Amount: decimal.RequireFromString("-10.00"), Name: "Restored", Date: baseTime}},
				},
			},
			want: SyncPlan{
				Inserts: []Transaction{
					{ExternalID: "ext-1", Amount: decimal.RequireFromString("-10.00"), Name: "Restored", Date: baseTime},
				},
				Counts: Counts{Inserted: 1},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := New(tc.in).Plan()
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestPlanOverlapRekey(t *testing.T) {
	txID1 := uuid.Must(uuid.NewV4())
	txID2 := uuid.Must(uuid.NewV4())
	cutoff := time.Date(2026, 5, 1, 0, 0, 0, 0, time.UTC)
	overlapDay := time.Date(2026, 5, 10, 14, 0, 0, 0, time.UTC)
	sameDayLater := time.Date(2026, 5, 10, 18, 30, 0, 0, time.UTC)
	beforeCutoff := time.Date(2026, 4, 20, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name string
		in   PlanInput
		want SyncPlan
	}{
		{
			name: "re-keys matching booked overlap transaction without updating row",
			in: PlanInput{
				SyncCutoffDate: timePtr(cutoff),
				Unclaimed: []LinkedTransaction{
					{
						Transaction:   Transaction{ExternalID: "old-1", Amount: decimal.RequireFromString("-15.00"), Name: "Coffee", Date: overlapDay},
						TransactionID: txID1,
					},
				},
				Transactions: []IncomingTransaction{
					{Transaction: Transaction{ExternalID: "new-1", Amount: decimal.RequireFromString("-15.00"), Name: "Coffee", Date: overlapDay}},
				},
			},
			want: SyncPlan{
				Rekeys: []RekeyOp{
					{OldExternalID: "old-1", NewExternalID: "new-1", TransactionID: txID1},
				},
				Counts: Counts{Unchanged: 1},
			},
		},
		{
			name: "pending to booked across take-over re-keys and updates in place",
			in: PlanInput{
				SyncCutoffDate: timePtr(cutoff),
				Unclaimed: []LinkedTransaction{
					{
						Transaction:   Transaction{ExternalID: "old-p", Amount: decimal.RequireFromString("-25.00"), Name: "Dinner", Date: overlapDay, Pending: true},
						TransactionID: txID1,
					},
				},
				Transactions: []IncomingTransaction{
					{Transaction: Transaction{ExternalID: "new-b", Amount: decimal.RequireFromString("-25.00"), Name: "Dinner", Date: sameDayLater, Pending: false}},
				},
			},
			want: SyncPlan{
				Rekeys: []RekeyOp{
					{OldExternalID: "old-p", NewExternalID: "new-b", TransactionID: txID1},
				},
				Updates: []LinkedTransaction{
					{
						Transaction:   Transaction{ExternalID: "new-b", Amount: decimal.RequireFromString("-25.00"), Name: "Dinner", Date: sameDayLater, Pending: false},
						TransactionID: txID1,
					},
				},
				Counts: Counts{Updated: 1},
			},
		},
		{
			name: "two identical charges on same day claim distinct unclaimed links",
			in: PlanInput{
				SyncCutoffDate: timePtr(cutoff),
				Unclaimed: []LinkedTransaction{
					{Transaction: Transaction{ExternalID: "old-1", Amount: decimal.RequireFromString("-5.00"), Name: "Starbucks", Date: overlapDay}, TransactionID: txID1},
					{Transaction: Transaction{ExternalID: "old-2", Amount: decimal.RequireFromString("-5.00"), Name: "Starbucks", Date: overlapDay}, TransactionID: txID2},
				},
				Transactions: []IncomingTransaction{
					{Transaction: Transaction{ExternalID: "new-1", Amount: decimal.RequireFromString("-5.00"), Name: "Starbucks", Date: overlapDay}},
					{Transaction: Transaction{ExternalID: "new-2", Amount: decimal.RequireFromString("-5.00"), Name: "Starbucks", Date: overlapDay}},
				},
			},
			want: SyncPlan{
				Rekeys: []RekeyOp{
					{OldExternalID: "old-1", NewExternalID: "new-1", TransactionID: txID1},
					{OldExternalID: "old-2", NewExternalID: "new-2", TransactionID: txID2},
				},
				Counts: Counts{Unchanged: 2},
			},
		},
		{
			name: "second identical charge inserts when only one unclaimed link exists",
			in: PlanInput{
				SyncCutoffDate: timePtr(cutoff),
				Unclaimed: []LinkedTransaction{
					{Transaction: Transaction{ExternalID: "old-1", Amount: decimal.RequireFromString("-5.00"), Name: "Starbucks", Date: overlapDay}, TransactionID: txID1},
				},
				Transactions: []IncomingTransaction{
					{Transaction: Transaction{ExternalID: "new-1", Amount: decimal.RequireFromString("-5.00"), Name: "Starbucks", Date: overlapDay}},
					{Transaction: Transaction{ExternalID: "new-2", Amount: decimal.RequireFromString("-5.00"), Name: "Starbucks", Date: overlapDay}},
				},
			},
			want: SyncPlan{
				Rekeys: []RekeyOp{
					{OldExternalID: "old-1", NewExternalID: "new-1", TransactionID: txID1},
				},
				Inserts: []Transaction{
					{ExternalID: "new-2", Amount: decimal.RequireFromString("-5.00"), Name: "Starbucks", Date: overlapDay},
				},
				Counts: Counts{Inserted: 1, Unchanged: 1},
			},
		},
		{
			name: "pre-cutover booked transaction is skipped without re-keying",
			in: PlanInput{
				SyncCutoffDate: timePtr(cutoff),
				Unclaimed: []LinkedTransaction{
					{Transaction: Transaction{ExternalID: "old-1", Amount: decimal.RequireFromString("-10.00"), Name: "Old", Date: beforeCutoff}, TransactionID: txID1},
				},
				Transactions: []IncomingTransaction{
					{Transaction: Transaction{ExternalID: "new-1", Amount: decimal.RequireFromString("-10.00"), Name: "Old", Date: beforeCutoff}},
				},
			},
			want: SyncPlan{
				Counts: Counts{Unchanged: 1},
			},
		},
		{
			name: "non-matching date inserts new transaction instead of re-keying",
			in: PlanInput{
				SyncCutoffDate: timePtr(cutoff),
				Unclaimed: []LinkedTransaction{
					{Transaction: Transaction{ExternalID: "old-1", Amount: decimal.RequireFromString("-15.00"), Name: "Coffee", Date: overlapDay.Add(-24 * time.Hour)}, TransactionID: txID1},
				},
				Transactions: []IncomingTransaction{
					{Transaction: Transaction{ExternalID: "new-1", Amount: decimal.RequireFromString("-15.00"), Name: "Coffee", Date: overlapDay}},
				},
			},
			want: SyncPlan{
				Inserts: []Transaction{
					{ExternalID: "new-1", Amount: decimal.RequireFromString("-15.00"), Name: "Coffee", Date: overlapDay},
				},
				Counts: Counts{Inserted: 1},
			},
		},
		{
			name: "re-keyed link is not deleted by reconcile in the same batch",
			in: PlanInput{
				SyncCutoffDate: timePtr(cutoff),
				Reconcile:      true,
				PresentIDs:     []string{"new-1"},
				Existing: map[string]LinkedTransaction{
					"old-1": {Transaction: Transaction{ExternalID: "old-1", Amount: decimal.RequireFromString("-15.00"), Name: "Coffee", Date: overlapDay}, TransactionID: txID1},
				},
				Unclaimed: []LinkedTransaction{
					{Transaction: Transaction{ExternalID: "old-1", Amount: decimal.RequireFromString("-15.00"), Name: "Coffee", Date: overlapDay}, TransactionID: txID1},
				},
				Transactions: []IncomingTransaction{
					{Transaction: Transaction{ExternalID: "new-1", Amount: decimal.RequireFromString("-15.00"), Name: "Coffee", Date: overlapDay}},
				},
			},
			want: SyncPlan{
				Rekeys: []RekeyOp{
					{OldExternalID: "old-1", NewExternalID: "new-1", TransactionID: txID1},
				},
				Counts: Counts{Unchanged: 1},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := New(tc.in).Plan()
			assert.Equal(t, tc.want, got)
		})
	}
}
