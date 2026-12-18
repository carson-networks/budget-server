package settings

import (
	"context"
	"testing"

	"github.com/gofrs/uuid/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/carson-networks/budget-server/internal/operator"
	"github.com/carson-networks/budget-server/internal/operator/actions"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

// Internal test package: the user-scope marker is unexported and no production user namespace exists yet.

// testUserNamespace stands in for a user namespace until a real one exists.
const testUserNamespace settingsstore.UserNamespace = "test_user"

var testUserID = uuid.FromStringOrNil("11111111-1111-1111-1111-111111111111")

type testUserSettings struct {
	Theme string `json:"theme"`
	Page  int    `json:"page"`
}

func (testUserSettings) Namespace() settingsstore.UserNamespace { return testUserNamespace }
func (testUserSettings) Validate() error                        { return nil }
func (testUserSettings) userScope()                             {}

func TestLoadUser_MissingRowReturnsDefaults(t *testing.T) {
	reader := settingsstore.NewMockISettingsReader(t)
	reader.EXPECT().GetUser(mock.Anything, testUserID, testUserNamespace).Return(nil, nil).Once()
	defaults := testUserSettings{Theme: "light", Page: 1}

	got, err := LoadUser(context.Background(), reader, testUserID, defaults)

	require.NoError(t, err)
	assert.Equal(t, defaults, got)
}

func TestLoadUser_MissingFieldKeepsDefault(t *testing.T) {
	reader := settingsstore.NewMockISettingsReader(t)
	reader.EXPECT().GetUser(mock.Anything, testUserID, testUserNamespace).Return(&settingsstore.UserSetting{
		UserID:    testUserID,
		Namespace: testUserNamespace,
		Value:     []byte(`{"theme":"dark"}`),
	}, nil).Once()

	got, err := LoadUser(context.Background(), reader, testUserID, testUserSettings{Theme: "light", Page: 1})

	require.NoError(t, err)
	assert.Equal(t, testUserSettings{Theme: "dark", Page: 1}, got)
}

func TestSaveUser_RoundTrip(t *testing.T) {
	var stored []byte
	op := operator.NewMockIProcessor(t)
	op.EXPECT().Process(mock.Anything, mock.AnythingOfType("*actions.SetUserSettings")).
		Run(func(_ context.Context, action actions.IAction) {
			a := action.(*actions.SetUserSettings)
			assert.Equal(t, testUserID, a.UserID)
			assert.Equal(t, testUserNamespace, a.Namespace)
			stored = a.Value
		}).Return(nil).Once()
	n := NewNotifier()
	ch, unsub := n.SubscribeUser(testUserNamespace)
	defer unsub()

	want := testUserSettings{Theme: "dark", Page: 3}
	require.NoError(t, SaveUser(context.Background(), op, n, testUserID, want))
	assert.Len(t, ch, 1)

	reader := settingsstore.NewMockISettingsReader(t)
	reader.EXPECT().GetUser(mock.Anything, testUserID, testUserNamespace).Return(&settingsstore.UserSetting{
		UserID: testUserID, Namespace: testUserNamespace, Value: stored,
	}, nil).Once()
	got, err := LoadUser(context.Background(), reader, testUserID, testUserSettings{Theme: "light", Page: 1})

	require.NoError(t, err)
	assert.Equal(t, want, got)
}
