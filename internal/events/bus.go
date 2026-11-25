// Package events is a small in-process pub/sub bus used for live dashboard updates.
package events

import (
	"sync"
	"time"
)

// Event is a live update pushed to subscribers (dashboard, WebSocket clients).
type Event struct {
	Type   string         `json:"type"`
	TaskID string         `json:"task_id,omitempty"`
	Data   map[string]any `json:"data,omitempty"`
	At     time.Time      `json:"at"`
}

// Bus fans events out to subscribers. Slow subscribers drop events rather than block.
type Bus struct {
	mu   sync.RWMutex
	subs map[int]chan Event
	next int
	ring []Event
}

// New creates a bus.
func New() *Bus { return &Bus{subs: map[int]chan Event{}} }

// Publish sends ev to all subscribers without blocking.
func (b *Bus) Publish(ev Event) {
	if ev.At.IsZero() {
		ev.At = time.Now().UTC()
	}
	b.mu.Lock()
	b.ring = append(b.ring, ev)
	if len(b.ring) > 200 {
		b.ring = b.ring[len(b.ring)-200:]
	}
	b.mu.Unlock()
	// Send under the read lock: unsubscribe (which closes the channel) takes the write lock, so a send can never
	// hit a closed channel. Sends are non-blocking, so holding the lock is cheap.
	b.mu.RLock()
	defer b.mu.RUnlock()
	for _, c := range b.subs {
		select {
		case c <- ev:
		default:
		}
	}
}

// Subscribe returns a channel of events and a cancel func.
func (b *Bus) Subscribe() (<-chan Event, func()) {
	c := make(chan Event, 256)
	b.mu.Lock()
	id := b.next
	b.next++
	b.subs[id] = c
	b.mu.Unlock()
	return c, func() {
		b.mu.Lock()
		if _, ok := b.subs[id]; ok {
			delete(b.subs, id)
			close(c)
		}
		b.mu.Unlock()
	}
}

// Recent returns the last events (for clients that just connected).
func (b *Bus) Recent() []Event {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return append([]Event(nil), b.ring...)
}
