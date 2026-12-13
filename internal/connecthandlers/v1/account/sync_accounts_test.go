package v1Account

import (
	"context"
	"errors"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/gofrs/uuid/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	account "github.com/carson-networks/budget-server/internal/connecthandlers/gen/account/v1"
	connecthandlers "github.com/carson-networks/budget-server/internal/connecthandlers/v1"
	budgetsync "github.com/carson-networks/budget-server/internal/sync"
)

func TestSyncAccounts_EmptyAccountIDsSucceeds(t *testing.T) {
	mockOrchestrator := budgetsync.NewMockIOrchestrator(t)
	mockOrchestrator.EXPECT().Sync(mock.Anything, []uuid.UUID{}).Return(nil)

	svc := &Service{Deps: connecthandlers.Deps{Orchestrator: mockOrchestrator}}

	resp, err := svc.SyncAccounts(context.Background(), &account.SyncAccountsRequest{})
	require.NoError(t, err)
	require.NotNil(t, resp)
}

func TestSyncAccounts_ValidAccountIDsPassesParsedUUIDs(t *testing.T) {
	acc1ID := uuid.Must(uuid.NewV4())
	acc2ID := uuid.Must(uuid.NewV4())

	mockOrchestrator := budgetsync.NewMockIOrchestrator(t)
	mockOrchestrator.EXPECT().Sync(mock.Anything, []uuid.UUID{acc1ID, acc2ID}).Return(nil)

	svc := &Service{Deps: connecthandlers.Deps{Orchestrator: mockOrchestrator}}

	resp, err := svc.SyncAccounts(context.Background(), &account.SyncAccountsRequest{
		AccountIds: []string{acc1ID.String(), acc2ID.String()},
	})
	require.NoError(t, err)
	require.NotNil(t, resp)
}

func TestSyncAccounts_InvalidUUIDReturnsInvalidArgument(t *testing.T) {
	mockOrchestrator := budgetsync.NewMockIOrchestrator(t)
	svc := &Service{Deps: connecthandlers.Deps{Orchestrator: mockOrchestrator}}

	resp, err := svc.SyncAccounts(context.Background(), &account.SyncAccountsRequest{
		AccountIds: []string{"not-a-uuid"},
	})
	assert.Nil(t, resp)
	require.Error(t, err)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestSyncAccounts_SyncInProgressReturnsAborted(t *testing.T) {
	mockOrchestrator := budgetsync.NewMockIOrchestrator(t)
	mockOrchestrator.EXPECT().Sync(mock.Anything, []uuid.UUID{}).Return(budgetsync.ErrSyncInProgress)

	svc := &Service{Deps: connecthandlers.Deps{Orchestrator: mockOrchestrator}}

	resp, err := svc.SyncAccounts(context.Background(), &account.SyncAccountsRequest{})
	assert.Nil(t, resp)
	require.Error(t, err)
	assert.Equal(t, connect.CodeAborted, connect.CodeOf(err))
	assert.Contains(t, err.Error(), "sync already in progress")
}

func TestSyncAccounts_OrchestratorErrorReturnsInternal(t *testing.T) {
	mockOrchestrator := budgetsync.NewMockIOrchestrator(t)
	mockOrchestrator.EXPECT().Sync(mock.Anything, []uuid.UUID{}).Return(errors.New("plaid api unavailable"))

	svc := &Service{Deps: connecthandlers.Deps{Orchestrator: mockOrchestrator}}

	resp, err := svc.SyncAccounts(context.Background(), &account.SyncAccountsRequest{})
	assert.Nil(t, resp)
	require.Error(t, err)
	assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}
