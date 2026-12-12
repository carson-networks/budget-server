package financekit

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"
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
		Inactive:            !row.IsOwner,
		PendingInitialSync:  row.PendingInitialSync,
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
	var walletAmount *decimal.Decimal
	if v, ok := row.WalletAmount.Get(); ok {
		walletAmount = &v
	}
	var walletName *string
	if v, ok := row.WalletTransactionName.Get(); ok {
		walletName = &v
	}
	var walletDesc *string
	if v, ok := row.WalletDescription.Get(); ok {
		walletDesc = &v
	}
	var walletDate *time.Time
	if v, ok := row.WalletTransactionDate.Get(); ok {
		walletDate = &v
	}
	return &TransactionLink{
		FinanceKitTransactionID: row.FinancekitTransactionID,
		TransactionID:           row.TransactionID,
		AccountID:               row.AccountID,
		FinanceKitAccountID:     fkAccountID,
		MerchantCategoryCode:    mcc,
		WalletAmount:            walletAmount,
		WalletTransactionName:   walletName,
		WalletDescription:       walletDesc,
		WalletTransactionDate:   walletDate,
		CreatedAt:               row.CreatedAt,
		UpdatedAt:               row.UpdatedAt,
	}
}

// FindUnclaimedTransactionLink returns the closest-timestamp transaction link on accountID not yet claimed by claimingFKAccountID
// whose raw Wallet facts (falling back to transactions columns) match amount, UTC transaction date, and transaction_name.
func (r *Reader) FindUnclaimedTransactionLink(
	ctx context.Context,
	accountID uuid.UUID,
	claimingFKAccountID uuid.UUID,
	amount decimal.Decimal,
	txDate time.Time,
	txName string,
) (*TransactionLink, error) {
	row, err := unclaimedTransactionLinkQuery(accountID, claimingFKAccountID, amount, txDate, txName).One(ctx, r.exec)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return bobTransactionLinkToModel(row), nil
}

func unclaimedTransactionLinkQuery(
	accountID uuid.UUID,
	claimingFKAccountID uuid.UUID,
	amount decimal.Decimal,
	txDate time.Time,
	txName string,
) bobgen.FinancekitTransactionLinksQuery {
	utcDate := txDate.UTC()
	utcDayStart := time.Date(utcDate.Year(), utcDate.Month(), utcDate.Day(), 0, 0, 0, 0, time.UTC)
	utcDayEnd := utcDayStart.Add(24 * time.Hour)

	effectiveAmount := psql.Raw("COALESCE(?, ?)", bobgen.FinancekitTransactionLinks.Columns.WalletAmount, bobgen.Transactions.Columns.Amount)
	effectiveDate := psql.Raw("COALESCE(?, ?)", bobgen.FinancekitTransactionLinks.Columns.WalletTransactionDate, bobgen.Transactions.Columns.TransactionDate)
	effectiveName := psql.Raw("COALESCE(?, ?)", bobgen.FinancekitTransactionLinks.Columns.WalletTransactionName, bobgen.Transactions.Columns.TransactionName)
	distanceSeconds := psql.Raw("ABS(EXTRACT(EPOCH FROM (? - ?::timestamptz)))", effectiveDate, utcDate)

	return bobgen.FinancekitTransactionLinks.Query(
		bobgen.SelectJoins.FinancekitTransactionLinks.InnerJoin.Transaction,
		bobgen.SelectWhere.FinancekitTransactionLinks.AccountID.EQ(accountID),
		sm.Where(psql.Or(
			bobgen.FinancekitTransactionLinks.Columns.FinancekitAccountID.IsNull(),
			bobgen.FinancekitTransactionLinks.Columns.FinancekitAccountID.NE(psql.Arg(claimingFKAccountID)),
		)),
		sm.Where(effectiveAmount.EQ(psql.Arg(amount))),
		sm.Where(effectiveDate.GTE(psql.Arg(utcDayStart))),
		sm.Where(effectiveDate.LT(psql.Arg(utcDayEnd))),
		sm.Where(effectiveName.EQ(psql.Arg(txName))),
		sm.OrderBy(distanceSeconds).Asc(),
		sm.OrderBy(bobgen.FinancekitTransactionLinks.Columns.CreatedAt).Asc(),
		sm.OrderBy(bobgen.FinancekitTransactionLinks.Columns.FinancekitTransactionID).Asc(),
		sm.Limit(1),
	)
}

// ListUnclaimedPendingTransactionLinks returns all pending transaction links on accountID not yet claimed by claimingFKAccountID.
func (r *Reader) ListUnclaimedPendingTransactionLinks(
	ctx context.Context,
	accountID uuid.UUID,
	claimingFKAccountID uuid.UUID,
) ([]*UnclaimedPendingLink, error) {
	rows, err := bobgen.FinancekitTransactionLinks.Query(
		bobgen.SelectJoins.FinancekitTransactionLinks.InnerJoin.Transaction,
		bobgen.SelectWhere.FinancekitTransactionLinks.AccountID.EQ(accountID),
		sm.Where(psql.Or(
			bobgen.FinancekitTransactionLinks.Columns.FinancekitAccountID.IsNull(),
			bobgen.FinancekitTransactionLinks.Columns.FinancekitAccountID.NE(psql.Arg(claimingFKAccountID)),
		)),
		bobgen.SelectWhere.Transactions.Pending.EQ(true),
		bobgen.SelectThenLoad.FinancekitTransactionLink.Transaction(),
		sm.OrderBy(bobgen.FinancekitTransactionLinks.Columns.CreatedAt).Asc(),
		sm.OrderBy(bobgen.FinancekitTransactionLinks.Columns.FinancekitTransactionID).Asc(),
	).All(ctx, r.exec)
	if err != nil {
		return nil, err
	}

	out := make([]*UnclaimedPendingLink, 0, len(rows))
	for _, row := range rows {
		if row.R.Transaction == nil {
			continue
		}
		link := bobTransactionLinkToModel(row)
		amount := row.R.Transaction.Amount
		if link.WalletAmount != nil {
			amount = *link.WalletAmount
		}
		txName := row.R.Transaction.TransactionName
		if link.WalletTransactionName != nil {
			txName = *link.WalletTransactionName
		}
		txDate := row.R.Transaction.TransactionDate
		if link.WalletTransactionDate != nil {
			txDate = *link.WalletTransactionDate
		}
		out = append(out, &UnclaimedPendingLink{
			TransactionLink: *link,
			Amount:          amount,
			TransactionName: txName,
			TransactionDate: txDate,
		})
	}
	return out, nil
}

// ListTransactionLinksWithDatesByAccountID returns all transaction links on accountID joined with their effective date and pending flag.
func (r *Reader) ListTransactionLinksWithDatesByAccountID(ctx context.Context, accountID uuid.UUID) ([]*TransactionLinkWithDate, error) {
	rows, err := bobgen.FinancekitTransactionLinks.Query(
		bobgen.SelectWhere.FinancekitTransactionLinks.AccountID.EQ(accountID),
		bobgen.SelectThenLoad.FinancekitTransactionLink.Transaction(),
	).All(ctx, r.exec)
	if err != nil {
		return nil, err
	}

	out := make([]*TransactionLinkWithDate, 0, len(rows))
	for _, row := range rows {
		if row.R.Transaction == nil {
			continue
		}
		txDate := row.R.Transaction.TransactionDate
		if v, ok := row.WalletTransactionDate.Get(); ok {
			txDate = v
		}
		out = append(out, &TransactionLinkWithDate{
			FinanceKitTransactionID: row.FinancekitTransactionID,
			TransactionID:           row.TransactionID,
			TransactionDate:         txDate,
			Pending:                 row.R.Transaction.Pending,
		})
	}
	return out, nil
}
