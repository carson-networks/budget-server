package v1FinanceKit

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/gofrs/uuid/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/auth"
	financekit "github.com/carson-networks/budget-server/internal/connecthandlers/gen/financekit/v1"
	"github.com/carson-networks/budget-server/internal/version"
)

func TestService_GetStatus(t *testing.T) {
	svc := &Service{}

	t.Run("missing key info returns unauthenticated", func(t *testing.T) {
		_, err := svc.GetStatus(context.Background(), &financekit.GetStatusRequest{})
		require.Error(t, err)
		assert.Equal(t, connect.CodeUnauthenticated, connect.CodeOf(err))
	})

	t.Run("authenticated context returns key name and server version", func(t *testing.T) {
		ctx := auth.WithKeyInfo(context.Background(), auth.KeyInfo{
			ID:   uuid.Must(uuid.NewV4()),
			Name: "Carson's iPhone",
		})
		res, err := svc.GetStatus(ctx, &financekit.GetStatusRequest{})
		require.NoError(t, err)
		assert.Equal(t, "Carson's iPhone", res.GetKeyName())
		assert.Equal(t, version.Version, res.GetServerVersion())
	})
}

func TestService_RemainingRPCsAreUnimplemented(t *testing.T) {
	connectServer := connect.NewServer()
	financekit.RegisterFinanceKitServiceHandler(connectServer, &Service{})
	mux := http.NewServeMux()
	connecthttp.Mount(mux, connectServer)
	server := httptest.NewServer(mux)
	defer server.Close()
	client := financekit.NewFinanceKitServiceClient(connect.NewClient(connecthttp.NewTransport(server.Client(), server.URL)))
	ctx := context.Background()

	for _, test := range []struct {
		name string
		call func() error
	}{
		{
			name: "ListAccounts",
			call: func() error {
				_, err := client.ListAccounts(ctx, &financekit.ListAccountsRequest{})
				return err
			},
		},
		{
			name: "LinkAccount",
			call: func() error {
				_, err := client.LinkAccount(ctx, &financekit.LinkAccountRequest{})
				return err
			},
		},
		{
			name: "UnlinkAccount",
			call: func() error {
				_, err := client.UnlinkAccount(ctx, &financekit.UnlinkAccountRequest{})
				return err
			},
		},
		{
			name: "PushChanges",
			call: func() error {
				_, err := client.PushChanges(ctx, &financekit.PushChangesRequest{})
				return err
			},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := test.call()

			require.Error(t, err)
			assert.Equal(t, connect.CodeUnimplemented, connect.CodeOf(err))
		})
	}
}
