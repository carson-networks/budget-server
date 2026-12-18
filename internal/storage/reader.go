package storage

import (
	"github.com/carson-networks/budget-server/internal/storage/account"
	apikeystore "github.com/carson-networks/budget-server/internal/storage/apikey"
	"github.com/carson-networks/budget-server/internal/storage/budget"
	"github.com/carson-networks/budget-server/internal/storage/category"
	fkstore "github.com/carson-networks/budget-server/internal/storage/financekit"
	plaidstore "github.com/carson-networks/budget-server/internal/storage/plaid"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
	syncstore "github.com/carson-networks/budget-server/internal/storage/sync"
	"github.com/carson-networks/budget-server/internal/storage/transaction"
	"github.com/stephenafamo/bob"
)

type Reader struct {
	Accounts         *account.Reader
	Transactions     *transaction.Reader
	Categories       *category.Reader
	Budgets          *budget.Reader
	Plaid            plaidstore.IPlaidReader
	FinanceKit       *fkstore.Reader
	Sync             syncstore.ISyncReader
	APIKeys          *apikeystore.Reader
	InstanceSettings settingsstore.IInstanceSettingsReader
}

func NewReader(exec bob.Executor) *Reader {
	return &Reader{
		Accounts:         account.NewReader(exec),
		Transactions:     transaction.NewReader(exec),
		Categories:       category.NewReader(exec),
		Budgets:          budget.NewReader(exec),
		Plaid:            plaidstore.NewReader(exec),
		FinanceKit:       fkstore.NewReader(exec),
		Sync:             syncstore.NewReader(exec),
		APIKeys:          apikeystore.NewReader(exec),
		InstanceSettings: settingsstore.NewInstanceReader(exec),
	}
}
