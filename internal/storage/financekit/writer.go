package financekit

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/aarondl/opt/null"
	"github.com/aarondl/opt/omit"
	"github.com/aarondl/opt/omitnull"
	"github.com/gofrs/uuid/v5"
	"github.com/stephenafamo/bob"
	"github.com/stephenafamo/bob/dialect/psql"
	"github.com/stephenafamo/bob/dialect/psql/sm"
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
		NeedsReconcile:      omit.From(link.NeedsReconcile),
		SyncCutoffDate:      omitnull.FromPtr(link.SyncCutoffDate),
		IsOwner:             omit.From(!link.Inactive),
		PendingInitialSync:  omit.From(link.PendingInitialSync),
	}
	_, err := bobgen.FinancekitAccountLinks.Insert(setter).One(ctx, w.tx)
	return err
}

func (w *Writer) DeactivateAccountLinks(ctx context.Context, accountID uuid.UUID) error {
	setter := bobgen.FinancekitAccountLinkSetter{
		IsOwner: omit.From(false),
	}
	_, err := bobgen.FinancekitAccountLinks.Update(
		setter.UpdateMod(),
		um.Where(bobgen.FinancekitAccountLinks.Columns.AccountID.EQ(psql.Arg(accountID))),
		um.Where(bobgen.FinancekitAccountLinks.Columns.IsOwner.EQ(psql.Arg(true))),
	).Exec(ctx, w.tx)
	return err
}

func (w *Writer) UpdateAccountLinkOwner(ctx context.Context, financeKitAccountID uuid.UUID, newAPIKeyID uuid.UUID) error {
	setter := bobgen.FinancekitAccountLinkSetter{
		APIKeyID: omit.From(newAPIKeyID),
	}
	_, err := bobgen.FinancekitAccountLinks.Update(
		setter.UpdateMod(),
		um.Where(bobgen.FinancekitAccountLinks.Columns.FinancekitAccountID.EQ(psql.Arg(financeKitAccountID))),
	).Exec(ctx, w.tx)
	return err
}

func (w *Writer) ReactivateAccountLink(
	ctx context.Context,
	financeKitAccountID uuid.UUID,
	newAPIKeyID uuid.UUID,
	syncCutoffDate *time.Time,
	needsReconcile bool,
) error {
	setter := bobgen.FinancekitAccountLinkSetter{
		APIKeyID:           omit.From(newAPIKeyID),
		IsOwner:            omit.From(true),
		TransactionToken:   omitnull.FromNull(null.Val[[]byte]{}),
		NeedsReconcile:     omit.From(needsReconcile),
		SyncCutoffDate:     omitnull.FromPtr(syncCutoffDate),
		PendingInitialSync: omit.From(syncCutoffDate == nil),
	}
	_, err := bobgen.FinancekitAccountLinks.Update(
		setter.UpdateMod(),
		um.SetCol("sync_version").To(psql.Raw("sync_version + 1")),
		um.Where(bobgen.FinancekitAccountLinks.Columns.FinancekitAccountID.EQ(psql.Arg(financeKitAccountID))),
	).Exec(ctx, w.tx)
	return err
}

func (w *Writer) FindAccountLinkForUpdate(ctx context.Context, financeKitAccountID uuid.UUID) (*AccountLink, error) {
	row, err := bobgen.FinancekitAccountLinks.Query(
		bobgen.SelectWhere.FinancekitAccountLinks.FinancekitAccountID.EQ(financeKitAccountID),
		sm.ForUpdate(),
	).One(ctx, w.tx)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return bobAccountLinkToModel(row), nil
}

func (w *Writer) ResetAccountSyncState(ctx context.Context, financeKitAccountID uuid.UUID) (int64, error) {
	setter := bobgen.FinancekitAccountLinkSetter{
		TransactionToken: omitnull.FromNull(null.Val[[]byte]{}),
		NeedsReconcile:   omit.From(true),
	}
	row, err := bobgen.FinancekitAccountLinks.Update(
		setter.UpdateMod(),
		um.SetCol("sync_version").To(psql.Raw("sync_version + 1")),
		um.Where(bobgen.FinancekitAccountLinks.Columns.FinancekitAccountID.EQ(psql.Arg(financeKitAccountID))),
	).One(ctx, w.tx)
	if err != nil {
		return 0, err
	}
	return row.SyncVersion, nil
}

func (w *Writer) AdvanceAccountSyncState(
	ctx context.Context,
	financeKitAccountID uuid.UUID,
	nextToken []byte,
	clearNeedsReconcile bool,
	clearPendingInitialSync bool,
) (int64, error) {
	setter := bobgen.FinancekitAccountLinkSetter{}
	if nextToken != nil {
		setter.TransactionToken = omitnull.From(nextToken)
	}
	if clearNeedsReconcile {
		setter.NeedsReconcile = omit.From(false)
	}
	if clearPendingInitialSync {
		setter.PendingInitialSync = omit.From(false)
	}
	row, err := bobgen.FinancekitAccountLinks.Update(
		setter.UpdateMod(),
		um.SetCol("sync_version").To(psql.Raw("sync_version + 1")),
		um.Where(bobgen.FinancekitAccountLinks.Columns.FinancekitAccountID.EQ(psql.Arg(financeKitAccountID))),
	).One(ctx, w.tx)
	if err != nil {
		return 0, err
	}
	return row.SyncVersion, nil
}

func (w *Writer) CreateTransactionLink(ctx context.Context, link *TransactionLink) error {
	setter := &bobgen.FinancekitTransactionLinkSetter{
		FinancekitTransactionID: omit.From(link.FinanceKitTransactionID),
		TransactionID:           omit.From(link.TransactionID),
		AccountID:               omit.From(link.AccountID),
		FinancekitAccountID:     omitnull.FromPtr(link.FinanceKitAccountID),
		MerchantCategoryCode:    omitnull.FromPtr(link.MerchantCategoryCode),
		WalletAmount:            omitnull.FromPtr(link.WalletAmount),
		WalletTransactionName:   omitnull.FromPtr(link.WalletTransactionName),
		WalletDescription:       omitnull.FromPtr(link.WalletDescription),
		WalletTransactionDate:   omitnull.FromPtr(link.WalletTransactionDate),
	}
	_, err := bobgen.FinancekitTransactionLinks.Insert(setter).One(ctx, w.tx)
	return err
}

func (w *Writer) RekeyTransactionLink(
	ctx context.Context,
	oldFinanceKitTxnID uuid.UUID,
	newLink *TransactionLink,
) error {
	setter := bobgen.FinancekitTransactionLinkSetter{
		FinancekitTransactionID: omit.From(newLink.FinanceKitTransactionID),
		FinancekitAccountID:     omitnull.FromPtr(newLink.FinanceKitAccountID),
		MerchantCategoryCode:    omitnull.FromPtr(newLink.MerchantCategoryCode),
		WalletAmount:            omitnull.FromPtr(newLink.WalletAmount),
		WalletTransactionName:   omitnull.FromPtr(newLink.WalletTransactionName),
		WalletDescription:       omitnull.FromPtr(newLink.WalletDescription),
		WalletTransactionDate:   omitnull.FromPtr(newLink.WalletTransactionDate),
	}
	_, err := bobgen.FinancekitTransactionLinks.Update(
		setter.UpdateMod(),
		um.SetCol("updated_at").To(psql.Raw("NOW()")),
		um.Where(bobgen.FinancekitTransactionLinks.Columns.FinancekitTransactionID.EQ(psql.Arg(oldFinanceKitTxnID))),
	).Exec(ctx, w.tx)
	return err
}

func (w *Writer) UpdateTransactionLink(ctx context.Context, link *TransactionLink) error {
	setter := bobgen.FinancekitTransactionLinkSetter{
		MerchantCategoryCode:  omitnull.FromPtr(link.MerchantCategoryCode),
		WalletAmount:          omitnull.FromPtr(link.WalletAmount),
		WalletTransactionName: omitnull.FromPtr(link.WalletTransactionName),
		WalletDescription:     omitnull.FromPtr(link.WalletDescription),
		WalletTransactionDate: omitnull.FromPtr(link.WalletTransactionDate),
	}
	_, err := bobgen.FinancekitTransactionLinks.Update(
		setter.UpdateMod(),
		um.SetCol("updated_at").To(psql.Raw("NOW()")),
		um.Where(bobgen.FinancekitTransactionLinks.Columns.FinancekitTransactionID.EQ(psql.Arg(link.FinanceKitTransactionID))),
	).Exec(ctx, w.tx)
	return err
}

func (w *Writer) DeleteTransactionLink(ctx context.Context, financeKitTxnID uuid.UUID) error {
	_, err := bobgen.FinancekitTransactionLinks.Delete(
		bobgen.DeleteWhere.FinancekitTransactionLinks.FinancekitTransactionID.EQ(financeKitTxnID),
	).Exec(ctx, w.tx)
	return err
}

func (w *Writer) DeleteAccountLink(ctx context.Context, financeKitAccountID uuid.UUID) error {
	_, err := bobgen.FinancekitAccountLinks.Delete(
		bobgen.DeleteWhere.FinancekitAccountLinks.FinancekitAccountID.EQ(financeKitAccountID),
	).Exec(ctx, w.tx)
	return err
}
