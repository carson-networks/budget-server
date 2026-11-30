package providers

import (
	"context"

	"github.com/gofrs/uuid/v5"

	"github.com/carson-networks/budget-server/internal/storage"
	syncstore "github.com/carson-networks/budget-server/internal/storage/sync"
	budgetsync "github.com/carson-networks/budget-server/internal/sync"
)

// FinanceKitProvider is a no-op sync provider until phase 10 adds silent push notifications.
type FinanceKitProvider struct{}

func NewFinanceKitProvider() *FinanceKitProvider {
	return &FinanceKitProvider{}
}

func (p *FinanceKitProvider) Type() syncstore.SyncType {
	return syncstore.SyncType_FinanceKit
}

func (p *FinanceKitProvider) Sync(_ context.Context, _ *storage.Reader, _ []uuid.UUID) (*budgetsync.SyncResult, error) {
	return &budgetsync.SyncResult{}, nil
}
