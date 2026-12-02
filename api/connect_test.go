package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"net/http"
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
	apikey "github.com/carson-networks/budget-server/internal/connecthandlers/gen/apikey/v1"
	budget "github.com/carson-networks/budget-server/internal/connecthandlers/gen/budget/v1"
	category "github.com/carson-networks/budget-server/internal/connecthandlers/gen/category/v1"
	financekit "github.com/carson-networks/budget-server/internal/connecthandlers/gen/financekit/v1"
	plaid "github.com/carson-networks/budget-server/internal/connecthandlers/gen/plaid/v1"
	transaction "github.com/carson-networks/budget-server/internal/connecthandlers/gen/transaction/v1"
	v1APIKey "github.com/carson-networks/budget-server/internal/connecthandlers/v1/apikey"
	v1FinanceKit "github.com/carson-networks/budget-server/internal/connecthandlers/v1/financekit"
	apikeystore "github.com/carson-networks/budget-server/internal/storage/apikey"
)

func TestConnectServer_AuthRouting(t *testing.T) {
	logger := logrus.New()
	logger.SetOutput(&bytes.Buffer{})

	srv := &ConnectServer{
		Logger:    logger,
		AuthStore: &fakeAuthStore{},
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
	apiKeyClient := apikey.NewAPIKeyServiceClient(baseClient)
	financeKitClient := financekit.NewFinanceKitServiceClient(baseClient)

	for _, tc := range []struct {
		name     string
		call     func() error
		wantCode connect.Code
	}{
		{
			name: "FinanceKitService requires auth",
			call: func() error {
				_, err := financeKitClient.GetStatus(ctx, &financekit.GetStatusRequest{})
				return err
			},
			wantCode: connect.CodeUnauthenticated,
		},
		{
			name: "AccountService does not require auth",
			call: func() error {
				_, err := accountClient.DeleteAccount(ctx, &account.DeleteAccountRequest{})
				return err
			},
			wantCode: connect.CodeInvalidArgument,
		},
		{
			name: "TransactionService does not require auth",
			call: func() error {
				_, err := transactionClient.UpdateTransaction(ctx, &transaction.UpdateTransactionRequest{})
				return err
			},
			wantCode: connect.CodeInvalidArgument,
		},
		{
			name: "CategoryService does not require auth",
			call: func() error {
				_, err := categoryClient.UpdateCategory(ctx, &category.UpdateCategoryRequest{})
				return err
			},
			wantCode: connect.CodeInvalidArgument,
		},
		{
			name: "BudgetService does not require auth",
			call: func() error {
				_, err := budgetClient.SetBudget(ctx, &budget.SetBudgetRequest{})
				return err
			},
			wantCode: connect.CodeInvalidArgument,
		},
		{
			name: "PlaidService does not require auth",
			call: func() error {
				_, err := plaidClient.ExchangeToken(ctx, &plaid.ExchangeTokenRequest{})
				return err
			},
			wantCode: connect.CodeInvalidArgument,
		},
		{
			name: "APIKeyService does not require auth",
			call: func() error {
				_, err := apiKeyClient.RevokeAPIKey(ctx, &apikey.RevokeAPIKeyRequest{})
				return err
			},
			wantCode: connect.CodeInvalidArgument,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.call()
			require.Error(t, err)
			assert.Equal(t, tc.wantCode, connect.CodeOf(err))
		})
	}
}

type inMemoryAPIKeyStore struct {
	keys       []*apikeystore.APIKey
	keysByHash map[string]*apikeystore.APIKey
	now        func() time.Time
}

func (s *inMemoryAPIKeyStore) List(_ context.Context) ([]*apikeystore.APIKey, error) {
	return s.keys, nil
}

func (s *inMemoryAPIKeyStore) Create(_ context.Context, create *apikeystore.APIKeyCreate) (*apikeystore.APIKey, error) {
	key := &apikeystore.APIKey{
		ID:        uuid.Must(uuid.NewV4()),
		Name:      create.Name,
		CreatedAt: s.now().UTC(),
	}
	s.keys = append(s.keys, key)
	s.keysByHash[string(create.KeyHash)] = key
	return key, nil
}

func (s *inMemoryAPIKeyStore) Revoke(_ context.Context, id uuid.UUID, revokedAt time.Time) error {
	for _, k := range s.keys {
		if k.ID == id {
			if k.RevokedAt != nil {
				return v1APIKey.ErrAlreadyRevoked
			}
			ts := revokedAt
			k.RevokedAt = &ts
			return nil
		}
	}
	return v1APIKey.ErrNotFound
}

func (s *inMemoryAPIKeyStore) FindByHash(_ context.Context, keyHash []byte) (*apikeystore.APIKey, error) {
	return s.keysByHash[string(keyHash)], nil
}

func (s *inMemoryAPIKeyStore) TouchLastUsed(_ context.Context, id uuid.UUID, usedAt time.Time, _ time.Duration) error {
	for _, k := range s.keys {
		if k.ID == id {
			ts := usedAt
			k.LastUsedAt = &ts
		}
	}
	return nil
}

func TestConnectServer_APIKeyLifecycleAndNoKeyMaterialInLogs(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	var logBuf bytes.Buffer
	logger := logrus.New()
	logger.SetOutput(&logBuf)

	memStore := &inMemoryAPIKeyStore{
		keysByHash: make(map[string]*apikeystore.APIKey),
		now:        func() time.Time { return now },
	}

	unwrappedServer := connect.NewServer()
	apikey.RegisterAPIKeyServiceHandler(unwrappedServer, &v1APIKey.Service{
		Store: memStore,
		Now:   func() time.Time { return now },
	})

	financeKitServer := connect.NewServer(NewAuthInterceptor(memStore, logger, func() time.Time { return now }))
	financekit.RegisterFinanceKitServiceHandler(financeKitServer, &v1FinanceKit.Service{})

	mux := http.NewServeMux()
	connecthttp.Mount(mux, unwrappedServer)
	connecthttp.Mount(mux, financeKitServer)

	httpSrv := httptest.NewServer(LoggingMiddleware(logger)(mux))
	defer httpSrv.Close()

	baseClient := connect.NewClient(connecthttp.NewTransport(httpSrv.Client(), httpSrv.URL))
	apiKeyClient := apikey.NewAPIKeyServiceClient(baseClient)

	ctx := context.Background()
	createRes, err := apiKeyClient.CreateAPIKey(ctx, &apikey.CreateAPIKeyRequest{Name: "Test iPhone"})
	require.NoError(t, err)
	token := createRes.GetToken()
	require.NotEmpty(t, token)

	authedClient := connect.NewClient(
		connecthttp.NewTransport(httpSrv.Client(), httpSrv.URL),
		func(next connect.ClientFunc) connect.ClientFunc {
			return func(ctx context.Context, spec connect.Spec) (connect.ClientStream, error) {
				if info, ok := connect.CallInfoForClientContext(ctx); ok {
					info.RequestHeader().Set("Authorization", "Bearer "+token)
				}
				return next(ctx, spec)
			}
		},
	)
	fkClient := financekit.NewFinanceKitServiceClient(authedClient)

	statusRes, err := fkClient.GetStatus(ctx, &financekit.GetStatusRequest{})
	require.NoError(t, err)
	assert.Equal(t, "Test iPhone", statusRes.GetKeyName())

	listRes, err := apiKeyClient.ListAPIKeys(ctx, &apikey.ListAPIKeysRequest{})
	require.NoError(t, err)
	require.Len(t, listRes.GetApiKeys(), 1)
	assert.Equal(t, createRes.GetApiKey().GetId(), listRes.GetApiKeys()[0].GetId())
	assert.NotNil(t, listRes.GetApiKeys()[0].GetLastUsedAt())
	assert.Nil(t, listRes.GetApiKeys()[0].GetRevokedAt())

	_, err = apiKeyClient.RevokeAPIKey(ctx, &apikey.RevokeAPIKeyRequest{Id: createRes.GetApiKey().GetId()})
	require.NoError(t, err)

	_, err = fkClient.GetStatus(ctx, &financekit.GetStatusRequest{})
	require.Error(t, err)
	assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))

	_, err = apiKeyClient.RevokeAPIKey(ctx, &apikey.RevokeAPIKeyRequest{Id: createRes.GetApiKey().GetId()})
	require.Error(t, err)
	assert.Equal(t, connect.CodeFailedPrecondition, connect.CodeOf(err))

	hash := auth.HashKey(token)
	logs := logBuf.String()
	assert.NotContains(t, logs, token)
	assert.NotContains(t, logs, hex.EncodeToString(hash))
	assert.NotContains(t, logs, base64.StdEncoding.EncodeToString(hash))
	assert.NotContains(t, logs, base64.RawURLEncoding.EncodeToString(hash))
}
