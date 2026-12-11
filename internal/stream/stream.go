// Package stream fans periodic data, such as metrics and the process list,
// out to the browsers subscribed to it.
package stream

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"
)

// ErrUnknownTopic means no topic of that name is registered.
var ErrUnknownTopic = errors.New("unknown topic")

// Producer returns the data for one update of a topic.
type Producer func(ctx context.Context) (any, error)

// Hub runs one producer per topic, only while the topic has subscribers.
type Hub struct {
	log *slog.Logger

	mu     sync.Mutex
	topics map[string]*topic
}

type topic struct {
	name        string
	interval    time.Duration
	newProducer func() Producer
	subscribers map[chan<- []byte]struct{}
	stop        context.CancelFunc
}

// NewHub returns an empty Hub.
func NewHub(log *slog.Logger) *Hub {
	return &Hub{log: log, topics: map[string]*topic{}}
}

// Register adds a topic updated every interval. newProducer is called each
// time the topic gets its first subscriber, so producers that compare
// samples start afresh.
func (h *Hub) Register(name string, interval time.Duration, newProducer func() Producer) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.topics[name] = &topic{name: name, interval: interval, newProducer: newProducer, subscribers: map[chan<- []byte]struct{}{}}
}

// Subscribe sends updates of the topic to out, as JSON messages of the form
// {"topic": ..., "data": ...}. Updates are dropped for a subscriber whose
// channel is full: each one replaces the last, so the next will do.
func (h *Hub) Subscribe(name string, out chan<- []byte) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	t, ok := h.topics[name]
	if !ok {
		return ErrUnknownTopic
	}
	t.subscribers[out] = struct{}{}
	if t.stop == nil {
		ctx, cancel := context.WithCancel(context.Background())
		t.stop = cancel
		go h.run(ctx, t, t.newProducer())
	}
	return nil
}

// Unsubscribe stops sending the topic to out. Nothing is sent to out for
// the topic after it returns.
func (h *Hub) Unsubscribe(name string, out chan<- []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t, ok := h.topics[name]
	if !ok {
		return
	}
	delete(t.subscribers, out)
	if len(t.subscribers) == 0 && t.stop != nil {
		t.stop()
		t.stop = nil
	}
}

func (h *Hub) run(ctx context.Context, t *topic, produce Producer) {
	ticker := time.NewTicker(t.interval)
	defer ticker.Stop()
	for {
		h.publish(ctx, t, produce)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (h *Hub) publish(ctx context.Context, t *topic, produce Producer) {
	data, err := produce(ctx)
	if err != nil {
		if ctx.Err() == nil {
			h.log.Error("stream update failed", "topic", t.name, "err", err)
		}
		return
	}
	msg, err := json.Marshal(struct {
		Topic string `json:"topic"`
		Data  any    `json:"data"`
	}{t.name, data})
	if err != nil {
		h.log.Error("stream update failed", "topic", t.name, "err", err)
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	// A cancelled producer may finish one last update after Unsubscribe;
	// the context check keeps it from being sent.
	if ctx.Err() != nil {
		return
	}
	for out := range t.subscribers {
		select {
		case out <- msg:
		default:
		}
	}
}
