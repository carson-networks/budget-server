package v1APIKey

import (
	"context"
	"encoding/base64"
	"encoding/hex"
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

	"github.com/carson-networks/budget-server/internal/auth"
	apikey "github.com/carson-networks/budget-server/internal/connecthandlers/gen/apikey/v1"
	"github.com/carson-networks/budget-server/internal/connecthandlers/v1"
	"github.com/carson-networks/budget-server/internal/operator"
	"github.com/carson-networks/budget-server/internal/operator/actions"
	apikeystore "github.com/carson-networks/budget-server/internal/storage/apikey"
)

func TestCreateAPIKey_Success(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	keyID := uuid.Must(uuid.NewV4())

	mockOp := operator.NewMockIProcessor(t)
	var capturedHash []byte
	mockOp.EXPECT().Process(mock.Anything, mock.AnythingOfType("*actions.CreateAPIKey")).
		Run(func(_ context.Context, action actions.IAction) {
			a := action.(*actions.CreateAPIKey)
			assert.Equal(t, "Test iPhone", a.Name)
			capturedHash = a.KeyHash
			a.Created = &apikeystore.APIKey{
				ID:        keyID,
				Name:      a.Name,
				CreatedAt: now,
			}
		}).Return(nil).Once()

	svc := &Service{Deps: connecthandlers.Deps{Operator: mockOp}}
	res, err := svc.CreateAPIKey(context.Background(), &apikey.CreateAPIKeyRequest{
		Name: "  Test iPhone  ",
	})
	require.NoError(t, err)
	require.NotNil(t, res.GetApiKey())
	assert.Equal(t, keyID.String(), res.GetApiKey().GetId())
	assert.Equal(t, "Test iPhone", res.GetApiKey().GetName())
	assert.Equal(t, now, res.GetApiKey().GetCreatedAt().AsTime())
	assert.Nil(t, res.GetApiKey().GetLastUsedAt())
	assert.Nil(t, res.GetApiKey().GetRevokedAt())
	assert.NotEmpty(t, res.GetToken())
	assert.Equal(t, auth.HashKey(res.GetToken()), capturedHash)
}

func TestCreateAPIKey_ValidationErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		req  *apikey.CreateAPIKeyRequest
	}{
		{name: "empty name", req: &apikey.CreateAPIKeyRequest{Name: ""}},
		{name: "whitespace name", req: &apikey.CreateAPIKeyRequest{Name: "   \t\n "}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := &Service{Deps: connecthandlers.Deps{Operator: operator.NewMockIProcessor(t)}}
			_, err := svc.CreateAPIKey(context.Background(), tc.req)
			require.Error(t, err)
			assert.Equal(t, connect.CodeInvalidArgument, connect.CodeOf(err))
		})
	}
}

func TestCreateAPIKey_GenerateKeyError(t *testing.T) {
	svc := &Service{
		Deps: connecthandlers.Deps{Operator: operator.NewMockIProcessor(t)},
		GenerateKey: func() (string, []byte, error) {
			return "", nil, errors.New("entropy failed")
		},
	}

	_, err := svc.CreateAPIKey(context.Background(), &apikey.CreateAPIKeyRequest{Name: "Test iPhone"})
	require.Error(t, err)
	assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))
}

func TestCreateAPIKey_OperatorErrorDoesNotLeakKeyMaterial(t *testing.T) {
	token, hash, err := auth.GenerateKey()
	require.NoError(t, err)

	mockOp := operator.NewMockIProcessor(t)
	mockOp.EXPECT().Process(mock.Anything, mock.AnythingOfType("*actions.CreateAPIKey")).
		Return(errors.New("db error with key " + token + " " + hex.EncodeToString(hash))).Once()

	svc := &Service{
		Deps: connecthandlers.Deps{Operator: mockOp},
		GenerateKey: func() (string, []byte, error) {
			return token, hash, nil
		},
	}

	_, err = svc.CreateAPIKey(context.Background(), &apikey.CreateAPIKeyRequest{Name: "Test iPhone"})
	require.Error(t, err)
	assert.Equal(t, connect.CodeInternal, connect.CodeOf(err))
	assert.NotContains(t, err.Error(), token)
	assert.NotContains(t, err.Error(), hex.EncodeToString(hash))
	assert.NotContains(t, err.Error(), base64.RawURLEncoding.EncodeToString(hash))
}

func TestCreateAPIKey_RPC(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	keyID := uuid.Must(uuid.NewV4())

	mockOp := operator.NewMockIProcessor(t)
	mockOp.EXPECT().Process(mock.Anything, mock.AnythingOfType("*actions.CreateAPIKey")).
		Run(func(_ context.Context, action actions.IAction) {
			a := action.(*actions.CreateAPIKey)
			a.Created = &apikeystore.APIKey{
				ID:        keyID,
				Name:      a.Name,
				CreatedAt: now,
			}
		}).Return(nil).Once()

	svc := &Service{Deps: connecthandlers.Deps{Operator: mockOp}}
	connectServer := connect.NewServer()
	apikey.RegisterAPIKeyServiceHandler(connectServer, svc)
	mux := http.NewServeMux()
	connecthttp.Mount(mux, connectServer)
	server := httptest.NewServer(mux)
	defer server.Close()
	client := apikey.NewAPIKeyServiceClient(connect.NewClient(connecthttp.NewTransport(server.Client(), server.URL)))

	res, err := client.CreateAPIKey(context.Background(), &apikey.CreateAPIKeyRequest{Name: "Test iPhone"})
	require.NoError(t, err)
	require.NotNil(t, res.GetApiKey())
	assert.Equal(t, keyID.String(), res.GetApiKey().GetId())
	assert.Equal(t, "Test iPhone", res.GetApiKey().GetName())
	assert.NotEmpty(t, res.GetToken())
}
