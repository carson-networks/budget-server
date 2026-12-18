package settings_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/carson-networks/budget-server/internal/settings"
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
	syncCh, unsubSync := n.Subscribe("sync")
	defer unsubSync()
	otherCh, unsubOther := n.Subscribe("other")
	defer unsubOther()

	n.Notify("sync")

	assert.Equal(t, 1, pending(syncCh))
	assert.Equal(t, 0, pending(otherCh))
}

func TestNotifier_RepeatedNotifiesCollapseAndNeverBlock(t *testing.T) {
	n := settings.NewNotifier()
	ch, unsub := n.Subscribe("sync")
	defer unsub()

	n.Notify("sync")
	n.Notify("sync")
	n.Notify("sync")

	assert.Equal(t, 1, pending(ch))
}

func TestNotifier_UnsubscribeStopsSignals(t *testing.T) {
	n := settings.NewNotifier()
	ch, unsub := n.Subscribe("sync")
	unsub()

	n.Notify("sync")

	assert.Equal(t, 0, pending(ch))
}
