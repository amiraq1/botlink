package server

import (
	"context"
	"time"
)

// EventSubscription represents an active coalesced wake-up subscription for a group.
// Backends never carry payloads over this channel; callers re-read authoritative state
// from persistence when woken.
type EventSubscription interface {
	Events() <-chan struct{}
	Closing() <-chan struct{}
}

// EventBroker decouples room/group change notifications from the SSE HTTP handlers,
// allowing the default in-memory implementation to be swapped for an external pub/sub
// backend (such as Redis) without modifying server handlers.
type EventBroker interface {
	Subscribe(groupID int64) (EventSubscription, bool)
	Unsubscribe(groupID int64, sub EventSubscription)
	Publish(groupID int64)
	CloseAll()
	TotalSubscribers() int
}

// TurnScheduler schedules and executes due mock turns and silent-turn timeouts
// asynchronously outside HTTP request paths.
type TurnScheduler interface {
	Wake()
	Run(ctx context.Context)
}

// RateLimiter enforces windowed key rate limits across IP and token buckets.
type RateLimiter interface {
	Allow(key string, now time.Time) (allowed bool, retryAfterSec int)
	Check(key string, now time.Time) (allowed bool, retryAfterSec int)
	Hit(key string, now time.Time)
}
