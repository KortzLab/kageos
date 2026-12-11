package stream

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"
)

const wait = 5 * time.Second

type counter struct {
	starts atomic.Int32
}

// register adds a topic whose producer counts how often it was started and
// numbers its updates.
func (c *counter) register(h *Hub, name string) {
	h.Register(name, 10*time.Millisecond, func() Producer {
		c.starts.Add(1)
		n := 0
		return func(context.Context) (any, error) {
			n++
			return map[string]int{"n": n}, nil
		}
	})
}

func receive(t *testing.T, ch <-chan []byte) (topic string, n int) {
	t.Helper()
	select {
	case msg := <-ch:
		var m struct {
			Topic string
			Data  struct{ N int }
		}
		if err := json.Unmarshal(msg, &m); err != nil {
			t.Fatal(err)
		}
		return m.Topic, m.Data.N
	case <-time.After(wait):
		t.Fatal("no update arrived")
		return "", 0
	}
}

func TestSubscribersShareOneProducer(t *testing.T) {
	h := NewHub(slog.New(slog.DiscardHandler))
	var c counter
	c.register(h, "ticks")

	a, b := make(chan []byte, 8), make(chan []byte, 8)
	if err := h.Subscribe("ticks", a); err != nil {
		t.Fatal(err)
	}
	if err := h.Subscribe("ticks", b); err != nil {
		t.Fatal(err)
	}
	if topic, n := receive(t, a); topic != "ticks" || n < 1 {
		t.Errorf("update = %s %d", topic, n)
	}
	receive(t, b)
	if starts := c.starts.Load(); starts != 1 {
		t.Errorf("producer started %d times, want 1", starts)
	}
	h.Unsubscribe("ticks", a)
	h.Unsubscribe("ticks", b)
}

func TestProducerStopsWithoutSubscribers(t *testing.T) {
	h := NewHub(slog.New(slog.DiscardHandler))
	var c counter
	c.register(h, "ticks")
	out := make(chan []byte, 64)

	if err := h.Subscribe("ticks", out); err != nil {
		t.Fatal(err)
	}
	receive(t, out)
	h.Unsubscribe("ticks", out)
	for len(out) > 0 {
		<-out
	}
	time.Sleep(50 * time.Millisecond)
	if len(out) != 0 {
		t.Error("updates arrived after Unsubscribe")
	}

	// Subscribing again starts a fresh producer.
	if err := h.Subscribe("ticks", out); err != nil {
		t.Fatal(err)
	}
	if _, n := receive(t, out); n != 1 {
		t.Errorf("first update after restart has n = %d, want 1", n)
	}
	if starts := c.starts.Load(); starts != 2 {
		t.Errorf("producer started %d times, want 2", starts)
	}
	h.Unsubscribe("ticks", out)
}

func TestFullSubscribersDoNotBlockOthers(t *testing.T) {
	h := NewHub(slog.New(slog.DiscardHandler))
	var c counter
	c.register(h, "ticks")
	stuck, live := make(chan []byte), make(chan []byte, 8)
	if err := h.Subscribe("ticks", stuck); err != nil {
		t.Fatal(err)
	}
	if err := h.Subscribe("ticks", live); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		receive(t, live)
	}
	h.Unsubscribe("ticks", stuck)
	h.Unsubscribe("ticks", live)
}

func TestUnknownTopic(t *testing.T) {
	h := NewHub(slog.New(slog.DiscardHandler))
	if err := h.Subscribe("nope", make(chan []byte)); !errors.Is(err, ErrUnknownTopic) {
		t.Errorf("Subscribe() error = %v, want ErrUnknownTopic", err)
	}
	h.Unsubscribe("nope", make(chan []byte))
}

func TestProducerErrorsSkipAnUpdate(t *testing.T) {
	h := NewHub(slog.New(slog.DiscardHandler))
	calls := 0
	h.Register("flaky", 10*time.Millisecond, func() Producer {
		return func(context.Context) (any, error) {
			calls++
			if calls == 1 {
				return nil, errors.New("sensor unavailable")
			}
			return map[string]int{"n": calls}, nil
		}
	})
	out := make(chan []byte, 8)
	if err := h.Subscribe("flaky", out); err != nil {
		t.Fatal(err)
	}
	if _, n := receive(t, out); n != 2 {
		t.Errorf("first delivered update n = %d, want 2", n)
	}
	h.Unsubscribe("flaky", out)
}
