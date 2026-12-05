package v1FinanceKit

import (
	"context"
	"errors"
	"strings"

	"connectrpc.com/connect/v2"
	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"

	"github.com/carson-networks/budget-server/internal/auth"
	financekit "github.com/carson-networks/budget-server/internal/connecthandlers/gen/financekit/v1"
	"github.com/carson-networks/budget-server/internal/operator/actions"
)

const maxPushChangesBatchSize = 500

func (s *Service) PushChanges(ctx context.Context, req *financekit.PushChangesRequest) (*financekit.PushChangesResponse, error) {
	keyInfo, ok := auth.KeyInfoFromContext(ctx)
	if !ok {
		return nil, connect.NewError(connect.CodeUnauthenticated, "missing API key")
	}

	fkAccountID, err := uuid.FromString(strings.TrimSpace(req.GetFinancekitAccountId()))
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, "financekit_account_id must be a valid UUID")
	}

	upserted := req.GetUpsertedTransactions()
	if len(upserted) > maxPushChangesBatchSize {
		return nil, connect.NewError(connect.CodeInvalidArgument, "upserted_transactions must not exceed 500 items")
	}

	txns := make([]actions.FinanceKitTransactionInput, 0, len(upserted))
	for _, item := range upserted {
		txnID, err := uuid.FromString(strings.TrimSpace(item.GetId()))
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, "transaction id must be a valid UUID")
		}
		amount, err := decimal.NewFromString(strings.TrimSpace(item.GetAmount()))
		if err != nil || amount.IsNegative() {
			return nil, connect.NewError(connect.CodeInvalidArgument, "transaction amount must be a non-negative decimal string")
		}
		if item.GetTransactionDate() == nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, "transaction_date is required")
		}

		var merchantName *string
		if item.MerchantName != nil {
			v := item.GetMerchantName()
			merchantName = &v
		}
		var mcc *int32
		if item.MerchantCategoryCode != nil {
			v := item.GetMerchantCategoryCode()
			mcc = &v
		}

		status := item.GetStatus()
		pending := status == financekit.TransactionStatus_TRANSACTION_STATUS_AUTHORIZED ||
			status == financekit.TransactionStatus_TRANSACTION_STATUS_PENDING

		txns = append(txns, actions.FinanceKitTransactionInput{
			FinanceKitTransactionID: txnID,
			Amount:                  amount,
			IsCredit:                item.GetIsCredit(),
			Description:             item.GetDescription(),
			MerchantName:            merchantName,
			MerchantCategoryCode:    mcc,
			TransactionDate:         item.GetTransactionDate().AsTime(),
			Pending:                 pending,
			Rejected:                status == financekit.TransactionStatus_TRANSACTION_STATUS_REJECTED,
		})
	}

	deletedIDs := make([]uuid.UUID, 0, len(req.GetDeletedTransactionIds()))
	for _, rawID := range req.GetDeletedTransactionIds() {
		delID, err := uuid.FromString(strings.TrimSpace(rawID))
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, "deleted transaction id must be a valid UUID")
		}
		deletedIDs = append(deletedIDs, delID)
	}

	var expectedSyncVersion *int64
	if req.ExpectedSyncVersion != nil {
		v := req.GetExpectedSyncVersion()
		expectedSyncVersion = &v
	}

	var nextToken []byte
	if req.NextTransactionToken != nil {
		nextToken = req.GetNextTransactionToken()
	}

	var balanceSnapshot *actions.FinanceKitBalanceSnapshot
	if req.BalanceSnapshot != nil {
		balanceSnapshot, err = parseBalanceSnapshot(req.BalanceSnapshot)
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err.Error())
		}
	}

	var creditLimit *decimal.Decimal
	if req.CreditLimit != nil {
		limit, err := decimal.NewFromString(strings.TrimSpace(req.GetCreditLimit()))
		if err != nil || limit.IsNegative() {
			return nil, connect.NewError(connect.CodeInvalidArgument, "credit_limit must be a non-negative decimal string")
		}
		creditLimit = &limit
	}

	var reconcile bool
	var presentIDs []uuid.UUID
	if req.Reconcile != nil {
		reconcile = true
		rawIDs := req.Reconcile.GetPresentTransactionIds()
		presentIDs = make([]uuid.UUID, 0, len(rawIDs))
		for _, rawID := range rawIDs {
			id, err := uuid.FromString(strings.TrimSpace(rawID))
			if err != nil {
				return nil, connect.NewError(connect.CodeInvalidArgument, "present_transaction_ids must contain valid UUIDs")
			}
			presentIDs = append(presentIDs, id)
		}
	}

	action := &actions.FinanceKitAddTransactions{
		FinanceKitAccountID:   fkAccountID,
		APIKeyID:              keyInfo.ID,
		ExpectedSyncVersion:   expectedSyncVersion,
		NextTransactionToken:  nextToken,
		Transactions:          txns,
		DeletedTransactionIDs: deletedIDs,
		BalanceSnapshot:       balanceSnapshot,
		CreditLimit:           creditLimit,
		Reconcile:             reconcile,
		PresentTransactionIDs: presentIDs,
	}
	if err := s.Operator.Process(ctx, action); err != nil {
		if errors.Is(err, actions.ErrFinanceKitLinkNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, err.Error()).WithCause(err)
		}
		var ownedErr *actions.AccountOwnedByAnotherKeyError
		if errors.As(err, &ownedErr) {
			return nil, connect.NewError(connect.CodeFailedPrecondition, ownedErr.Error()).WithCause(err)
		}
		if errors.Is(err, actions.ErrFinanceKitSyncVersionConflict) {
			return nil, connect.NewError(connect.CodeAborted, err.Error()).WithCause(err)
		}
		if errors.Is(err, actions.ErrFinanceKitCreditLimitOnCashAccount) {
			return nil, connect.NewError(connect.CodeInvalidArgument, err.Error()).WithCause(err)
		}
		return nil, connect.NewError(connect.CodeInternal, err.Error()).WithCause(err)
	}

	return &financekit.PushChangesResponse{
		Inserted:    action.Inserted,
		Updated:     action.Updated,
		Deleted:     action.Deleted,
		Unchanged:   action.Unchanged,
		SyncVersion: action.SyncVersion,
	}, nil
}

func parseBalanceSnapshot(snap *financekit.AccountBalanceSnapshot) (*actions.FinanceKitBalanceSnapshot, error) {
	out := &actions.FinanceKitBalanceSnapshot{}
	if snap.Available != nil {
		entry, err := parseBalanceEntry(snap.Available)
		if err != nil {
			return nil, err
		}
		out.Available = entry
	}
	if snap.Booked != nil {
		entry, err := parseBalanceEntry(snap.Booked)
		if err != nil {
			return nil, err
		}
		out.Booked = entry
	}
	return out, nil
}

func parseBalanceEntry(entry *financekit.BalanceEntry) (*actions.FinanceKitBalanceEntry, error) {
	amount, err := decimal.NewFromString(strings.TrimSpace(entry.GetAmount()))
	if err != nil || amount.IsNegative() {
		return nil, errors.New("balance amount must be a non-negative decimal string")
	}
	if entry.GetAsOf() == nil {
		return nil, errors.New("balance as_of is required")
	}
	return &actions.FinanceKitBalanceEntry{
		Amount:   amount,
		IsCredit: entry.GetIsCredit(),
		AsOf:     entry.GetAsOf().AsTime(),
	}, nil
}
