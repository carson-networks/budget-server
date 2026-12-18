package settings

import (
	"context"
	"database/sql"
	"errors"

	"github.com/gofrs/uuid/v5"
	"github.com/stephenafamo/bob"

	"github.com/carson-networks/budget-server/internal/storage/sqlconfig/bobgen"
)

// ISettingsReader defines the settings read operations used by the settings package.
type ISettingsReader interface {
	GetInstance(ctx context.Context, namespace InstanceNamespace) (*InstanceSetting, error)
	GetUser(ctx context.Context, userID uuid.UUID, namespace UserNamespace) (*UserSetting, error)
}

type Reader struct {
	exec bob.Executor
}

func NewReader(exec bob.Executor) *Reader {
	return &Reader{exec: exec}
}

// GetInstance returns the instance setting for the namespace, or nil if none is stored.
func (r *Reader) GetInstance(ctx context.Context, namespace InstanceNamespace) (*InstanceSetting, error) {
	row, err := bobgen.FindInstanceSetting(ctx, r.exec, string(namespace))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return bobInstanceSettingToModel(row), nil
}

// GetUser returns the user's setting for the namespace, or nil if none is stored.
func (r *Reader) GetUser(ctx context.Context, userID uuid.UUID, namespace UserNamespace) (*UserSetting, error) {
	row, err := bobgen.FindUserSetting(ctx, r.exec, userID, string(namespace))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	return bobUserSettingToModel(row), nil
}
