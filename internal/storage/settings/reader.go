package settings

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/stephenafamo/bob"

	"github.com/carson-networks/budget-server/internal/storage/sqlconfig/bobgen"
)

// IInstanceSettingsReader defines the typed instance settings read operations.
type IInstanceSettingsReader interface {
	GetSync(ctx context.Context) (SyncSettings, error)
}

type InstanceReader struct {
	exec bob.Executor
}

func NewInstanceReader(exec bob.Executor) *InstanceReader {
	return &InstanceReader{exec: exec}
}

// GetSync returns the stored sync settings, or empty settings if no row exists.
func (r *InstanceReader) GetSync(ctx context.Context) (SyncSettings, error) {
	return getInstance[SyncSettings](ctx, r.exec, instanceNamespaceSync)
}

func getInstance[T any](ctx context.Context, exec bob.Executor, namespace string) (T, error) {
	var zero T
	row, err := bobgen.FindInstanceSetting(ctx, exec, namespace)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return zero, nil
		}
		return zero, err
	}
	return decode[T](namespace, row.Value.Val)
}

func decode[T any](namespace string, raw []byte) (T, error) {
	var out T
	if err := json.Unmarshal(raw, &out); err != nil {
		var zero T
		return zero, fmt.Errorf("decode instance setting %q: %w", namespace, err)
	}
	return out, nil
}
