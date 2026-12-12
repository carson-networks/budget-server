package actions

import (
	"context"
	"fmt"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"

	"github.com/carson-networks/budget-server/internal/storage"
	"github.com/carson-networks/budget-server/internal/storage/account"
	fkstore "github.com/carson-networks/budget-server/internal/storage/financekit"
	"github.com/carson-networks/budget-server/internal/sync/planner"
)

func normalizeFinanceKitTransactions(items []FinanceKitTransactionInput) ([]planner.IncomingTransaction, map[string]*int32) {
	out := make([]planner.IncomingTransaction, 0, len(items))
	mccByID := make(map[string]*int32, len(items))

	for _, item := range items {
		extID := item.FinanceKitTransactionID.String()
		mccByID[extID] = item.MerchantCategoryCode

		amount := item.Amount
		if !item.IsCredit {
			amount = amount.Neg()
		}
		name := item.Description
		if item.MerchantName != nil && *item.MerchantName != "" {
			name = *item.MerchantName
		}

		out = append(out, planner.IncomingTransaction{
			Transaction: planner.Transaction{
				ExternalID:   extID,
				Amount:       amount,
				Name:         name,
				MerchantName: item.MerchantName,
				Date:         item.TransactionDate,
				Pending:      item.Pending,
			},
			Rejected: item.Rejected,
		})
	}
	return out, mccByID
}

func normalizeFinanceKitBalance(accountType account.AccountType, snapshot *FinanceKitBalanceSnapshot) *planner.Balance {
	entry := selectBalanceEntry(accountType, snapshot)
	if entry == nil {
		return nil
	}
	return &planner.Balance{
		Amount: mapBalanceSign(accountType, entry),
		AsOf:   entry.AsOf,
	}
}

func selectBalanceEntry(accountType account.AccountType, snapshot *FinanceKitBalanceSnapshot) *FinanceKitBalanceEntry {
	if accountType == account.AccountTypeCreditCards {
		return snapshot.Booked
	}
	if snapshot.Booked != nil {
		return snapshot.Booked
	}
	return snapshot.Available
}

func mapBalanceSign(accountType account.AccountType, entry *FinanceKitBalanceEntry) decimal.Decimal {
	if accountType == account.AccountTypeCreditCards {
		// Liability: debit (!is_credit) is positive amount owed; credit is negative.
		if entry.IsCredit {
			return entry.Amount.Neg()
		}
		return entry.Amount
	}
	// Asset: credit is positive; debit (!is_credit) is negative.
	if !entry.IsCredit {
		return entry.Amount.Neg()
	}
	return entry.Amount
}

func uuidsToStrings(ids []uuid.UUID) []string {
	if len(ids) == 0 {
		return nil
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = id.String()
	}
	return out
}

type financeKitLinkStore struct {
	writer          *storage.Writer
	accountID       uuid.UUID
	mccByExternalID map[string]*int32
}

func (s *financeKitLinkStore) CreateLink(ctx context.Context, externalID string, transactionID uuid.UUID) error {
	fkTxnID, err := uuid.FromString(externalID)
	if err != nil {
		return fmt.Errorf("parsing financekit transaction id %q: %w", externalID, err)
	}
	return s.writer.FinanceKit.CreateTransactionLink(ctx, &fkstore.TransactionLink{
		FinanceKitTransactionID: fkTxnID,
		TransactionID:           transactionID,
		AccountID:               s.accountID,
		MerchantCategoryCode:    s.mccByExternalID[externalID],
	})
}

func (s *financeKitLinkStore) TouchLink(ctx context.Context, externalID string) error {
	fkTxnID, err := uuid.FromString(externalID)
	if err != nil {
		return fmt.Errorf("parsing financekit transaction id %q: %w", externalID, err)
	}
	return s.writer.FinanceKit.TouchTransactionLink(ctx, fkTxnID)
}

func (s *financeKitLinkStore) DeleteLink(ctx context.Context, externalID string) error {
	fkTxnID, err := uuid.FromString(externalID)
	if err != nil {
		return fmt.Errorf("parsing financekit transaction id %q: %w", externalID, err)
	}
	return s.writer.FinanceKit.DeleteTransactionLink(ctx, fkTxnID)
}
