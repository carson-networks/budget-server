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

func TestNotifier_NotifyReachesOnlyMatchingNamespace(t *testing.T) {
	n := settings.NewNotifier()
	syncCh, unsubSync := n.Subscribe(settingsstore.Namespace_Sync)
	defer unsubSync()
	otherCh, unsubOther := n.Subscribe("other")
	defer unsubOther()

	n.Notify(settingsstore.Namespace_Sync)

	assert.Equal(t, 1, pending(syncCh))
	assert.Equal(t, 0, pending(otherCh))
}

func TestNotifier_RepeatedNotifiesCollapseAndNeverBlock(t *testing.T) {
	n := settings.NewNotifier()
	ch, unsub := n.Subscribe(settingsstore.Namespace_Sync)
	defer unsub()

	n.Notify(settingsstore.Namespace_Sync)
	n.Notify(settingsstore.Namespace_Sync)
	n.Notify(settingsstore.Namespace_Sync)

	assert.Equal(t, 1, pending(ch))
}

func TestNotifier_UnsubscribeStopsSignals(t *testing.T) {
	n := settings.NewNotifier()
	ch, unsub := n.Subscribe(settingsstore.Namespace_Sync)
	unsub()

	n.Notify(settingsstore.Namespace_Sync)

	assert.Equal(t, 0, pending(ch))
}
