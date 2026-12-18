// Package settings holds typed, scoped application settings persisted as one JSON document per namespace.
package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/gofrs/uuid/v5"

	"github.com/carson-networks/budget-server/internal/operator"
	"github.com/carson-networks/budget-server/internal/operator/actions"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

// ErrInvalid is wrapped by every Validate failure so handlers can map it to an invalid-argument error.
var ErrInvalid = errors.New("invalid settings")

// InstanceNamespace is a settings namespace that applies to everyone on the server.
type InstanceNamespace interface {
	Namespace() settingsstore.InstanceNamespace
	Validate() error
	instanceScope()
}

// UserNamespace is a settings namespace that belongs to one user.
type UserNamespace interface {
	Namespace() settingsstore.UserNamespace
	Validate() error
	userScope()
}

// LoadInstance returns the stored namespace document decoded over defaults, or defaults when none is stored.
func LoadInstance[T InstanceNamespace](ctx context.Context, reader settingsstore.ISettingsReader, defaults T) (T, error) {
	row, err := reader.GetInstance(ctx, defaults.Namespace())
	if err != nil {
		return defaults, fmt.Errorf("get instance settings %q: %w", defaults.Namespace(), err)
	}
	if row == nil {
		return defaults, nil
	}
	return decodeOver(string(defaults.Namespace()), row.Value, defaults)
}

// LoadUser returns the user's stored namespace document decoded over defaults, or defaults when none is stored.
func LoadUser[T UserNamespace](ctx context.Context, reader settingsstore.ISettingsReader, userID uuid.UUID, defaults T) (T, error) {
	row, err := reader.GetUser(ctx, userID, defaults.Namespace())
	if err != nil {
		return defaults, fmt.Errorf("get user settings %q: %w", defaults.Namespace(), err)
	}
	if row == nil {
		return defaults, nil
	}
	return decodeOver(string(defaults.Namespace()), row.Value, defaults)
}

// decodeOver decodes into a copy of defaults (T is a struct value) so missing fields keep their defaults.
func decodeOver[T any](namespace string, raw []byte, defaults T) (T, error) {
	out := defaults
	if err := json.Unmarshal(raw, &out); err != nil {
		return defaults, fmt.Errorf("decode settings %q: %w", namespace, err)
	}
	return out, nil
}

// SaveInstance validates value, replaces the namespace's document through the operator, then notifies subscribers.
func SaveInstance[T InstanceNamespace](ctx context.Context, op operator.IProcessor, notifier *Notifier, value T) error {
	if err := value.Validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode settings %q: %w", value.Namespace(), err)
	}
	if err := op.Process(ctx, &actions.SetInstanceSettings{Namespace: value.Namespace(), Value: raw}); err != nil {
		return err
	}
	notifier.NotifyInstance(value.Namespace())
	return nil
}

// SaveUser validates value, replaces the user's namespace document through the operator, then notifies subscribers.
func SaveUser[T UserNamespace](ctx context.Context, op operator.IProcessor, notifier *Notifier, userID uuid.UUID, value T) error {
	if err := value.Validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("encode settings %q: %w", value.Namespace(), err)
	}
	if err := op.Process(ctx, &actions.SetUserSettings{UserID: userID, Namespace: value.Namespace(), Value: raw}); err != nil {
		return err
	}
	notifier.NotifyUser(value.Namespace())
	return nil
}
