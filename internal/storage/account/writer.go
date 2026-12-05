package account

import (
	"context"
	"database/sql"

	"github.com/aarondl/opt/omit"
	"github.com/aarondl/opt/omitnull"
	"github.com/carson-networks/budget-server/internal/storage/sqlconfig/bobgen"
	"github.com/gofrs/uuid/v5"
	"github.com/shopspring/decimal"
	"github.com/stephenafamo/bob"
	"github.com/stephenafamo/bob/dialect/psql"
	"github.com/stephenafamo/bob/dialect/psql/dialect"
	"github.com/stephenafamo/bob/dialect/psql/sm"
	"github.com/stephenafamo/bob/dialect/psql/um"
)

type Writer struct {
	tx bob.Tx
	Reader
}

func (w *Writer) AdjustBalance(ctx context.Context, id uuid.UUID, delta decimal.Decimal) error {
	result, err := bobgen.Accounts.Update(
		um.Set(psql.Raw("balance = balance + ?", psql.Arg(delta))),
		um.Where(bobgen.Accounts.Columns.ID.EQ(psql.Arg(id))),
	).Exec(ctx, w.tx)
	if err != nil {
		return err
	}
	if result == 0 {
		return sql.ErrNoRows
	}
	return nil
}

func NewWriter(tx bob.Tx) *Writer {
	return &Writer{
		tx: tx,
		Reader: Reader{
			exec: tx,
		},
	}
}

func (w *Writer) FindByIDForUpdate(ctx context.Context, id uuid.UUID) (*Account, error) {
	var queryMods []bob.Mod[*dialect.SelectQuery]
	queryMods = append(queryMods,
		bobgen.SelectWhere.Accounts.ID.EQ(id),
		sm.ForUpdate(),
	)
	bobgen.Accounts.Query()

	row, err := bobgen.FindAccount(ctx, w.tx, id)
	if err != nil {
		return nil, err
	}
	return bobAccountToAccount(row), nil
}

func (w *Writer) Create(ctx context.Context, name string, accountType AccountType, accountSubType string, startingBalance decimal.Decimal) (uuid.UUID, error) {
	setter := &bobgen.AccountSetter{
		Name:            omit.From(name),
		Type:            omit.From(int16(accountType)),
		SubType:         omit.From(accountSubType),
		Balance:         omit.From(startingBalance),
		StartingBalance: omit.From(startingBalance),
	}
	row, err := bobgen.Accounts.Insert(setter).One(ctx, w.tx)
	if err != nil {
		return uuid.Nil, err
	}
	return row.ID, nil
}

func (w *Writer) UpdateBalance(ctx context.Context, id uuid.UUID, balance decimal.Decimal) error {
	setter := bobgen.AccountSetter{
		Balance: omit.From(balance),
	}
	_, err := bobgen.Accounts.Update(setter.UpdateMod(), um.Where(bobgen.Accounts.Columns.ID.EQ(psql.Arg(id)))).Exec(ctx, w.tx)
	return err
}

func (w *Writer) Update(ctx context.Context, id uuid.UUID, update *AccountUpdate) error {
	setter := bobgen.AccountSetter{}
	if update.Name != nil {
		setter.Name = omit.From(*update.Name)
	}
	if update.SubType != nil {
		setter.SubType = omit.From(*update.SubType)
	}
	if update.StartingBalance != nil {
		setter.StartingBalance = omit.From(*update.StartingBalance)
	}
	if update.Balance != nil {
		setter.Balance = omit.From(*update.Balance)
	}
	if update.CreditLimit != nil {
		setter.CreditLimit = omitnull.From(*update.CreditLimit)
	}
	if update.BalanceAsOf != nil {
		setter.BalanceAsOf = omitnull.From(*update.BalanceAsOf)
	}
	if len(setter.SetColumns()) == 0 {
		return nil
	}
	_, err := bobgen.Accounts.Update(
		setter.UpdateMod(),
		um.Where(bobgen.Accounts.Columns.ID.EQ(psql.Arg(id))),
	).Exec(ctx, w.tx)
	return err
}

func (w *Writer) Delete(ctx context.Context, id uuid.UUID) error {
	_, err := bobgen.Accounts.Delete(
		bobgen.DeleteWhere.Accounts.ID.EQ(id),
	).Exec(ctx, w.tx)
	return err
}
