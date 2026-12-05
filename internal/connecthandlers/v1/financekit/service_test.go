package v1FinanceKit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/auth"
	account "github.com/carson-networks/budget-server/internal/connecthandlers/gen/account/v1"
	financekit "github.com/carson-networks/budget-server/internal/connecthandlers/gen/financekit/v1"
	"github.com/carson-networks/budget-server/internal/connecthandlers/v1"
	"github.com/carson-networks/budget-server/internal/operator"
	"github.com/carson-networks/budget-server/internal/operator/actions"
	storageaccount "github.com/carson-networks/budget-server/internal/storage/account"
	apikeystore "github.com/carson-networks/budget-server/internal/storage/apikey"
	fkstore "github.com/carson-networks/budget-server/internal/storage/financekit"
	syncstore "github.com/carson-networks/budget-server/internal/storage/sync"
	"github.com/carson-networks/budget-server/internal/version"
)

func authContext(keyID uuid.UUID, name string) context.Context {
	return auth.WithKeyInfo(context.Background(), auth.KeyInfo{
		ID:   keyID,
		Name: name,
	})
}

func TestService_GetStatus_MissingKeyInfo(t *testing.T) {
	svc := &Service{}
	_, err := svc.GetStatus(context.Background(), &financekit.GetStatusRequest{})
	require.Error(t, err)
	assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
}

func TestService_GetStatus_Authenticated(t *testing.T) {
	svc := &Service{}
	ctx := authContext(uuid.Must(uuid.NewV4()), "Test iPhone")
	res, err := svc.GetStatus(ctx, &financekit.GetStatusRequest{})
	require.NoError(t, err)
	assert.Equal(t, "Test iPhone", res.GetKeyName())
	assert.Equal(t, version.Version, res.GetServerVersion())
}

func TestService_RemainingRPCsAreUnimplemented(t *testing.T) {
	connectServer := connect.NewServer()
	financekit.RegisterFinanceKitServiceHandler(connectServer, &Service{})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, connectServer)
	server := httptest.NewServer(mux)
	defer server.Close()
	client := financekit.NewFinanceKitServiceClient(connect.NewClient(connecthttp.NewTransport(server.Client(), server.URL)))

	_, err := client.PushChanges(context.Background(), &financekit.PushChangesRequest{})
	require.Error(t, err)
	assert.Equal(t, connect.CodeUnimplemented, connect.CodeOf(err))
}

func TestBuildListAccountsResponse_ExcludesManualAndPlaidAndMapsOwnership(t *testing.T) {
	callerKeyID := uuid.Must(uuid.NewV4())
	otherKeyID := uuid.Must(uuid.NewV4())
	revokedKeyID := uuid.Must(uuid.NewV4())
	revokedAt := time.Date(2026, 2, 1, 0, 0, 0, 0, time.UTC)

	manualAccID := uuid.Must(uuid.NewV4())
	plaidAccID := uuid.Must(uuid.NewV4())
	fkOwnedID := uuid.Must(uuid.NewV4())
	fkOtherID := uuid.Must(uuid.NewV4())
	fkRevokedID := uuid.Must(uuid.NewV4())

	fkLink1 := uuid.Must(uuid.NewV4())
	fkLink2 := uuid.Must(uuid.NewV4())
	fkLink3 := uuid.Must(uuid.NewV4())
	created := time.Date(2026, 1, 10, 0, 0, 0, 0, time.UTC)

	syncs := []*syncstore.Sync{
		{AccountID: plaidAccID, SyncType: syncstore.SyncType_Plaid},
		{AccountID: fkOwnedID, SyncType: syncstore.SyncType_FinanceKit},
		{AccountID: fkOtherID, SyncType: syncstore.SyncType_FinanceKit},
		{AccountID: fkRevokedID, SyncType: syncstore.SyncType_FinanceKit},
	}
	accounts := []*storageaccount.Account{
		{ID: manualAccID, Name: "Cash", Type: storageaccount.AccountTypeCash, CreatedAt: created},
		{ID: plaidAccID, Name: "Chase", Type: storageaccount.AccountTypeCash, CreatedAt: created},
		{ID: fkOwnedID, Name: "Apple Card", Type: storageaccount.AccountTypeCreditCards, SubType: "apple_card", Balance: decimal.NewFromInt(125), CreatedAt: created},
		{ID: fkOtherID, Name: "Apple Savings", Type: storageaccount.AccountTypeCash, SubType: "apple_savings", Balance: decimal.NewFromInt(1000), CreatedAt: created},
		{ID: fkRevokedID, Name: "Apple Cash", Type: storageaccount.AccountTypeCash, SubType: "apple_cash", Balance: decimal.NewFromInt(50), CreatedAt: created},
	}
	links := []*fkstore.AccountLink{
		{FinanceKitAccountID: fkLink1, AccountID: fkOwnedID, APIKeyID: callerKeyID, InstitutionName: "Apple", TransactionToken: []byte("tok-1"), SyncVersion: 7, NeedsReconcile: true},
		{FinanceKitAccountID: fkLink2, AccountID: fkOtherID, APIKeyID: otherKeyID, InstitutionName: "Apple", TransactionToken: []byte("secret-other"), SyncVersion: 3},
		{FinanceKitAccountID: fkLink3, AccountID: fkRevokedID, APIKeyID: revokedKeyID, InstitutionName: "Apple", TransactionToken: []byte("secret-revoked"), SyncVersion: 2},
	}
	keys := []*apikeystore.APIKey{
		{ID: callerKeyID, Name: "My iPhone"},
		{ID: otherKeyID, Name: "Partner iPhone"},
		{ID: revokedKeyID, Name: "Old iPhone", RevokedAt: &revokedAt},
	}

	res := buildListAccountsResponse(callerKeyID, syncs, accounts, links, keys)
	require.Len(t, res.Accounts, 3)

	assert.Equal(t, fkOwnedID.String(), res.Accounts[0].GetAccount().GetId())
	assert.Equal(t, account.AccountIntegration_ACCOUNT_INTEGRATION_FINANCEKIT, res.Accounts[0].GetAccount().GetIntegration())
	assert.Equal(t, []string{fkLink1.String()}, res.Accounts[0].GetFinancekitAccountIds())
	assert.Equal(t, "My iPhone", res.Accounts[0].GetOwnerKeyName())
	assert.True(t, res.Accounts[0].GetOwnedByCaller())
	require.Len(t, res.Accounts[0].GetSyncStates(), 1)
	assert.Equal(t, fkLink1.String(), res.Accounts[0].GetSyncStates()[0].GetFinancekitAccountId())
	assert.Equal(t, []byte("tok-1"), res.Accounts[0].GetSyncStates()[0].GetTransactionToken())
	assert.Equal(t, int64(7), res.Accounts[0].GetSyncStates()[0].GetSyncVersion())
	assert.True(t, res.Accounts[0].GetSyncStates()[0].GetNeedsReconcile())

	assert.Equal(t, fkOtherID.String(), res.Accounts[1].GetAccount().GetId())
	assert.Equal(t, []string{fkLink2.String()}, res.Accounts[1].GetFinancekitAccountIds())
	assert.Equal(t, "Partner iPhone", res.Accounts[1].GetOwnerKeyName())
	assert.False(t, res.Accounts[1].GetOwnedByCaller())
	assert.Empty(t, res.Accounts[1].GetSyncStates())

	assert.Equal(t, fkRevokedID.String(), res.Accounts[2].GetAccount().GetId())
	assert.Equal(t, []string{fkLink3.String()}, res.Accounts[2].GetFinancekitAccountIds())
	assert.Equal(t, "", res.Accounts[2].GetOwnerKeyName())
	assert.False(t, res.Accounts[2].GetOwnedByCaller())
	assert.Empty(t, res.Accounts[2].GetSyncStates())
}

func TestService_LinkAccount_ValidationErrors(t *testing.T) {
	validFKID := uuid.Must(uuid.NewV4()).String()
	ctx := authContext(uuid.Must(uuid.NewV4()), "Test iPhone")
	svc := &Service{}

	for _, tc := range []struct {
		name string
		req  *financekit.LinkAccountRequest
	}{
		{
			name: "invalid financekit_account_id",
			req: &financekit.LinkAccountRequest{
				FinancekitAccountId: "not-a-uuid",
				Target: &financekit.LinkAccountRequest_NewAccount{
					NewAccount: &financekit.NewAccount{
						Name:         "Apple Card",
						Type:         account.AccountType_ACCOUNT_TYPE_CREDIT_CARDS,
						CurrencyCode: "USD",
					},
				},
			},
		},
		{
			name: "missing target",
			req: &financekit.LinkAccountRequest{
				FinancekitAccountId: validFKID,
			},
		},
		{
			name: "empty account name",
			req: &financekit.LinkAccountRequest{
				FinancekitAccountId: validFKID,
				Target: &financekit.LinkAccountRequest_NewAccount{
					NewAccount: &financekit.NewAccount{
						Name:         "   ",
						Type:         account.AccountType_ACCOUNT_TYPE_CREDIT_CARDS,
						CurrencyCode: "USD",
					},
				},
			},
		},
		{
			name: "unspecified account type",
			req: &financekit.LinkAccountRequest{
				FinancekitAccountId: validFKID,
				Target: &financekit.LinkAccountRequest_NewAccount{
					NewAccount: &financekit.NewAccount{
						Name:         "Apple Card",
						Type:         account.AccountType_ACCOUNT_TYPE_UNSPECIFIED,
						CurrencyCode: "USD",
					},
				},
			},
		},
		{
			name: "non-USD currency refused",
			req: &financekit.LinkAccountRequest{
				FinancekitAccountId: validFKID,
				Target: &financekit.LinkAccountRequest_NewAccount{
					NewAccount: &financekit.NewAccount{
						Name:         "Euro Card",
						Type:         account.AccountType_ACCOUNT_TYPE_CREDIT_CARDS,
						CurrencyCode: "EUR",
					},
				},
			},
		},
		{
			name: "invalid existing_account_id",
			req: &financekit.LinkAccountRequest{
				FinancekitAccountId: validFKID,
				Target: &financekit.LinkAccountRequest_ExistingAccountId{
					ExistingAccountId: "bad-id",
				},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.LinkAccount(ctx, tc.req)
			require.Error(t, err)
			assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		})
	}
}

func TestService_LinkAccount_SuccessAndErrorMapping(t *testing.T) {
	fkID := uuid.Must(uuid.NewV4())
	accID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())
	ctx := authContext(keyID, "Test iPhone")

	mockOp := &operator.MockIProcessor{}
	mockOp.On("Process", mock.Anything, mock.AnythingOfType("*actions.FinanceKitLinkAccount")).
		Run(func(args mock.Arguments) {
			a := args.Get(1).(*actions.FinanceKitLinkAccount)
			a.AccountID = accID
		}).Return(nil).Once()

	svc := &Service{Deps: connecthandlers.Deps{Operator: mockOp}}
	res, err := svc.LinkAccount(ctx, &financekit.LinkAccountRequest{
		FinancekitAccountId: fkID.String(),
		Target: &financekit.LinkAccountRequest_NewAccount{
			NewAccount: &financekit.NewAccount{
				Name:            "Apple Card",
				Type:            account.AccountType_ACCOUNT_TYPE_CREDIT_CARDS,
				SubType:         "apple_card",
				CurrencyCode:    "USD",
				InstitutionName: "Apple",
			},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, accID.String(), res.GetAccountId())
	mockOp.AssertExpectations(t)
}

func TestService_LinkAccount_OwnedByAnotherKeyIncludesOwnerName(t *testing.T) {
	fkID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())
	ctx := authContext(keyID, "Phone B")

	mockOp := &operator.MockIProcessor{}
	mockOp.On("Process", mock.Anything, mock.AnythingOfType("*actions.FinanceKitLinkAccount")).
		Return(&actions.AccountOwnedByAnotherKeyError{OwnerKeyName: "Phone A"}).Once()

	svc := &Service{Deps: connecthandlers.Deps{Operator: mockOp}}
	_, err := svc.LinkAccount(ctx, &financekit.LinkAccountRequest{
		FinancekitAccountId: fkID.String(),
		Target: &financekit.LinkAccountRequest_NewAccount{
			NewAccount: &financekit.NewAccount{
				Name:         "Apple Card",
				Type:         account.AccountType_ACCOUNT_TYPE_CREDIT_CARDS,
				CurrencyCode: "USD",
			},
		},
	})
	require.Error(t, err)
	assert.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	assert.Contains(t, err.Error(), "Phone A")
}

func TestService_UnlinkAccount_SuccessAndErrors(t *testing.T) {
	fkID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())
	ctx := authContext(keyID, "Test iPhone")

	mockOp := &operator.MockIProcessor{}
	mockOp.On("Process", mock.Anything, mock.AnythingOfType("*actions.FinanceKitUnlinkAccount")).Return(nil).Once()
	svc := &Service{Deps: connecthandlers.Deps{Operator: mockOp}}

	_, err := svc.UnlinkAccount(ctx, &financekit.UnlinkAccountRequest{FinancekitAccountId: fkID.String()})
	require.NoError(t, err)

	mockOp.On("Process", mock.Anything, mock.AnythingOfType("*actions.FinanceKitUnlinkAccount")).
		Return(actions.ErrFinanceKitLinkNotFound).Once()
	_, err = svc.UnlinkAccount(ctx, &financekit.UnlinkAccountRequest{FinancekitAccountId: fkID.String()})
	require.Error(t, err)
	assert.Equal(t, connect.CodeNotFound, connect.CodeOf(err))

	_, err = svc.UnlinkAccount(ctx, &financekit.UnlinkAccountRequest{FinancekitAccountId: "bad-uuid"})
	require.Error(t, err)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}

func TestService_ResetAccountSync_Unauthenticated(t *testing.T) {
	svc := &Service{}
	_, err := svc.ResetAccountSync(context.Background(), &financekit.ResetAccountSyncRequest{
		FinancekitAccountId: uuid.Must(uuid.NewV4()).String(),
	})
	require.Error(t, err)
	assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
}

func TestService_ResetAccountSync_SuccessAndErrors(t *testing.T) {
	fkID := uuid.Must(uuid.NewV4())
	keyID := uuid.Must(uuid.NewV4())
	ctx := authContext(keyID, "Test iPhone")

	mockOp := &operator.MockIProcessor{}
	mockOp.On("Process", mock.Anything, mock.AnythingOfType("*actions.FinanceKitResetAccountSync")).
		Run(func(args mock.Arguments) {
			a := args.Get(1).(*actions.FinanceKitResetAccountSync)
			a.SyncVersion = 5
		}).Return(nil).Once()
	svc := &Service{Deps: connecthandlers.Deps{Operator: mockOp}}

	res, err := svc.ResetAccountSync(ctx, &financekit.ResetAccountSyncRequest{FinancekitAccountId: fkID.String()})
	require.NoError(t, err)
	assert.Equal(t, int64(5), res.GetSyncVersion())

	mockOp.On("Process", mock.Anything, mock.AnythingOfType("*actions.FinanceKitResetAccountSync")).
		Return(actions.ErrFinanceKitLinkNotFound).Once()
	_, err = svc.ResetAccountSync(ctx, &financekit.ResetAccountSyncRequest{FinancekitAccountId: fkID.String()})
	require.Error(t, err)
	assert.Equal(t, connect.CodeNotFound, connect.CodeOf(err))

	mockOp.On("Process", mock.Anything, mock.AnythingOfType("*actions.FinanceKitResetAccountSync")).
		Return(&actions.AccountOwnedByAnotherKeyError{OwnerKeyName: "Phone A"}).Once()
	_, err = svc.ResetAccountSync(ctx, &financekit.ResetAccountSyncRequest{FinancekitAccountId: fkID.String()})
	require.Error(t, err)
	assert.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))
	assert.Contains(t, err.Error(), "Phone A")

	_, err = svc.ResetAccountSync(ctx, &financekit.ResetAccountSyncRequest{FinancekitAccountId: "bad-uuid"})
	require.Error(t, err)
	assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
}
