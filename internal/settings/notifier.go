package settings

import "sync"

type topic uint8

const (
	topicSync topic = iota
)

// Notifier wakes in-process subscribers after a setting is committed.
type Notifier struct {
	mu   sync.Mutex
	next int
	subs map[topic]map[int]chan struct{}
}

func NewNotifier() *Notifier {
	return &Notifier{subs: map[topic]map[int]chan struct{}{}}
}

// SubscribeSync returns a channel that receives a signal after each committed sync settings update,
// and a func that unsubscribes. The channel holds one pending signal, so updates between reads collapse into one wake-up.
func (n *Notifier) SubscribeSync() (<-chan struct{}, func()) {
	return n.subscribe(topicSync)
}

// NotifySync signals every subscriber of sync settings without blocking. Safe to call on a nil Notifier.
func (n *Notifier) NotifySync() {
	n.notify(topicSync)
}

func (n *Notifier) subscribe(t topic) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)

	n.mu.Lock()
	defer n.mu.Unlock()
	id := n.next
	n.next++
	if n.subs[t] == nil {
		n.subs[t] = map[int]chan struct{}{}
	}
	n.subs[t][id] = ch

	return ch, func() {
		n.mu.Lock()
		defer n.mu.Unlock()
		delete(n.subs[t], id)
	}
}

func (n *Notifier) notify(t topic) {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, ch := range n.subs[t] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}
