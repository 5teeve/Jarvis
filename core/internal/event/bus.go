// Package event is the in-process bus for live status and logs.
package event

import (
	"sync"
	"time"
)

// Event is one live fact pushed to API subscribers.
type Event struct {
	Seq       int64     `json:"seq"`
	Type      string    `json:"type"`
	ProjectID string    `json:"projectId,omitempty"`
	Time      time.Time `json:"time"`
	Status    string    `json:"status,omitempty"`
	PID       int       `json:"pid,omitempty"`
	Stream    string    `json:"stream,omitempty"`
	Line      string    `json:"line,omitempty"`
	ExitCode  *int      `json:"exitCode,omitempty"`
	Message   string    `json:"message,omitempty"`
}

// LogLine is a stored journal line. Seq 0 means it was read from the file
// (history) and was not published live.
type LogLine struct {
	Seq    int64     `json:"seq"`
	Time   time.Time `json:"time,omitempty"`
	Stream string    `json:"stream"`
	Text   string    `json:"text"`
}

// Bus fans events out to subscribers. A slow subscriber misses events rather
// than stalling project supervision.
type Bus struct {
	mu   sync.Mutex
	seq  int64
	next int
	subs map[int]chan Event
}

// NewBus returns an empty bus.
func NewBus() *Bus {
	return &Bus{subs: map[int]chan Event{}}
}

// Publish assigns a sequence number and delivers a copy to every subscriber.
func (b *Bus) Publish(e Event) Event {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	e.Seq = b.seq
	if e.Time.IsZero() {
		e.Time = time.Now().UTC()
	}
	for _, ch := range b.subs {
		select {
		case ch <- e:
		default:
		}
	}
	return e
}

// Subscribe returns a buffered channel and a cancel function.
// The cancel function closes the channel.
func (b *Bus) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 256)
	b.mu.Lock()
	id := b.next
	b.next++
	b.subs[id] = ch
	b.mu.Unlock()
	var once sync.Once
	return ch, func() {
		once.Do(func() {
			b.mu.Lock()
			if cur, ok := b.subs[id]; ok && cur == ch {
				delete(b.subs, id)
				close(ch)
			}
			b.mu.Unlock()
		})
	}
}
