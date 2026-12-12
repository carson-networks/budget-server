package financekit

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/stephenafamo/bob"
	"github.com/stephenafamo/bob/dialect/psql"
	"github.com/stephenafamo/bob/dialect/psql/sm"

	"github.com/carson-networks/budget-server/internal/storage/sqlconfig/bobgen"
)

type Reader struct {
	exec bob.Executor
}

func NewReader(exec bob.Executor) *Reader {
	return &Reader{exec: exec}
}

// FindAccountLink returns the AccountLink for financeKitAccountID, or nil if not found.
func (r *Reader) FindAccountLink(ctx context.Context, financeKitAccountID uuid.UUID) (*AccountLink, error) {
	row, err := bobgen.FindFinancekitAccountLink(ctx, r.exec, financeKitAccountID)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return bobAccountLinkToModel(row), nil
}

func (r *Reader) ListAccountLinksByAccountID(ctx context.Context, accountID uuid.UUID) ([]*AccountLink, error) {
	rows, err := bobgen.FinancekitAccountLinks.Query(
		bobgen.SelectWhere.FinancekitAccountLinks.AccountID.EQ(accountID),
		sm.OrderBy(bobgen.FinancekitAccountLinks.Columns.CreatedAt).Asc(),
		sm.OrderBy(bobgen.FinancekitAccountLinks.Columns.FinancekitAccountID).Asc(),
	).All(ctx, r.exec)
	if err != nil {
		return nil, err
	}
	return convertAccountLinks(rows), nil
}

func (r *Reader) ListAllAccountLinks(ctx context.Context) ([]*AccountLink, error) {
	rows, err := bobgen.FinancekitAccountLinks.Query(
		sm.OrderBy(bobgen.FinancekitAccountLinks.Columns.CreatedAt).Asc(),
		sm.OrderBy(bobgen.FinancekitAccountLinks.Columns.FinancekitAccountID).Asc(),
	).All(ctx, r.exec)
	if err != nil {
		return nil, err
	}
	return convertAccountLinks(rows), nil
}

func bobAccountLinkToModel(row *bobgen.FinancekitAccountLink) *AccountLink {
	var token []byte
	if v, ok := row.TransactionToken.Get(); ok {
		token = v
	}
	var syncCutoffDate *time.Time
	if v, ok := row.SyncCutoffDate.Get(); ok {
		syncCutoffDate = &v
	}
	return &AccountLink{
		FinanceKitAccountID: row.FinancekitAccountID,
		AccountID:           row.AccountID,
		APIKeyID:            row.APIKeyID,
		InstitutionName:     row.InstitutionName,
		TransactionToken:    token,
		SyncVersion:         row.SyncVersion,
		NeedsReconcile:      row.NeedsReconcile,
		SyncCutoffDate:      syncCutoffDate,
	}
}

func convertAccountLinks(rows bobgen.FinancekitAccountLinkSlice) []*AccountLink {
	out := make([]*AccountLink, len(rows))
	for i, r := range rows {
		out[i] = bobAccountLinkToModel(r)
	}
	return out
}

func (r *Reader) ListTransactionLinksByAccountID(ctx context.Context, accountID uuid.UUID) ([]*TransactionLink, error) {
	rows, err := bobgen.FinancekitTransactionLinks.Query(
		bobgen.SelectWhere.FinancekitTransactionLinks.AccountID.EQ(accountID),
	).All(ctx, r.exec)
	if err != nil {
		return nil, err
	}
	out := make([]*TransactionLink, len(rows))
	for i, row := range rows {
		out[i] = bobTransactionLinkToModel(row)
	}
	return out, nil
}

func (r *Reader) FindTransactionLinksByIDs(ctx context.Context, financeKitTxnIDs []uuid.UUID) (map[uuid.UUID]*TransactionLink, error) {
	if len(financeKitTxnIDs) == 0 {
		return map[uuid.UUID]*TransactionLink{}, nil
	}
	rows, err := bobgen.FinancekitTransactionLinks.Query(
		bobgen.SelectWhere.FinancekitTransactionLinks.FinancekitTransactionID.In(financeKitTxnIDs...),
	).All(ctx, r.exec)
	if err != nil {
		return nil, err
	}
	out := make(map[uuid.UUID]*TransactionLink, len(rows))
	for _, row := range rows {
		out[row.FinancekitTransactionID] = bobTransactionLinkToModel(row)
	}
	return out, nil
}

func (r *Reader) ListUnclaimedTransactionLinks(ctx context.Context, accountID, ownerFinanceKitAccountID uuid.UUID, cutoff time.Time) ([]*TransactionLink, error) {
	rows, err := bobgen.FinancekitTransactionLinks.Query(
		bobgen.SelectJoins.FinancekitTransactionLinks.InnerJoin.Transaction,
		bobgen.SelectWhere.FinancekitTransactionLinks.AccountID.EQ(accountID),
		sm.Where(psql.Or(
			bobgen.FinancekitTransactionLinks.Columns.FinancekitAccountID.IsNull(),
			bobgen.FinancekitTransactionLinks.Columns.FinancekitAccountID.NE(psql.Arg(ownerFinanceKitAccountID)),
		)),
		sm.Where(psql.Or(
			bobgen.Transactions.Columns.TransactionDate.GTE(psql.Arg(cutoff)),
			bobgen.Transactions.Columns.Pending.EQ(psql.Arg(true)),
		)),
		sm.OrderBy(bobgen.FinancekitTransactionLinks.Columns.FinancekitTransactionID).Asc(),
	).All(ctx, r.exec)
	if err != nil {
		return nil, err
	}
	out := make([]*TransactionLink, len(rows))
	for i, row := range rows {
		out[i] = bobTransactionLinkToModel(row)
	}
	return out, nil
}

func bobTransactionLinkToModel(row *bobgen.FinancekitTransactionLink) *TransactionLink {
	var fkAccountID *uuid.UUID
	if v, ok := row.FinancekitAccountID.Get(); ok {
		fkAccountID = &v
	}
	var mcc *int32
	if v, ok := row.MerchantCategoryCode.Get(); ok {
		mcc = &v
	}
	return &TransactionLink{
		FinanceKitTransactionID: row.FinancekitTransactionID,
		TransactionID:           row.TransactionID,
		AccountID:               row.AccountID,
		FinanceKitAccountID:     fkAccountID,
		MerchantCategoryCode:    mcc,
		CreatedAt:               row.CreatedAt,
		UpdatedAt:               row.UpdatedAt,
	}
}
