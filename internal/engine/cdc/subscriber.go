package cdc

import (
	"errors"
	"sync"
	"time"
)

// DefaultBufferSize matches docs/CDC_AND_REPLICATION.md §8's default
// per-subscriber delivery buffer (1,000 events).
const DefaultBufferSize = 1000

// DefaultPauseThreshold matches docs/CDC_AND_REPLICATION.md §8's
// default: a subscriber whose buffer has been full for longer than
// this is disconnected rather than held open indefinitely.
const DefaultPauseThreshold = 30 * time.Second

// ErrSlowConsumer is the error a Subscriber closes with when its
// delivery buffer stayed full past the broadcaster's pause threshold
// (docs/CDC_AND_REPLICATION.md §8, step 2). The consumer must
// reconnect and resume from its last checkpoint via Scan — exactly
// what a fresh disconnect/reconnect already requires, so this is not
// a distinct recovery path.
var ErrSlowConsumer = errors.New("cdc: subscriber disconnected: delivery buffer stayed full past the pause threshold")

// Subscriber receives live change events matching an optional
// collection filter, via a bounded channel. It never blocks a
// publisher: when its buffer is full, new events are simply not
// delivered to it (docs/CDC_AND_REPLICATION.md §8 step 1 — "pauses
// sending", not "drops" in the sense of losing the event forever: the
// event is still durable in the change log and can be recovered by a
// fresh Scan once the subscriber resumes/reconnects). A Subscriber
// therefore gives at-most-once, best-effort live delivery by itself;
// Follow (follow.go) combines it with Scan to give the durable
// at-least-once guarantee docs/CDC_AND_REPLICATION.md §6 actually
// promises.
type Subscriber struct {
	mu         sync.Mutex
	events     chan Event
	collection string
	closed     bool
	closeErr   error
	paused     bool
	pausedAt   time.Time
}

// Events returns the channel new matching events arrive on. It is
// closed (with a final Err() explaining why) when the subscriber is
// unsubscribed or disconnected for being too slow.
func (s *Subscriber) Events() <-chan Event { return s.events }

// Err returns the reason Events() was closed, or nil if it hasn't
// been (or was closed by a plain Unsubscribe, not an error).
func (s *Subscriber) Err() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closeErr
}

func (s *Subscriber) closeLocked(err error) {
	if s.closed {
		return
	}
	s.closed = true
	s.closeErr = err
	close(s.events)
}

// deliver attempts a non-blocking send of evt to s, filtered by s's
// collection subscription. Must be called with no lock held by the
// caller — it takes s.mu itself.
func (s *Subscriber) deliver(evt Event, pauseThreshold time.Duration) {
	if s.collection != "" && evt.Collection != s.collection {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	select {
	case s.events <- evt:
		s.paused = false
	default:
		if !s.paused {
			s.paused = true
			s.pausedAt = time.Now()
			return
		}
		if time.Since(s.pausedAt) > pauseThreshold {
			s.closeLocked(ErrSlowConsumer)
		}
	}
}

// Broadcaster fans committed change events out to live Subscribers.
// engine/collection calls Publish once per committed mutation (see
// writer.go); it is the in-process analogue of
// docs/API_AND_SDK_SPEC.md §1's Watch RPC, which a future wire-level
// integration can build directly on top of this type without this
// package needing to know anything about gRPC.
type Broadcaster struct {
	mu             sync.Mutex
	subs           map[*Subscriber]struct{}
	bufferSize     int
	pauseThreshold time.Duration
}

// NewBroadcaster returns a Broadcaster using the given per-subscriber
// buffer size and pause threshold; zero values fall back to
// DefaultBufferSize/DefaultPauseThreshold.
func NewBroadcaster(bufferSize int, pauseThreshold time.Duration) *Broadcaster {
	if bufferSize <= 0 {
		bufferSize = DefaultBufferSize
	}
	if pauseThreshold <= 0 {
		pauseThreshold = DefaultPauseThreshold
	}
	return &Broadcaster{subs: make(map[*Subscriber]struct{}), bufferSize: bufferSize, pauseThreshold: pauseThreshold}
}

// Subscribe registers a new live Subscriber, optionally filtered to
// one collection ("" subscribes to every collection).
func (b *Broadcaster) Subscribe(collection string) *Subscriber {
	s := &Subscriber{events: make(chan Event, b.bufferSize), collection: collection}
	b.mu.Lock()
	b.subs[s] = struct{}{}
	b.mu.Unlock()
	return s
}

// SubscriberCount reports how many live subscribers are currently
// registered — used by Milestone 13's admin API to report change-
// stream activity.
func (b *Broadcaster) SubscriberCount() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.subs)
}

// Unsubscribe removes s and closes its Events() channel (with a nil
// Err(), distinguishing a deliberate unsubscribe from ErrSlowConsumer).
func (b *Broadcaster) Unsubscribe(s *Subscriber) {
	b.mu.Lock()
	delete(b.subs, s)
	b.mu.Unlock()
	s.mu.Lock()
	s.closeLocked(nil)
	s.mu.Unlock()
}

// Publish fans evt out to every current subscriber. Non-blocking: a
// slow subscriber can never make Publish (and therefore the mutation
// that produced evt) wait.
func (b *Broadcaster) Publish(evt Event) {
	b.mu.Lock()
	subs := make([]*Subscriber, 0, len(b.subs))
	for s := range b.subs {
		subs = append(subs, s)
	}
	threshold := b.pauseThreshold
	b.mu.Unlock()

	for _, s := range subs {
		s.deliver(evt, threshold)
		s.mu.Lock()
		disconnected := s.closed
		s.mu.Unlock()
		if disconnected {
			b.mu.Lock()
			delete(b.subs, s)
			b.mu.Unlock()
		}
	}
}
