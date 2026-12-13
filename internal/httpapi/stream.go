package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/coder/websocket"

	"github.com/KortzLab/kageos/internal/auth"
	"github.com/KortzLab/kageos/internal/stream"
)

// streamQueue is how many updates may wait for one browser; see
// stream.Hub.Subscribe for what happens beyond it.
const streamQueue = 16

// streamControl is a message from the browser.
type streamControl struct {
	Type  string `json:"type"`
	Topic string `json:"topic"`
}

// streamUpdates serves the one WebSocket each browser tab opens for live
// data. The browser sends {"type":"subscribe","topic":...} and
// {"type":"unsubscribe","topic":...}; the server sends
// {"topic":...,"data":...} for each update.
func (a *api) streamUpdates(w http.ResponseWriter, r *http.Request, sess auth.Session) {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		a.writeServiceError(w, r, auth.ErrNoSession)
		return
	}
	// As for terminals, Accept refuses an Origin from another site.
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow() //nolint:errcheck // closing an already closed connection is fine
	conn.SetReadLimit(4 << 10)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	out := make(chan []byte, streamQueue)
	go a.readSubscriptions(ctx, cancel, conn, out, sess)
	go a.watchSession(ctx, cancel, conn, cookie.Value)

	for {
		select {
		case msg := <-out:
			writeCtx, cancelWrite := context.WithTimeout(ctx, terminalWriteTimeout)
			err := conn.Write(writeCtx, websocket.MessageText, msg)
			cancelWrite()
			if err != nil {
				return
			}
		case <-ctx.Done():
			return
		}
	}
}

// readSubscriptions applies the browser's subscribe and unsubscribe
// messages, and drops every subscription when the connection ends.
func (a *api) readSubscriptions(ctx context.Context, cancel context.CancelFunc, conn *websocket.Conn, out chan []byte, sess auth.Session) {
	topics := map[string]bool{}
	defer func() {
		for topic := range topics {
			a.Stream.Unsubscribe(topic, out)
		}
		cancel()
	}()
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		var msg streamControl
		if typ != websocket.MessageText || json.Unmarshal(data, &msg) != nil {
			_ = conn.Close(websocket.StatusUnsupportedData, "expected a JSON control message")
			return
		}
		switch msg.Type {
		case "subscribe":
			// A topic the account may not see is not delivered.
			if topics[msg.Topic] || !topicAllowed(sess, msg.Topic) {
				continue
			}
			if err := a.Stream.Subscribe(msg.Topic, out); err != nil {
				if errors.Is(err, stream.ErrUnknownTopic) {
					_ = conn.Close(websocket.StatusUnsupportedData, "unknown topic")
				}
				return
			}
			topics[msg.Topic] = true
		case "unsubscribe":
			a.Stream.Unsubscribe(msg.Topic, out)
			delete(topics, msg.Topic)
		default:
			_ = conn.Close(websocket.StatusUnsupportedData, "unknown control message")
			return
		}
	}
}

// topicAllowed reports whether an account may see a stream topic. The
// metrics are for everyone signed in.
func topicAllowed(sess auth.Session, topic string) bool {
	switch topic {
	case "processes":
		return sess.Permissions.Can(auth.ModProcesses, auth.Read)
	case "jobs":
		return canSeeJobs(sess)
	}
	return true
}
