package sync

import (
	"context"
	"time"

	"github.com/aarondl/opt/omit"
	"github.com/aarondl/opt/omitnull"
	"github.com/carson-networks/budget-server/internal/storage/sqlconfig/bobgen"
	"github.com/gofrs/uuid/v5"
	"github.com/stephenafamo/bob"
	"github.com/stephenafamo/bob/dialect/psql"
	"github.com/stephenafamo/bob/dialect/psql/um"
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

func (w *Writer) Create(ctx context.Context, accountID uuid.UUID, syncType SyncType) error {
	setter := &bobgen.SyncSetter{
		AccountID: omit.From(accountID),
		SyncType:  omit.From(int16(syncType)),
	}
	_, err := bobgen.Syncs.Insert(setter).One(ctx, w.tx)
	return err
}
func (w *Writer) TouchLastSyncedAt(ctx context.Context, accountID uuid.UUID) error {
	_, err := bobgen.Syncs.Update(
		um.SetCol("last_synced_at").To(psql.Raw("NOW()")),
		um.Where(bobgen.Syncs.Columns.AccountID.EQ(psql.Arg(accountID))),
	).Exec(ctx, w.tx)
	return err
}

func (w *Writer) SetBalanceAsOf(ctx context.Context, accountID uuid.UUID, asOf time.Time) error {
	setter := bobgen.SyncSetter{
		BalanceAsOf: omitnull.From(asOf),
	}
	_, err := bobgen.Syncs.Update(
		setter.UpdateMod(),
		um.Where(bobgen.Syncs.Columns.AccountID.EQ(psql.Arg(accountID))),
	).Exec(ctx, w.tx)
	return err
}

func (w *Writer) Delete(ctx context.Context, accountID uuid.UUID) error {
	_, err := bobgen.Syncs.Delete(
		bobgen.DeleteWhere.Syncs.AccountID.EQ(accountID),
	).Exec(ctx, w.tx)
	return err
}
