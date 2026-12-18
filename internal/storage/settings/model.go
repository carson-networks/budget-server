package settings

import (
	"time"

	"github.com/gofrs/uuid/v5"

	"github.com/carson-networks/budget-server/internal/storage/sqlconfig/bobgen"
)

// InstanceNamespace identifies an instance settings document; consumers use these constants, never raw strings.
// Values are stored as-is in the namespace column, so never rename one without a migration.
type InstanceNamespace string

const (
	InstanceNamespace_Sync InstanceNamespace = "sync"
)

// UserNamespace identifies a user settings document; consumers use these constants, never raw strings.
// Constants are added here alongside the first user namespace; values are stored as-is in the namespace column.
type UserNamespace string

// InstanceSetting is one namespace's settings document; Value is raw JSON that this package does not decode.
type InstanceSetting struct {
	Namespace InstanceNamespace
	Value     []byte
	UpdatedAt time.Time
}

// UserSetting is one user's settings document for a namespace; Value is raw JSON that this package does not decode.
type UserSetting struct {
	UserID    uuid.UUID
	Namespace UserNamespace
	Value     []byte
	UpdatedAt time.Time
}

func bobInstanceSettingToModel(row *bobgen.InstanceSetting) *InstanceSetting {
	return &InstanceSetting{
		Namespace: InstanceNamespace(row.Namespace),
		Value:     row.Value.Val,
		UpdatedAt: row.UpdatedAt,
	}
}

func bobUserSettingToModel(row *bobgen.UserSetting) *UserSetting {
	return &UserSetting{
		UserID:    row.UserID,
		Namespace: UserNamespace(row.Namespace),
		Value:     row.Value.Val,
		UpdatedAt: row.UpdatedAt,
	}
}
