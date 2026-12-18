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

func TestNotifier_NotifySync(t *testing.T) {
	n := settings.NewNotifier()
	ch, unsub := n.SubscribeSync()
	defer unsub()

	n.NotifySync()

	assert.Equal(t, 1, pending(ch))
}

func TestNotifier_NotifySyncReachesMultipleSubscribers(t *testing.T) {
	n := settings.NewNotifier()
	ch1, unsub1 := n.SubscribeSync()
	defer unsub1()
	ch2, unsub2 := n.SubscribeSync()
	defer unsub2()

	n.NotifySync()

	assert.Equal(t, 1, pending(ch1))
	assert.Equal(t, 1, pending(ch2))
}

func TestNotifier_RepeatedNotifiesCollapseAndNeverBlock(t *testing.T) {
	n := settings.NewNotifier()
	ch, unsub := n.SubscribeSync()
	defer unsub()

	n.NotifySync()
	n.NotifySync()
	n.NotifySync()

	assert.Equal(t, 1, pending(ch))
}

func TestNotifier_UnsubscribeStopsSignals(t *testing.T) {
	n := settings.NewNotifier()
	ch, unsub := n.SubscribeSync()
	unsub()

	n.NotifySync()

	assert.Equal(t, 0, pending(ch))
}

func TestNotifier_NilNotifySyncDoesNotPanic(t *testing.T) {
	var n *settings.Notifier
	assert.NotPanics(t, func() {
		n.NotifySync()
	})
}
