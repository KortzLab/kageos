// Package assistant lets a language model answer questions about the
// server and propose actions, through tools that run with the asking
// account's permissions. Read tools run on their own; actions wait for the
// person's approval. Providers are reached over plain HTTP: Anthropic,
// Gemini and any OpenAI-compatible API, including local ones.
package assistant

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/KortzLab/kageos/internal/secrets"
)

// Providers.
const (
	Anthropic = "anthropic"
	OpenAI    = "openai"
	Gemini    = "gemini"
)

// Errors.
var (
	ErrNotConfigured = errors.New("the assistant is not set up yet")
	ErrNotFound      = errors.New("no such conversation")
	ErrNoCall        = errors.New("no such action is waiting for approval")
	ErrBusy          = errors.New("an action is waiting for approval; approve or decline it first")
)

// InvalidError is a field that cannot be used.
type InvalidError struct{ Field, Message string }

func (e *InvalidError) Error() string { return e.Message }

// Settings say which provider and model to use.
type Settings struct {
	Provider string `json:"provider"`
	// BaseURL is the API's address for OpenAI-compatible providers, such
	// as https://api.openai.com/v1 or http://localhost:11434/v1.
	BaseURL string `json:"base_url"`
	Model   string `json:"model"`
	// APIKey is never sent back; empty keeps the stored one.
	APIKey string `json:"api_key,omitempty"`
	HasKey bool   `json:"has_key"`
}

var (
	modelPattern = regexp.MustCompile(`^[A-Za-z0-9._:/@-]{1,128}$`)
	keyPattern   = regexp.MustCompile(`^[\x21-\x7e]{8,512}$`)
)

func validate(s *Settings) error {
	switch s.Provider {
	case Anthropic, Gemini:
		s.BaseURL = ""
	case OpenAI:
		u, err := url.Parse(s.BaseURL)
		local := err == nil && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1")
		secure := err == nil && (u.Scheme == "https" || (u.Scheme == "http" && local))
		if !secure || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return &InvalidError{"base_url", "Use the API's https:// address, or http:// for a provider on this server."}
		}
		s.BaseURL = strings.TrimRight(s.BaseURL, "/")
	default:
		return &InvalidError{"provider", "Choose Anthropic, Gemini or an OpenAI-compatible provider."}
	}
	if !modelPattern.MatchString(s.Model) {
		return &InvalidError{"model", "Choose a model."}
	}
	if s.APIKey != "" && !keyPattern.MatchString(s.APIKey) {
		return &InvalidError{"api_key", "The API key cannot contain spaces."}
	}
	return nil
}

// Store keeps the settings, with the API key sealed.
type Store struct {
	DB  *sql.DB
	Box *secrets.Box
}

const keyPurpose = "assistant api key"

// Get returns the settings, or ErrNotConfigured.
func (s *Store) Get(ctx context.Context) (Settings, error) {
	var st Settings
	var key []byte
	err := s.DB.QueryRowContext(ctx, "SELECT provider, base_url, model, api_key FROM assistant_settings WHERE id = 1").
		Scan(&st.Provider, &st.BaseURL, &st.Model, &key)
	if errors.Is(err, sql.ErrNoRows) {
		return st, ErrNotConfigured
	}
	st.HasKey = len(key) > 0
	return st, err
}

// key returns the API key.
func (s *Store) key(ctx context.Context) (string, error) {
	var sealed []byte
	if err := s.DB.QueryRowContext(ctx, "SELECT api_key FROM assistant_settings WHERE id = 1").Scan(&sealed); err != nil || len(sealed) == 0 {
		return "", err
	}
	plain, err := s.Box.Open(sealed, keyPurpose)
	return string(plain), err
}

// Save stores settings. An empty key keeps the stored one if the provider
// stays the same.
func (s *Store) Save(ctx context.Context, st Settings) error {
	if err := validate(&st); err != nil {
		return err
	}
	var sealed []byte
	if st.APIKey != "" {
		sealed = s.Box.Seal([]byte(st.APIKey), keyPurpose)
	} else if old, err := s.Get(ctx); err == nil && old.Provider == st.Provider && old.HasKey {
		key, err := s.key(ctx)
		if err != nil {
			return err
		}
		sealed = s.Box.Seal([]byte(key), keyPurpose)
	}
	if sealed == nil && st.Provider != OpenAI {
		return &InvalidError{"api_key", "Enter the API key."}
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO assistant_settings (id, provider, base_url, model, api_key) VALUES (1, ?, ?, ?, ?)
		ON CONFLICT (id) DO UPDATE SET provider = excluded.provider, base_url = excluded.base_url, model = excluded.model, api_key = excluded.api_key`,
		st.Provider, st.BaseURL, st.Model, sealed)
	return err
}

// Delete forgets the settings, turning the assistant off.
func (s *Store) Delete(ctx context.Context) error {
	_, err := s.DB.ExecContext(ctx, "DELETE FROM assistant_settings")
	return err
}

// Provider returns the configured provider, ready to call.
func (s *Store) Provider(ctx context.Context) (Provider, Settings, error) {
	st, err := s.Get(ctx)
	if err != nil {
		return nil, st, err
	}
	key, err := s.key(ctx)
	if err != nil {
		return nil, st, err
	}
	return newProvider(st, key), st, nil
}

// Tool is something the model may use.
type Tool struct {
	Name        string
	Description string
	// Parameters is a JSON schema of an object.
	Parameters map[string]any
	// Action tools change the server and wait for approval.
	Action bool
	// Summary describes a call to the person, as "Restart nginx.service".
	Summary func(args json.RawMessage) string
	Run     func(ctx context.Context, args json.RawMessage) (string, error)
}

// Call is the model asking for a tool.
type Call struct {
	ID   string          `json:"id"`
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

// Result is a tool's answer to a call.
type Result struct {
	CallID  string `json:"call_id"`
	Name    string `json:"name"`
	Content string `json:"content"`
	IsError bool   `json:"is_error"`
}

// Turn is one entry of a conversation: the person's text, the model's
// text and calls, or the tools' results.
type Turn struct {
	Role    string // user, assistant or tool
	Text    string
	Calls   []Call
	Results []Result
	// Raw is the model's turn as the provider sent it, to send back
	// unchanged where the provider needs that.
	Raw json.RawMessage
}

// Event is something the desktop shows.
type Event struct {
	// Kind is text, tool or approval.
	Kind    string          `json:"kind"`
	Text    string          `json:"text,omitempty"`
	CallID  string          `json:"call_id,omitempty"`
	Tool    string          `json:"tool,omitempty"`
	Args    json.RawMessage `json:"args,omitempty"`
	Summary string          `json:"summary,omitempty"`
	Result  string          `json:"result,omitempty"`
	Error   bool            `json:"error,omitempty"`
}

// Conversation is one chat, kept in memory for the account that started it.
type Conversation struct {
	ID        string
	AccountID int64
	mu        sync.Mutex
	history   []Turn
	pending   []Call
	done      []Result
	used      time.Time
}

// Manager keeps conversations and runs them.
type Manager struct {
	Store *Store
	Now   func() time.Time
	// System is the start of the instructions the model gets.
	System string
	mu     sync.Mutex
	convs  map[string]*Conversation
}

const (
	maxSteps         = 10
	maxResult        = 20000
	conversationIdle = 2 * time.Hour
	perAccount       = 10
)

// Start makes a conversation for an account, dropping its oldest past
// the limit and any idle ones.
func (m *Manager) Start(accountID int64) *Conversation {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.convs == nil {
		m.convs = map[string]*Conversation{}
	}
	now := m.Now()
	var oldest *Conversation
	count := 0
	for id, c := range m.convs {
		if now.Sub(c.used) > conversationIdle {
			delete(m.convs, id)
			continue
		}
		if c.AccountID == accountID {
			count++
			if oldest == nil || c.used.Before(oldest.used) {
				oldest = c
			}
		}
	}
	if count >= perAccount && oldest != nil {
		delete(m.convs, oldest.ID)
	}
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	c := &Conversation{ID: hex.EncodeToString(b), AccountID: accountID, used: now}
	m.convs[c.ID] = c
	return c
}

// Get returns an account's conversation.
func (m *Manager) Get(accountID int64, id string) (*Conversation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	c, ok := m.convs[id]
	if !ok || c.AccountID != accountID || m.Now().Sub(c.used) > conversationIdle {
		return nil, ErrNotFound
	}
	c.used = m.Now()
	return c, nil
}

// End forgets a conversation.
func (m *Manager) End(accountID int64, id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if c, ok := m.convs[id]; ok && c.AccountID == accountID {
		delete(m.convs, id)
	}
}

// Send adds the person's message and runs the model until it answers or
// asks for approval.
func (m *Manager) Send(ctx context.Context, c *Conversation, text string, tools []Tool) ([]Event, error) {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > 20000 {
		return nil, &InvalidError{"text", "Write a message of up to 20,000 characters."}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.pending) > 0 {
		return nil, ErrBusy
	}
	before := len(c.history)
	c.history = append(c.history, Turn{Role: "user", Text: text})
	events, err := m.run(ctx, c, tools)
	if err != nil {
		// Leave the conversation as it was, so the person can try again.
		c.history, c.pending, c.done = c.history[:before], nil, nil
	}
	return events, err
}

// Resolve approves or declines a waiting action. Once none are waiting,
// the model goes on.
func (m *Manager) Resolve(ctx context.Context, c *Conversation, callID string, approve bool, tools []Tool) ([]Event, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	i := -1
	for j, call := range c.pending {
		if call.ID == callID {
			i = j
		}
	}
	if i < 0 {
		return nil, ErrNoCall
	}
	call := c.pending[i]
	var events []Event
	if approve {
		res, ev := runTool(ctx, call, tools, true)
		c.done = append(c.done, res)
		events = append(events, ev)
	} else {
		c.done = append(c.done, Result{CallID: call.ID, Name: call.Name, Content: "The person declined this action.", IsError: true})
		events = append(events, Event{Kind: "tool", CallID: call.ID, Tool: call.Name, Result: "Declined", Error: true})
	}
	c.pending = append(c.pending[:i], c.pending[i+1:]...)
	if len(c.pending) > 0 {
		return events, nil
	}
	c.history = append(c.history, Turn{Role: "tool", Results: c.done})
	c.done = nil
	more, err := m.run(ctx, c, tools)
	return append(events, more...), err
}

// runTool runs a call. Actions run only once approved.
func runTool(ctx context.Context, call Call, tools []Tool, approved bool) (Result, Event) {
	ev := Event{Kind: "tool", CallID: call.ID, Tool: call.Name, Args: call.Args}
	var tool *Tool
	for i := range tools {
		if tools[i].Name == call.Name {
			tool = &tools[i]
		}
	}
	var out string
	var err error
	switch {
	case tool == nil:
		err = fmt.Errorf("there is no tool %q, or this account may not use it", call.Name)
	case tool.Action && !approved:
		err = errors.New("this action needs the person's approval")
	default:
		if len(call.Args) == 0 {
			call.Args = json.RawMessage("{}")
		}
		out, err = tool.Run(ctx, call.Args)
	}
	if err != nil {
		out = "Error: " + err.Error()
		ev.Error = true
	}
	if len(out) > maxResult {
		out = out[:maxResult] + "\n[cut off]"
	}
	ev.Result = out
	if tool != nil && tool.Summary != nil {
		ev.Summary = tool.Summary(call.Args)
	}
	return Result{CallID: call.ID, Name: call.Name, Content: out, IsError: err != nil}, ev
}

func (m *Manager) run(ctx context.Context, c *Conversation, tools []Tool) ([]Event, error) {
	provider, _, err := m.Store.Provider(ctx)
	if err != nil {
		return nil, err
	}
	var events []Event
	for range maxSteps {
		turn, err := provider.Complete(ctx, m.System, c.history, tools)
		if err != nil {
			return events, err
		}
		for i := range turn.Calls {
			if turn.Calls[i].ID == "" {
				turn.Calls[i].ID = fmt.Sprintf("call-%d-%d", len(c.history), i)
			}
		}
		turn.Role = "assistant"
		c.history = append(c.history, turn)
		if strings.TrimSpace(turn.Text) != "" {
			events = append(events, Event{Kind: "text", Text: strings.TrimSpace(turn.Text)})
		}
		if len(turn.Calls) == 0 {
			return events, nil
		}
		var results []Result
		for _, call := range turn.Calls {
			var tool *Tool
			for i := range tools {
				if tools[i].Name == call.Name {
					tool = &tools[i]
				}
			}
			if tool != nil && tool.Action {
				c.pending = append(c.pending, call)
				summary := call.Name
				if tool.Summary != nil {
					summary = tool.Summary(call.Args)
				}
				events = append(events, Event{Kind: "approval", CallID: call.ID, Tool: call.Name, Args: call.Args, Summary: summary})
				continue
			}
			res, ev := runTool(ctx, call, tools, false)
			results = append(results, res)
			events = append(events, ev)
		}
		if len(c.pending) > 0 {
			c.done = results
			return events, nil
		}
		c.history = append(c.history, Turn{Role: "tool", Results: results})
	}
	events = append(events, Event{Kind: "text", Text: "I stopped after several steps without an answer. Ask again, more narrowly."})
	return events, nil
}
