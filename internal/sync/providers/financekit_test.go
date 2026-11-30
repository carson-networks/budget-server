package providers

import (
	"context"
	"testing"

	"github.com/gofrs/uuid/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	syncstore "github.com/carson-networks/budget-server/internal/storage/sync"
)

func TestFinanceKitProvider_Type(t *testing.T) {
	p := NewFinanceKitProvider()
	assert.Equal(t, syncstore.SyncType_FinanceKit, p.Type())
}

func TestFinanceKitProvider_Sync_ReturnsEmptyResult(t *testing.T) {
	p := NewFinanceKitProvider()
	res, err := p.Sync(context.Background(), nil, []uuid.UUID{uuid.Must(uuid.NewV4())})
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.Empty(t, res.ByAccount)
	assert.Empty(t, res.OnSuccess)
}
