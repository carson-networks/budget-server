package v1APIKey

import (
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/carson-networks/budget-server/internal/auth"
	apikey "github.com/carson-networks/budget-server/internal/connecthandlers/gen/apikey/v1"
	"github.com/carson-networks/budget-server/internal/connecthandlers/v1"
	apikeystore "github.com/carson-networks/budget-server/internal/storage/apikey"
)

// Service implements apikey.v1.APIKeyService.
type Service struct {
	connecthandlers.Deps
	GenerateKey func() (string, []byte, error)
	apikey.UnimplementedAPIKeyServiceHandler
}

func (s *Service) generateKey() (string, []byte, error) {
	if s.GenerateKey != nil {
		return s.GenerateKey()
	}
	return auth.GenerateKey()
}

func toProtoAPIKey(k *apikeystore.APIKey) *apikey.APIKey {
	out := &apikey.APIKey{
		Id:        k.ID.String(),
		Name:      k.Name,
		CreatedAt: timestamppb.New(k.CreatedAt),
	}
	if k.LastUsedAt != nil {
		out.LastUsedAt = timestamppb.New(*k.LastUsedAt)
	}
	if k.RevokedAt != nil {
		out.RevokedAt = timestamppb.New(*k.RevokedAt)
	}
	return out
}
