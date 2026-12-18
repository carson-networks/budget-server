package settings

import (
	"time"

	"github.com/gofrs/uuid/v5"

	"github.com/carson-networks/budget-server/internal/storage/sqlconfig/bobgen"
)

// InstanceSetting is one namespace's settings document; Value is raw JSON that this package does not decode.
type InstanceSetting struct {
	Namespace string
	Value     []byte
	UpdatedAt time.Time
}

// UserSetting is one user's settings document for a namespace; Value is raw JSON that this package does not decode.
type UserSetting struct {
	UserID    uuid.UUID
	Namespace string
	Value     []byte
	UpdatedAt time.Time
}

func bobInstanceSettingToModel(row *bobgen.InstanceSetting) *InstanceSetting {
	return &InstanceSetting{
		Namespace: row.Namespace,
		Value:     row.Value.Val,
		UpdatedAt: row.UpdatedAt,
	}
}

func bobUserSettingToModel(row *bobgen.UserSetting) *UserSetting {
	return &UserSetting{
		UserID:    row.UserID,
		Namespace: row.Namespace,
		Value:     row.Value.Val,
		UpdatedAt: row.UpdatedAt,
	}
}
