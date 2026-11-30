package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/gofrs/uuid/v5"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/auth"
	account "github.com/carson-networks/budget-server/internal/connecthandlers/gen/account/v1"
	budget "github.com/carson-networks/budget-server/internal/connecthandlers/gen/budget/v1"
	category "github.com/carson-networks/budget-server/internal/connecthandlers/gen/category/v1"
	financekit "github.com/carson-networks/budget-server/internal/connecthandlers/gen/financekit/v1"
	plaid "github.com/carson-networks/budget-server/internal/connecthandlers/gen/plaid/v1"
	transaction "github.com/carson-networks/budget-server/internal/connecthandlers/gen/transaction/v1"
	apikeystore "github.com/carson-networks/budget-server/internal/storage/apikey"
	"github.com/carson-networks/budget-server/internal/version"
)

type memoryAuthStore struct {
	keysByHash map[string]*apikeystore.APIKey
}

func (m *memoryAuthStore) FindByHash(_ context.Context, keyHash []byte) (*apikeystore.APIKey, error) {
	return m.keysByHash[string(keyHash)], nil
}

func (m *memoryAuthStore) TouchLastUsed(_ context.Context, _ uuid.UUID, _ time.Time, _ time.Duration) error {
	return nil
}

func bearerContext(ctx context.Context, token string) context.Context {
	ctx, info := connect.NewClientContext(ctx)
	info.RequestHeader().Set("Authorization", "Bearer "+token)
	return ctx
}

func TestConnectServer_FinanceKitAuthAndLogRedaction(t *testing.T) {
	var logBuf bytes.Buffer
	logger := logrus.New()
	logger.SetOutput(&logBuf)
	logger.SetLevel(logrus.TraceLevel)

	activeToken, activeHash, err := auth.GenerateKey()
	require.NoError(t, err)
	revokedToken, revokedHash, err := auth.GenerateKey()
	require.NoError(t, err)
	unknownToken, unknownHash, err := auth.GenerateKey()
	require.NoError(t, err)

	now := time.Now().UTC()
	revokedAt := now.Add(-time.Hour)
	store := &memoryAuthStore{
		keysByHash: map[string]*apikeystore.APIKey{
			string(activeHash): {
				ID:        uuid.Must(uuid.NewV4()),
				Name:      "Carson's iPhone",
				CreatedAt: now,
			},
			string(revokedHash): {
				ID:        uuid.Must(uuid.NewV4()),
				Name:      "Revoked iPhone",
				CreatedAt: now,
				RevokedAt: &revokedAt,
			},
		},
	}

	srv := &ConnectServer{
		Logger:    logger,
		AuthStore: store,
	}
	httpSrv := httptest.NewServer(srv.Handler())
	defer httpSrv.Close()

	client := financekit.NewFinanceKitServiceClient(
		connect.NewClient(connecthttp.NewTransport(httpSrv.Client(), httpSrv.URL)),
	)
	ctx := context.Background()

	t.Run("missing header", func(t *testing.T) {
		_, err := client.GetStatus(ctx, &financekit.GetStatusRequest{})
		require.Error(t, err)
		assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
	})

	t.Run("unknown key", func(t *testing.T) {
		_, err := client.GetStatus(bearerContext(ctx, unknownToken), &financekit.GetStatusRequest{})
		require.Error(t, err)
		assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
	})

	t.Run("revoked key", func(t *testing.T) {
		_, err := client.GetStatus(bearerContext(ctx, revokedToken), &financekit.GetStatusRequest{})
		require.Error(t, err)
		assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
	})

	t.Run("valid key returns status", func(t *testing.T) {
		res, err := client.GetStatus(bearerContext(ctx, activeToken), &financekit.GetStatusRequest{})
		require.NoError(t, err)
		assert.Equal(t, "Carson's iPhone", res.GetKeyName())
		assert.Equal(t, version.Version, res.GetServerVersion())
	})

	t.Run("valid key reaches other FinanceKit RPCs", func(t *testing.T) {
		_, err := client.ListAccounts(bearerContext(ctx, activeToken), &financekit.ListAccountsRequest{})
		require.Error(t, err)
		assert.Equal(t, connect.CodeUnimplemented, connect.CodeOf(err))
	})

	// No key material or hash may appear anywhere in server logs.
	logs := logBuf.String()
	for _, secret := range []string{
		activeToken,
		revokedToken,
		unknownToken,
		hex.EncodeToString(activeHash),
		hex.EncodeToString(revokedHash),
		hex.EncodeToString(unknownHash),
		base64.StdEncoding.EncodeToString(activeHash),
		base64.RawURLEncoding.EncodeToString(activeHash),
	} {
		assert.NotContains(t, logs, secret)
	}
}

func TestConnectServer_ExistingServicesDoNotRequireAuth(t *testing.T) {
	logger := logrus.New()
	logger.SetOutput(&bytes.Buffer{})

	srv := &ConnectServer{
		Logger:    logger,
		AuthStore: &memoryAuthStore{},
	}
	httpSrv := httptest.NewServer(srv.Handler())
	defer httpSrv.Close()

	baseClient := connect.NewClient(connecthttp.NewTransport(httpSrv.Client(), httpSrv.URL))
	ctx := context.Background()

	accountClient := account.NewAccountServiceClient(baseClient)
	transactionClient := transaction.NewTransactionServiceClient(baseClient)
	categoryClient := category.NewCategoryServiceClient(baseClient)
	budgetClient := budget.NewBudgetServiceClient(baseClient)
	plaidClient := plaid.NewPlaidServiceClient(baseClient)

	for _, tc := range []struct {
		name string
		call func() error
	}{
		{
			name: "AccountService",
			call: func() error {
				_, err := accountClient.DeleteAccount(ctx, &account.DeleteAccountRequest{})
				return err
			},
		},
		{
			name: "TransactionService",
			call: func() error {
				_, err := transactionClient.UpdateTransaction(ctx, &transaction.UpdateTransactionRequest{})
				return err
			},
		},
		{
			name: "CategoryService",
			call: func() error {
				_, err := categoryClient.UpdateCategory(ctx, &category.UpdateCategoryRequest{})
				return err
			},
		},
		{
			name: "BudgetService",
			call: func() error {
				_, err := budgetClient.SetBudget(ctx, &budget.SetBudgetRequest{})
				return err
			},
		},
		{
			name: "PlaidService",
			call: func() error {
				_, err := plaidClient.ExchangeToken(ctx, &plaid.ExchangeTokenRequest{})
				return err
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.call()
			require.Error(t, err)
			assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		})
	}
}
