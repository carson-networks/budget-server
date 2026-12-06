package financekit

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"
	"github.com/stephenafamo/bob"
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

// FindUnclaimedTransactionLink returns the oldest transaction link on accountID not yet claimed by claimingFKAccountID
// whose linked transaction matches amount, UTC transaction date, and transaction_name, or nil if none matches.
func (r *Reader) FindUnclaimedTransactionLink(
	ctx context.Context,
	accountID uuid.UUID,
	claimingFKAccountID uuid.UUID,
	amount decimal.Decimal,
	txDate time.Time,
	txName string,
) (*TransactionLink, error) {
	const query = `
		SELECT l.financekit_transaction_id, l.transaction_id, l.account_id, l.financekit_account_id, l.merchant_category_code, l.created_at, l.updated_at
		FROM financekit_transaction_links l
		INNER JOIN transactions t ON t.id = l.transaction_id
		WHERE l.account_id = $1
		  AND (l.financekit_account_id IS NULL OR l.financekit_account_id != $2)
		  AND t.amount = $3
		  AND DATE(t.transaction_date AT TIME ZONE 'UTC') = $4::date
		  AND t.transaction_name = $5
		ORDER BY l.created_at ASC, l.financekit_transaction_id ASC
		LIMIT 1`

	var link TransactionLink
	var fkAccountID uuid.NullUUID
	var mcc sql.NullInt32
	rows, err := r.exec.QueryContext(
		ctx,
		query,
		accountID,
		claimingFKAccountID,
		amount,
		txDate.UTC().Format("2006-01-02"),
		txName,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, nil
	}
	if err := rows.Scan(
		&link.FinanceKitTransactionID,
		&link.TransactionID,
		&link.AccountID,
		&fkAccountID,
		&mcc,
		&link.CreatedAt,
		&link.UpdatedAt,
	); err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if fkAccountID.Valid {
		id := fkAccountID.UUID
		link.FinanceKitAccountID = &id
	}
	if mcc.Valid {
		v := mcc.Int32
		link.MerchantCategoryCode = &v
	}
	return &link, nil
}

// ListTransactionLinksWithDatesByAccountID returns all transaction links on accountID joined with their transaction_date.
func (r *Reader) ListTransactionLinksWithDatesByAccountID(ctx context.Context, accountID uuid.UUID) ([]*TransactionLinkWithDate, error) {
	const query = `
		SELECT l.financekit_transaction_id, l.transaction_id, t.transaction_date
		FROM financekit_transaction_links l
		INNER JOIN transactions t ON t.id = l.transaction_id
		WHERE l.account_id = $1`

	rows, err := r.exec.QueryContext(ctx, query, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []*TransactionLinkWithDate
	for rows.Next() {
		var item TransactionLinkWithDate
		if err := rows.Scan(&item.FinanceKitTransactionID, &item.TransactionID, &item.TransactionDate); err != nil {
			return nil, err
		}
		out = append(out, &item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
