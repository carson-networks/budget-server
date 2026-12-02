package v1APIKey

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"connectrpc.com/connect/v2"
	"connectrpc.com/connect/v2/connecthttp"
	"github.com/gofrs/uuid/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	apikey "github.com/carson-networks/budget-server/internal/connecthandlers/gen/apikey/v1"
	"github.com/carson-networks/budget-server/internal/connecthandlers/v1"
	"github.com/carson-networks/budget-server/internal/operator"
	"github.com/carson-networks/budget-server/internal/operator/actions"
)

func TestRevokeAPIKey_Success(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	revokeAt := time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC)

	mockOp := operator.NewMockIProcessor(t)
	mockOp.EXPECT().Process(mock.Anything, &actions.RevokeAPIKey{
		ID:        id,
		RevokedAt: revokeAt,
	}).Return(nil).Once()

	svc := &Service{
		Deps: connecthandlers.Deps{Operator: mockOp},
		Now:  func() time.Time { return revokeAt },
	}
	_, err := svc.RevokeAPIKey(context.Background(), &apikey.RevokeAPIKeyRequest{Id: id.String()})
	require.NoError(t, err)
}

func TestRevokeAPIKey_ValidationErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		id   string
	}{
		{name: "empty id", id: ""},
		{name: "invalid uuid", id: "not-a-uuid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &Service{Deps: connecthandlers.Deps{Operator: operator.NewMockIProcessor(t)}}
			_, err := svc.RevokeAPIKey(context.Background(), &apikey.RevokeAPIKeyRequest{Id: tc.id})
			require.Error(t, err)
			assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		})
	}
}

func TestRevokeAPIKey_MapsActionErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		code connect.Code
	}{
		{name: "not found", err: actions.ErrAPIKeyNotFound, code: connect.CodeNotFound},
		{name: "already revoked", err: actions.ErrAPIKeyAlreadyRevoked, code: connect.CodeFailedPrecondition},
		{name: "internal error", err: errors.New("db down"), code: connect.CodeInternal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mockOp := operator.NewMockIProcessor(t)
			mockOp.EXPECT().Process(mock.Anything, mock.AnythingOfType("*actions.RevokeAPIKey")).
				Return(tc.err).Once()

			svc := &Service{Deps: connecthandlers.Deps{Operator: mockOp}}
			_, err := svc.RevokeAPIKey(context.Background(), &apikey.RevokeAPIKeyRequest{
				Id: uuid.Must(uuid.NewV4()).String(),
			})
			require.Error(t, err)
			assert.Equal(t, tc.code, connect.CodeOf(err))
		})
	}
}

func TestRevokeAPIKey_RPC(t *testing.T) {
	id := uuid.Must(uuid.NewV4())
	revokeAt := time.Date(2026, 12, 1, 11, 0, 0, 0, time.UTC)

	mockOp := operator.NewMockIProcessor(t)
	mockOp.EXPECT().Process(mock.Anything, &actions.RevokeAPIKey{
		ID:        id,
		RevokedAt: revokeAt,
	}).Return(nil).Once()

	svc := &Service{
		Deps: connecthandlers.Deps{Operator: mockOp},
		Now:  func() time.Time { return revokeAt },
	}
	connectServer := connect.NewServer()
	apikey.RegisterAPIKeyServiceHandler(connectServer, svc)
	mux := http.NewServeMux()
	connecthttp.Mount(mux, connectServer)
	server := httptest.NewServer(mux)
	defer server.Close()
	client := apikey.NewAPIKeyServiceClient(connect.NewClient(connecthttp.NewTransport(server.Client(), server.URL)))

	_, err := client.RevokeAPIKey(context.Background(), &apikey.RevokeAPIKeyRequest{Id: id.String()})
	require.NoError(t, err)
}
