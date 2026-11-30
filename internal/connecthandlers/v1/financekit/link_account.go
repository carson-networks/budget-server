package v1FinanceKit

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/gofrs/uuid/v5"

	"github.com/carson-networks/budget-server/internal/auth"
	financekit "github.com/carson-networks/budget-server/internal/connecthandlers/gen/financekit/v1"
	v1Account "github.com/carson-networks/budget-server/internal/connecthandlers/v1/account"
	"github.com/carson-networks/budget-server/internal/operator/actions"
)

func (s *Service) LinkAccount(ctx context.Context, req *financekit.LinkAccountRequest) (*financekit.LinkAccountResponse, error) {
	keyInfo, ok := auth.KeyInfoFromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "missing API key")
	}

	action, err := buildLinkAccountAction(keyInfo.ID, req)
	if err != nil {
		return nil, err
	}

	if err := s.Operator.Process(ctx, action); err != nil {
		return nil, mapLinkAccountError(err)
	}
	return &financekit.LinkAccountResponse{
		AccountId: action.AccountID.String(),
	}, nil
}

func buildLinkAccountAction(apiKeyID uuid.UUID, req *financekit.LinkAccountRequest) (*actions.FinanceKitLinkAccount, error) {
	fkAccountID, err := uuid.FromString(strings.TrimSpace(req.GetFinancekitAccountId()))
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "financekit_account_id must be a valid UUID")
	}

	action := &actions.FinanceKitLinkAccount{
		FinanceKitAccountID: fkAccountID,
		APIKeyID:            apiKeyID,
		TakeOver:            req.GetTakeOver(),
	}

	switch target := req.GetTarget().(type) {
	case *financekit.LinkAccountRequest_NewAccount:
		if target.NewAccount == nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, "new_account is required")
		}
		name := strings.TrimSpace(target.NewAccount.GetName())
		if name == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, "account name is required")
		}
		accType, err := v1Account.FromConnectAccountType(target.NewAccount.GetType())
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
		}
		currency := strings.ToUpper(strings.TrimSpace(target.NewAccount.GetCurrencyCode()))
		if currency != "USD" {
			return nil, connect.NewError(connect.CodeInvalidArgument, "only USD accounts are supported")
		}
		action.NewAccount = &actions.FinanceKitNewAccount{
			Name:            name,
			Type:            accType,
			SubType:         strings.TrimSpace(target.NewAccount.GetSubType()),
			InstitutionName: strings.TrimSpace(target.NewAccount.GetInstitutionName()),
		}
	case *financekit.LinkAccountRequest_ExistingAccountId:
		existingID, err := uuid.FromString(strings.TrimSpace(target.ExistingAccountId))
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, "existing_account_id must be a valid UUID")
		}
		action.ExistingAccountID = existingID
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, "either new_account or existing_account_id must be set")
	}

	return action, nil
}

func mapLinkAccountError(err error) error {
	if errors.Is(err, actions.ErrAccountNotFound) {
		return connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
	}
	var ownedErr *actions.AccountOwnedByAnotherKeyError
	if errors.As(err, &ownedErr) {
		return connect.NewError(connect.CodeFailedPrecondition, ownedErr.Error()).WithCause(err)
	}
	if errors.Is(err, actions.ErrNotFinanceKitAccount) || errors.Is(err, actions.ErrFinanceKitAccountAlreadyLinked) {
		return connect.NewError(connect.CodeFailedPrecondition, err.Error()).WithCause(err)
	}
	return connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
}
