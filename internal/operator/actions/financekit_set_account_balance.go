package actions

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"

	"github.com/carson-networks/budget-server/internal/storage"
	"github.com/carson-networks/budget-server/internal/storage/account"
)

var ErrFinanceKitCreditLimitOnCashAccount = errors.New("credit limit is not supported on cash accounts")

// FinanceKitBalanceEntry is one parsed Wallet balance entry (available or booked).
type FinanceKitBalanceEntry struct {
	Amount   decimal.Decimal
	IsCredit bool
	AsOf     time.Time
}

// FinanceKitBalanceSnapshot holds the optional available and booked entries from Wallet.
type FinanceKitBalanceSnapshot struct {
	Available *FinanceKitBalanceEntry
	Booked    *FinanceKitBalanceEntry
}

// FinanceKitSetAccountBalance applies raw Wallet balance snapshot and credit limit rules for an account.
type FinanceKitSetAccountBalance struct {
	AccountID       uuid.UUID
	BalanceSnapshot *FinanceKitBalanceSnapshot
	CreditLimit     *decimal.Decimal

	Updated bool

	IAction
}

func (a *FinanceKitSetAccountBalance) Perform(ctx context.Context, writer *storage.Writer) error {
	if a.BalanceSnapshot == nil && a.CreditLimit == nil {
		return nil
	}

	acc, err := writer.Account.FindByIDForUpdate(ctx, a.AccountID)
	if err != nil {
		return fmt.Errorf("finding account: %w", err)
	}

	update := &account.AccountUpdate{}

	if a.CreditLimit != nil {
		if acc.Type == account.AccountTypeCash {
			return ErrFinanceKitCreditLimitOnCashAccount
		}
		update.CreditLimit = a.CreditLimit
	}

	var balanceAsOf *time.Time
	if a.BalanceSnapshot != nil {
		entry := selectBalanceEntry(acc.Type, a.BalanceSnapshot)
		if entry != nil {
			syncRow, err := writer.Sync.FindByAccountID(ctx, a.AccountID)
			if err != nil {
				return fmt.Errorf("finding sync record: %w", err)
			}
			if syncRow == nil || syncRow.BalanceAsOf == nil || !entry.AsOf.Before(*syncRow.BalanceAsOf) {
				bal := mapBalanceSign(acc.Type, entry)
				asOf := entry.AsOf
				update.Balance = &bal
				balanceAsOf = &asOf
			}
		}
	}

	if update.Balance == nil && update.CreditLimit == nil {
		return nil
	}

	if err := writer.Account.Update(ctx, a.AccountID, update); err != nil {
		return fmt.Errorf("updating account balance: %w", err)
	}
	if balanceAsOf != nil {
		if err := writer.Sync.SetBalanceAsOf(ctx, a.AccountID, *balanceAsOf); err != nil {
			return fmt.Errorf("updating sync balance_as_of: %w", err)
		}
	}
	a.Updated = true
	return nil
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
