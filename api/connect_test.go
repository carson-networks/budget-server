package api

import (
	"bytes"
	"context"
	"net/http/httptest"
	"testing"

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
				_, err := settingsClient.UpdateInstanceSettings(ctx, &settingspb.UpdateInstanceSettingsRequest{})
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
