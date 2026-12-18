package settings

import (
	"sync"

	settingsstore "github.com/carson-networks/budget-server/internal/storage/settings"
)

const (
	scopeInstance uint8 = iota
	scopeUser
)

type subKey struct {
	scope uint8
	name  string
}

// Notifier wakes in-process subscribers after a namespace is saved.
type Notifier struct {
	mu   sync.Mutex
	next int
	subs map[subKey]map[int]chan struct{}
}

func NewNotifier() *Notifier {
	return &Notifier{subs: map[subKey]map[int]chan struct{}{}}
}

// SubscribeInstance returns a channel that receives a signal after each save of the instance namespace, and a func that unsubscribes.
// The channel holds one pending signal, so saves between reads collapse into one wake-up.
func (n *Notifier) SubscribeInstance(namespace settingsstore.InstanceNamespace) (<-chan struct{}, func()) {
	return n.subscribe(subKey{scope: scopeInstance, name: string(namespace)})
}

// NotifyInstance signals every subscriber of the instance namespace without blocking.
func (n *Notifier) NotifyInstance(namespace settingsstore.InstanceNamespace) {
	n.notify(subKey{scope: scopeInstance, name: string(namespace)})
}

// SubscribeUser returns a channel that receives a signal after each save of the user namespace, and a func that unsubscribes.
// The channel holds one pending signal, so saves between reads collapse into one wake-up.
func (n *Notifier) SubscribeUser(namespace settingsstore.UserNamespace) (<-chan struct{}, func()) {
	return n.subscribe(subKey{scope: scopeUser, name: string(namespace)})
}

// NotifyUser signals every subscriber of the user namespace without blocking.
func (n *Notifier) NotifyUser(namespace settingsstore.UserNamespace) {
	n.notify(subKey{scope: scopeUser, name: string(namespace)})
}

func (n *Notifier) subscribe(key subKey) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)

	n.mu.Lock()
	defer n.mu.Unlock()
	id := n.next
	n.next++
	if n.subs[key] == nil {
		n.subs[key] = map[int]chan struct{}{}
	}
	n.subs[key][id] = ch

	return ch, func() {
		n.mu.Lock()
		defer n.mu.Unlock()
		delete(n.subs[key], id)
	}
}

func (n *Notifier) notify(key subKey) {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, ch := range n.subs[key] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}
