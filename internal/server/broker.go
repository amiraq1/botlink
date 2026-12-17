package server

import "sync"

// eventBroker is a tiny in-memory pub/sub keyed by group. Subscribers get
// coalesced wake-ups (a buffered channel of size one), never payloads; the
// stream handler attaches a minimal turn-state snapshot at write time, so
// the broker itself can never carry room or member data.
type eventBroker struct {
	mu          sync.Mutex
	subs        map[int64]map[*subscription]struct{}
	total       int
	maxTotal    int
	maxPerGroup int
}

type subscription struct {
	events  chan struct{}
	closing chan struct{}
	once    sync.Once
}

func (s *subscription) Events() <-chan struct{}  { return s.events }
func (s *subscription) Closing() <-chan struct{} { return s.closing }

func (s *subscription) close() {
	s.once.Do(func() { close(s.closing) })
}

// NewInMemoryEventBroker returns the default bounded in-memory EventBroker.
func NewInMemoryEventBroker(maxTotal, maxPerGroup int) EventBroker {
	return newEventBroker(maxTotal, maxPerGroup)
}

func newEventBroker(maxTotal, maxPerGroup int) *eventBroker {
	return &eventBroker{
		subs:        map[int64]map[*subscription]struct{}{},
		maxTotal:    maxTotal,
		maxPerGroup: maxPerGroup,
	}
}

func (b *eventBroker) Subscribe(groupID int64) (EventSubscription, bool) {
	if b.maxTotal <= 0 || b.maxPerGroup <= 0 {
		return nil, false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	set := b.subs[groupID]
	if b.total >= b.maxTotal || len(set) >= b.maxPerGroup {
		return nil, false
	}
	sub := &subscription{
		events:  make(chan struct{}, 1),
		closing: make(chan struct{}),
	}
	if set == nil {
		set = make(map[*subscription]struct{}, 1)
		b.subs[groupID] = set
	}
	set[sub] = struct{}{}
	b.total++
	return sub, true
}

func (b *eventBroker) Unsubscribe(groupID int64, sub EventSubscription) {
	s, ok := sub.(*subscription)
	if !ok || s == nil {
		return
	}
	b.mu.Lock()
	if set := b.subs[groupID]; set != nil {
		if _, exists := set[s]; exists {
			delete(set, s)
			b.total--
			if len(set) == 0 {
				delete(b.subs, groupID)
			}
		}
	}
	b.mu.Unlock()
	s.close()
}

func (b *eventBroker) Publish(groupID int64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for sub := range b.subs[groupID] {
		select {
		case sub.events <- struct{}{}:
		default:
		}
	}
}

func (b *eventBroker) CloseAll() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, set := range b.subs {
		for sub := range set {
			sub.close()
		}
	}
	b.subs = map[int64]map[*subscription]struct{}{}
	b.total = 0
}

func (b *eventBroker) TotalSubscribers() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.total
}
