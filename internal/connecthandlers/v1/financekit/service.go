package v1FinanceKit

import (
	"context"

	"connectrpc.com/connect/v2"

	"github.com/carson-networks/budget-server/internal/auth"
	financekit "github.com/carson-networks/budget-server/internal/connecthandlers/gen/financekit/v1"
	"github.com/carson-networks/budget-server/internal/connecthandlers/v1"
	"github.com/carson-networks/budget-server/internal/version"
)

// Service implements financekit.v1.FinanceKitService.
type Service struct {
	connecthandlers.Deps
	financekit.UnimplementedFinanceKitServiceHandler
}

func (s *Service) GetStatus(ctx context.Context, _ *financekit.GetStatusRequest) (*financekit.GetStatusResponse, error) {
	keyInfo, ok := auth.KeyInfoFromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "missing API key")
	}
	return &financekit.GetStatusResponse{
		KeyName:       keyInfo.Name,
		ServerVersion: version.Version,
	}, nil
}
