package api

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	account "github.com/carson-networks/budget-server/internal/connecthandlers/gen/account/v1"
	apikey "github.com/carson-networks/budget-server/internal/connecthandlers/gen/apikey/v1"
	budget "github.com/carson-networks/budget-server/internal/connecthandlers/gen/budget/v1"
	category "github.com/carson-networks/budget-server/internal/connecthandlers/gen/category/v1"
	financekit "github.com/carson-networks/budget-server/internal/connecthandlers/gen/financekit/v1"
	plaid "github.com/carson-networks/budget-server/internal/connecthandlers/gen/plaid/v1"
	settingspb "github.com/carson-networks/budget-server/internal/connecthandlers/gen/settings/v1"
	transaction "github.com/carson-networks/budget-server/internal/connecthandlers/gen/transaction/v1"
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
	settingsClient := settingspb.NewSettingsServiceClient(baseClient)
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
		{
			name: "SettingsService does not require auth",
			call: func() error {
				_, err := settingsClient.UpdateInstanceSettings(ctx, &settingspb.UpdateInstanceSettingsRequest{
					Namespace: &settingspb.UpdateInstanceSettingsRequest_Sync{
						Sync: &settingspb.SyncSettings{},
					},
				})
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

func TestConnectServer_ServeStopsOnCancel(t *testing.T) {
	t.Parallel()

	logger := logrus.New()
	logger.SetOutput(io.Discard)

	srv := &ConnectServer{
		Logger:    logger,
		AuthStore: &fakeAuthStore{},
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()

	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	wg.Go(func() {
		srv.serve(ctx, ln)
	})

	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://" + addr)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	cancel()
	wg.Wait()

	conn, err := net.DialTimeout("tcp", addr, time.Second)
	if conn != nil {
		_ = conn.Close()
	}
	assert.Error(t, err)
}

func TestConnectServer_ServeWithCancelledContextReturns(t *testing.T) {
	t.Parallel()

	logger := logrus.New()
	logger.SetOutput(io.Discard)

	srv := &ConnectServer{
		Logger:    logger,
		Port:      "0",
		AuthStore: &fakeAuthStore{},
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	done := make(chan struct{})
	go func() {
		defer close(done)
		srv.Serve(ctx)
	}()

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after cancelled context")
	}
}
