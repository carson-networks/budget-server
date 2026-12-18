package settings

import (
	"sync"

	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

// Notifier wakes in-process subscribers after a namespace is saved.
type Notifier struct {
	mu   sync.Mutex
	next int
	subs map[settingsstore.Namespace]map[int]chan struct{}
}

func NewNotifier() *Notifier {
	return &Notifier{subs: map[settingsstore.Namespace]map[int]chan struct{}{}}
}

// Subscribe returns a channel that receives a signal after each save of the namespace, and a func that unsubscribes.
// The channel holds one pending signal, so saves between reads collapse into one wake-up.
func (n *Notifier) Subscribe(namespace settingsstore.Namespace) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)

	n.mu.Lock()
	defer n.mu.Unlock()
	id := n.next
	n.next++
	if n.subs[namespace] == nil {
		n.subs[namespace] = map[int]chan struct{}{}
	}
	n.subs[namespace][id] = ch

	return ch, func() {
		n.mu.Lock()
		defer n.mu.Unlock()
		delete(n.subs[namespace], id)
	}
}

// Notify signals every subscriber of the namespace without blocking.
func (n *Notifier) Notify(namespace settingsstore.Namespace) {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, ch := range n.subs[namespace] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}
