package connecthandlers

import (
	"github.com/carson-networks/budget-server/internal/operator"
	plaidclient "github.com/carson-networks/budget-server/internal/plaid"
	"github.com/carson-networks/budget-server/internal/settings"
	"github.com/carson-networks/budget-server/internal/storage"
	budgetsync "github.com/carson-networks/budget-server/internal/sync"
)

// IStorage is the storage read access handlers use; writes go through Operator.
type IStorage interface {
	Read() *storage.Reader
}

// Deps are shared dependencies for all Connect service handlers.
type Deps struct {
	Storage      IStorage
	Operator     operator.IProcessor
	PlaidClient  *plaidclient.Client
	Orchestrator budgetsync.IOrchestrator
	Notifier     *settings.Notifier
}
