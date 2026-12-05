package transaction

import (
	"context"
	"database/sql"
	"errors"

	"github.com/aarondl/opt/omit"
	"github.com/aarondl/opt/omitnull"
	"github.com/carson-networks/budget-server/internal/storage/sqlconfig/bobgen"
	"github.com/gofrs/uuid/v5"
	"github.com/stephenafamo/bob"
	"github.com/stephenafamo/bob/dialect/psql"
	"github.com/stephenafamo/bob/dialect/psql/sm"
	"github.com/stephenafamo/bob/dialect/psql/um"
)

type Writer struct {
	tx bob.Tx
	Reader
}

func (w *Writer) FindByIDForUpdate(ctx context.Context, id uuid.UUID) (*Transaction, error) {
	row, err := bobgen.Transactions.Query(
		bobgen.SelectWhere.Transactions.ID.EQ(id), sm.ForUpdate(),
	).One(ctx, w.tx)
	if err != nil {
		return nil, err
	}
	return bobTransactionToTransaction(row), nil
}

func (w *Writer) Patch(ctx context.Context, id uuid.UUID, patch *TransactionPatch) error {
	setter := transactionPatchSetter(patch)
	if len(setter.SetColumns()) == 0 {
		return nil
	}
	_, err := bobgen.Transactions.Update(
		setter.UpdateMod(), um.Where(bobgen.Transactions.Columns.ID.EQ(psql.Arg(id))),
	).Exec(ctx, w.tx)
	return err
}

func transactionPatchSetter(patch *TransactionPatch) bobgen.TransactionSetter {
	setter := bobgen.TransactionSetter{}
	if patch.CategoryID != nil {
		setter.CategoryID = omitnull.From(*patch.CategoryID)
	}
	if patch.Amount != nil {
		setter.Amount = omit.From(*patch.Amount)
	}
	if patch.TransactionName != nil {
		setter.TransactionName = omit.From(*patch.TransactionName)
	}
	if patch.MerchantName != nil {
		setter.MerchantName = omitnull.From(*patch.MerchantName)
	}
	if patch.TransactionDate != nil {
		setter.TransactionDate = omit.From(*patch.TransactionDate)
	}
	if patch.NeedsReview != nil {
		setter.NeedsReview = omit.From(*patch.NeedsReview)
	}
	return setter
}

func NewWriter(tx bob.Tx) *Writer {
	return &Writer{
		tx: tx,
		Reader: Reader{
			exec: tx,
		},
	}
}

func (w *Writer) Delete(ctx context.Context, id uuid.UUID) (*Transaction, error) {
	row, err := bobgen.FindTransaction(ctx, w.tx, id)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	txn := bobTransactionToTransaction(row)
	if _, err := bobgen.Transactions.Delete(bobgen.DeleteWhere.Transactions.ID.EQ(id)).Exec(ctx, w.tx); err != nil {
		return nil, err
	}
	return txn, nil
}

// Update updates the mutable fields of an existing transaction. CategoryID and AccountID are not touched.
func (w *Writer) Update(ctx context.Context, id uuid.UUID, update *TransactionUpdate) error {
	setter := bobgen.TransactionSetter{
		Amount:          omit.From(update.Amount),
		TransactionName: omit.From(update.TransactionName),
		MerchantName:    omitnull.FromPtr(update.MerchantName),
		Pending:         omit.From(update.Pending),
	}
	if !update.TransactionDate.IsZero() {
		setter.TransactionDate = omit.From(update.TransactionDate)
	}
	_, err := bobgen.Transactions.Update(
		setter.UpdateMod(),
		um.Where(bobgen.Transactions.Columns.ID.EQ(psql.Arg(id))),
	).Exec(ctx, w.tx)
	return err
}

func (w *Writer) Insert(ctx context.Context, create *TransactionCreate) (uuid.UUID, error) {
	setter := &bobgen.TransactionSetter{
		AccountID:       omit.From(create.AccountID),
		CategoryID:      omitnull.FromPtr(create.CategoryID),
		Amount:          omit.From(create.Amount),
		TransactionName: omit.From(create.TransactionName),
		MerchantName:    omitnull.FromPtr(create.MerchantName),
		NeedsReview:     omit.From(create.NeedsReview),
		Pending:         omit.From(create.Pending),
	}
	if create.ID != nil {
		setter.ID = omit.From(*create.ID)
	}
	if !create.TransactionDate.IsZero() {
		setter.TransactionDate = omit.From(create.TransactionDate)
	}
	row, err := bobgen.Transactions.Insert(setter).One(ctx, w.tx)
	if err != nil {
		return uuid.Nil, err
	}
	return row.ID, nil
}
