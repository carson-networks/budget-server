package settings_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/carson-networks/budget-server/internal/settings"
	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

func pending(ch <-chan struct{}) int {
	n := 0
	for {
		select {
		case <-ch:
			n++
		default:
			return n
		}
	}
}

const testOtherInstanceNamespace settingsstore.InstanceNamespace = "other"

func TestNotifier_NotifyReachesOnlyMatchingNamespace(t *testing.T) {
	n := settings.NewNotifier()
	syncCh, unsubSync := n.SubscribeInstance(settingsstore.InstanceNamespace_Sync)
	defer unsubSync()
	otherCh, unsubOther := n.SubscribeInstance(testOtherInstanceNamespace)
	defer unsubOther()

	n.NotifyInstance(settingsstore.InstanceNamespace_Sync)

	assert.Equal(t, 1, pending(syncCh))
	assert.Equal(t, 0, pending(otherCh))
}

func TestNotifier_RepeatedNotifiesCollapseAndNeverBlock(t *testing.T) {
	n := settings.NewNotifier()
	ch, unsub := n.SubscribeInstance(settingsstore.InstanceNamespace_Sync)
	defer unsub()

	n.NotifyInstance(settingsstore.InstanceNamespace_Sync)
	n.NotifyInstance(settingsstore.InstanceNamespace_Sync)
	n.NotifyInstance(settingsstore.InstanceNamespace_Sync)

	assert.Equal(t, 1, pending(ch))
}

func TestNotifier_UnsubscribeStopsSignals(t *testing.T) {
	n := settings.NewNotifier()
	ch, unsub := n.SubscribeInstance(settingsstore.InstanceNamespace_Sync)
	unsub()

	n.NotifyInstance(settingsstore.InstanceNamespace_Sync)

	assert.Equal(t, 0, pending(ch))
}

func TestNotifier_InstanceAndUserScopesDoNotCollide(t *testing.T) {
	const sharedUserNamespace settingsstore.UserNamespace = "sync"

	n := settings.NewNotifier()
	instanceCh, unsubInstance := n.SubscribeInstance(settingsstore.InstanceNamespace_Sync)
	defer unsubInstance()
	userCh, unsubUser := n.SubscribeUser(sharedUserNamespace)
	defer unsubUser()

	n.NotifyInstance(settingsstore.InstanceNamespace_Sync)
	assert.Equal(t, 1, pending(instanceCh))
	assert.Equal(t, 0, pending(userCh))

	n.NotifyUser(sharedUserNamespace)
	assert.Equal(t, 0, pending(instanceCh))
	assert.Equal(t, 1, pending(userCh))
}
