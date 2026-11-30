package financekit

import (
	"context"

	"github.com/aarondl/opt/omit"
	"github.com/gofrs/uuid/v5"
	"github.com/stephenafamo/bob"
	"github.com/stephenafamo/bob/dialect/psql"
	"github.com/stephenafamo/bob/dialect/psql/um"

	"github.com/carson-networks/budget-server/internal/storage/sqlconfig/bobgen"
)

type Writer struct {
	tx bob.Tx
	Reader
}

func NewWriter(tx bob.Tx) *Writer {
	return &Writer{
		tx:     tx,
		Reader: Reader{exec: tx},
	}
}

func (w *Writer) CreateAccountLink(ctx context.Context, link *AccountLink) error {
	setter := &bobgen.FinancekitAccountLinkSetter{
		FinancekitAccountID: omit.From(link.FinanceKitAccountID),
		AccountID:           omit.From(link.AccountID),
		APIKeyID:            omit.From(link.APIKeyID),
		InstitutionName:     omit.From(link.InstitutionName),
	}
	_, err := bobgen.FinancekitAccountLinks.Insert(setter).One(ctx, w.tx)
	return err
}

func (w *Writer) ReassignAccountOwner(ctx context.Context, accountID uuid.UUID, newAPIKeyID uuid.UUID) error {
	setter := bobgen.FinancekitAccountLinkSetter{
		APIKeyID: omit.From(newAPIKeyID),
	}
	_, err := bobgen.FinancekitAccountLinks.Update(
		setter.UpdateMod(),
		um.Where(bobgen.FinancekitAccountLinks.Columns.AccountID.EQ(psql.Arg(accountID))),
	).Exec(ctx, w.tx)
	return err
}

func (w *Writer) DeleteAccountLink(ctx context.Context, financeKitAccountID uuid.UUID) error {
	_, err := bobgen.FinancekitAccountLinks.Delete(
		bobgen.DeleteWhere.FinancekitAccountLinks.FinancekitAccountID.EQ(financeKitAccountID),
	).Exec(ctx, w.tx)
	return err
}
