package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KortzLab/kageos/internal/secrets"
	"github.com/KortzLab/kageos/internal/store"
)

func newStore(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	db, err := store.Open(ctx, filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := store.Migrate(ctx, db, store.Schema); err != nil {
		t.Fatal(err)
	}
	box, err := secrets.Load(filepath.Join(dir, "secret.key"))
	if err != nil {
		t.Fatal(err)
	}
	return &Store{DB: db, Box: box}
}

// fakeAPI answers with the queued bodies in turn and keeps the requests.
type fakeAPI struct {
	mu       sync.Mutex
	answers  []string
	requests []map[string]any
	headers  []http.Header
	paths    []string
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, _ := io.ReadAll(r.Body)
	var req map[string]any
	_ = json.Unmarshal(body, &req)
	f.requests = append(f.requests, req)
	f.headers = append(f.headers, r.Header.Clone())
	f.paths = append(f.paths, r.URL.RequestURI())
	if len(f.answers) == 0 {
		http.Error(w, `{"error":{"message":"no more answers"}}`, http.StatusTooManyRequests)
		return
	}
	answer := f.answers[0]
	f.answers = f.answers[1:]
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, answer)
}

func (f *fakeAPI) request(i int) map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[i]
}

func TestSettings(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	if _, err := s.Get(ctx); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("empty settings = %v", err)
	}
	bad := []Settings{
		{Provider: "other", Model: "m"},
		{Provider: Anthropic, Model: "m"}, // no key
		{Provider: Anthropic, Model: "has space", APIKey: "sk-12345678"},
		{Provider: OpenAI, BaseURL: "http://api.example.com/v1", Model: "m"},
		{Provider: OpenAI, BaseURL: "https://user:pw@api.example.com/v1", Model: "m"}, //nolint:gosec // a refused example
		{Provider: OpenAI, BaseURL: "ftp://localhost/v1", Model: "m"},
		{Provider: Gemini, Model: "m", APIKey: "key with spaces"},
	}
	for _, st := range bad {
		var invalid *InvalidError
		if err := s.Save(ctx, st); !errors.As(err, &invalid) {
			t.Errorf("Save(%+v) = %v", st, err)
		}
	}
	if err := s.Save(ctx, Settings{Provider: Anthropic, Model: "model-1", APIKey: "sk-secret-1"}); err != nil {
		t.Fatal(err)
	}
	// Saving without a key keeps it, for the same provider.
	if err := s.Save(ctx, Settings{Provider: Anthropic, Model: "model-2"}); err != nil {
		t.Fatal(err)
	}
	if key, _ := s.key(ctx); key != "sk-secret-1" {
		t.Errorf("key = %q", key)
	}
	if err := s.Save(ctx, Settings{Provider: Gemini, Model: "model-3"}); err == nil {
		t.Error("another provider kept the old key")
	}
	// A local OpenAI-compatible provider needs no key and may use http.
	if err := s.Save(ctx, Settings{Provider: OpenAI, BaseURL: "http://localhost:11434/v1/", Model: "llama3.3:70b"}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get(ctx)
	if got.BaseURL != "http://localhost:11434/v1" || got.HasKey {
		t.Errorf("settings = %+v", got)
	}
}

var tools = []Tool{
	{
		Name: "list_services", Description: "Lists services.",
		Run: func(context.Context, json.RawMessage) (string, error) { return "nginx.service failed", nil },
	},
	{
		Name: "restart_service", Description: "Restarts a service.", Action: true,
		Parameters: map[string]any{"type": "object", "properties": map[string]any{"unit": map[string]any{"type": "string"}}, "required": []string{"unit"}},
		Summary:    func(args json.RawMessage) string { return "Restart " + string(args) },
		Run: func(_ context.Context, args json.RawMessage) (string, error) {
			var a struct{ Unit string }
			_ = json.Unmarshal(args, &a)
			return "restarted " + a.Unit, nil
		},
	},
}

func openAIManager(t *testing.T, api *fakeAPI) *Manager {
	t.Helper()
	srv := httptest.NewServer(api)
	t.Cleanup(srv.Close)
	s := newStore(t)
	if err := s.Save(context.Background(), Settings{Provider: OpenAI, BaseURL: "http://127.0.0.1:" + srv.URL[strings.LastIndex(srv.URL, ":")+1:] + "/v1", Model: "m", APIKey: "sk-test-key"}); err != nil {
		t.Fatal(err)
	}
	return &Manager{Store: s, Now: time.Now, System: "You help."}
}

func TestConversation(t *testing.T) {
	ctx := context.Background()
	api := &fakeAPI{answers: []string{
		// The model looks something up, then asks to restart and explains.
		`{"choices":[{"message":{"content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"list_services","arguments":"{}"}}]}}]}`,
		`{"choices":[{"message":{"content":"nginx failed; I will restart it.","tool_calls":[{"id":"c2","type":"function","function":{"name":"restart_service","arguments":"{\"unit\":\"nginx.service\"}"}}]}}]}`,
		`{"choices":[{"message":{"content":"Done: nginx is running again."}}]}`,
		`{"choices":[{"message":{"content":null,"tool_calls":[{"id":"c3","type":"function","function":{"name":"restart_service","arguments":"{\"unit\":\"ssh.service\"}"}}]}}]}`,
		`{"choices":[{"message":{"content":"Understood, I left it alone."}}]}`,
	}}
	m := openAIManager(t, api)
	c := m.Start(1)
	if _, err := m.Get(2, c.ID); !errors.Is(err, ErrNotFound) {
		t.Error("another account opened the conversation")
	}

	events, err := m.Send(ctx, c, "Why is my site down?", tools)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 3 || events[0].Kind != "tool" || events[0].Result != "nginx.service failed" ||
		events[1].Kind != "text" || events[2].Kind != "approval" || events[2].CallID != "c2" || events[2].Summary != `Restart {"unit":"nginx.service"}` {
		t.Fatalf("events = %+v", events)
	}
	if _, err := m.Send(ctx, c, "hello?", tools); !errors.Is(err, ErrBusy) {
		t.Errorf("message while an action waits = %v", err)
	}
	if _, err := m.Resolve(ctx, c, "c9", true, tools); !errors.Is(err, ErrNoCall) {
		t.Errorf("unknown call = %v", err)
	}
	events, err = m.Resolve(ctx, c, "c2", true, tools)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || events[0].Result != "restarted nginx.service" || events[1].Text != "Done: nginx is running again." {
		t.Fatalf("events after approval = %+v", events)
	}

	// The request after approval carries the whole exchange in OpenAI's form.
	req := api.request(2)
	msgs, _ := req["messages"].([]any)
	roles := []string{}
	for _, raw := range msgs {
		msg, _ := raw.(map[string]any)
		role, _ := msg["role"].(string)
		roles = append(roles, role)
	}
	if strings.Join(roles, " ") != "system user assistant tool assistant tool" {
		t.Errorf("roles = %v", roles)
	}
	last, _ := msgs[len(msgs)-1].(map[string]any)
	if last["tool_call_id"] != "c2" || last["content"] != "restarted nginx.service" {
		t.Errorf("tool message = %v", last)
	}
	if specs, _ := req["tools"].([]any); len(specs) != 2 {
		t.Errorf("tools = %v", req["tools"])
	}
	if api.headers[0].Get("Authorization") != "Bearer sk-test-key" {
		t.Errorf("authorization = %q", api.headers[0].Get("Authorization"))
	}

	// Declining tells the model, which answers.
	if _, err := m.Send(ctx, c, "Also restart ssh.", tools); err != nil {
		t.Fatal(err)
	}
	events, err = m.Resolve(ctx, c, "c3", false, tools)
	if err != nil || len(events) != 2 || !events[0].Error || events[1].Text != "Understood, I left it alone." {
		t.Fatalf("events after declining = %+v, %v", events, err)
	}

	// A provider error leaves the conversation as it was.
	n := len(c.history)
	if _, err := m.Send(ctx, c, "And now?", tools); err == nil || !strings.Contains(err.Error(), "no more answers") {
		t.Errorf("provider error = %v", err)
	}
	if len(c.history) != n {
		t.Errorf("history grew on error: %d to %d", n, len(c.history))
	}
}

func TestToolsTheAccountLacks(t *testing.T) {
	api := &fakeAPI{answers: []string{
		`{"choices":[{"message":{"content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"restart_service","arguments":"{}"}}]}}]}`,
		`{"choices":[{"message":{"content":"I cannot do that."}}]}`,
	}}
	m := openAIManager(t, api)
	c := m.Start(1)
	// Only the read tool is offered; a call to anything else fails.
	events, err := m.Send(context.Background(), c, "Restart nginx", tools[:1])
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 2 || !events[0].Error || !strings.Contains(events[0].Result, "may not use it") {
		t.Errorf("events = %+v", events)
	}
}

func TestAnthropic(t *testing.T) {
	api := &fakeAPI{answers: []string{
		`{"content":[{"type":"text","text":"Checking."},{"type":"tool_use","id":"toolu_1","name":"list_services","input":{}}],"stop_reason":"tool_use"}`,
		`{"content":[{"type":"text","text":"nginx has failed."}],"stop_reason":"end_turn"}`,
		`{"data":[{"id":"model-b"},{"id":"model-a"}]}`,
	}}
	srv := httptest.NewServer(api)
	defer srv.Close()
	p := &anthropic{model: "model-a", key: "sk-ant-key", base: srv.URL + "/v1"}
	m := &Manager{Now: time.Now, System: "You help."}
	c := &Conversation{}
	c.history = []Turn{{Role: "user", Text: "Status?"}}
	turn, err := p.Complete(context.Background(), m.System, c.history, tools)
	if err != nil || turn.Text != "Checking." || len(turn.Calls) != 1 || turn.Calls[0].ID != "toolu_1" {
		t.Fatalf("turn = %+v, %v", turn, err)
	}
	turn.Role = "assistant"
	history := slices.Concat(c.history, []Turn{
		turn,
		{Role: "tool", Results: []Result{{CallID: "toolu_1", Name: "list_services", Content: "nginx.service failed"}}},
		{Role: "user", Text: "Fix it?"},
	})
	turn, err = p.Complete(context.Background(), m.System, history, tools)
	if err != nil || turn.Text != "nginx has failed." {
		t.Fatalf("second turn = %+v, %v", turn, err)
	}
	if h := api.headers[0]; h.Get("x-api-key") != "sk-ant-key" || h.Get("anthropic-version") != "2023-06-01" || api.paths[0] != "/v1/messages" {
		t.Errorf("headers = %v, path %s", h, api.paths[0])
	}
	req := api.request(1)
	if req["system"] != "You help." || req["model"] != "model-a" {
		t.Errorf("request = %v", req)
	}
	// The tool result and the next question share one user message, after
	// the assistant's blocks sent back unchanged.
	msgs, _ := req["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("messages = %v", msgs)
	}
	assistantMsg, _ := msgs[1].(map[string]any)
	userMsg, _ := msgs[2].(map[string]any)
	blocks, _ := userMsg["content"].([]any)
	first, _ := blocks[0].(map[string]any)
	if assistantMsg["role"] != "assistant" || len(blocks) != 2 || first["type"] != "tool_result" || first["tool_use_id"] != "toolu_1" {
		t.Errorf("messages = %v", msgs)
	}
	specs, _ := req["tools"].([]any)
	spec, _ := specs[1].(map[string]any)
	if spec["name"] != "restart_service" || spec["input_schema"] == nil {
		t.Errorf("tool spec = %v", spec)
	}
	models, err := p.Models(context.Background())
	if err != nil || strings.Join(models, ",") != "model-b,model-a" {
		t.Errorf("models = %v, %v", models, err)
	}
}

func TestGemini(t *testing.T) {
	api := &fakeAPI{answers: []string{
		`{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"list_services","args":{}},"thoughtSignature":"c2lnbmF0dXJl"}]},"finishReason":"STOP"}]}`,
		`{"candidates":[{"content":{"role":"model","parts":[{"text":"nginx has failed."}]},"finishReason":"STOP"}]}`,
		`{"models":[{"name":"models/model-a","supportedGenerationMethods":["generateContent"]},{"name":"models/embed","supportedGenerationMethods":["embedContent"]}]}`,
	}}
	srv := httptest.NewServer(api)
	defer srv.Close()
	p := &gemini{model: "model-a", key: "g-key-123", base: srv.URL + "/v1beta"}
	history := []Turn{{Role: "user", Text: "Status?"}}
	turn, err := p.Complete(context.Background(), "You help.", history, tools)
	if err != nil || len(turn.Calls) != 1 || turn.Calls[0].Name != "list_services" {
		t.Fatalf("turn = %+v, %v", turn, err)
	}
	if api.paths[0] != "/v1beta/models/model-a:generateContent" || api.headers[0].Get("x-goog-api-key") != "g-key-123" {
		t.Errorf("path %s, headers %v", api.paths[0], api.headers[0])
	}
	turn.Role = "assistant"
	turn.Calls[0].ID = "call-1-0"
	history = append(history, turn, Turn{Role: "tool", Results: []Result{{CallID: "call-1-0", Name: "list_services", Content: "nginx.service failed"}}})
	if turn, err = p.Complete(context.Background(), "You help.", history, tools); err != nil || turn.Text != "nginx has failed." {
		t.Fatalf("second turn = %+v, %v", turn, err)
	}
	req := api.request(1)
	contents, _ := req["contents"].([]any)
	model, _ := contents[1].(map[string]any)
	parts, _ := model["parts"].([]any)
	part, _ := parts[0].(map[string]any)
	if model["role"] != "model" || part["thoughtSignature"] != "c2lnbmF0dXJl" {
		t.Errorf("the model's turn was not sent back unchanged: %v", model)
	}
	reply, _ := contents[2].(map[string]any)
	if b, _ := json.Marshal(reply); !strings.Contains(string(b), `"functionResponse":{"name":"list_services","response":{"result":"nginx.service failed"}}`) {
		t.Errorf("function response = %s", b)
	}
	// A tool without parameters is declared without them.
	if b, _ := json.Marshal(req["tools"]); !strings.Contains(string(b), `{"description":"Lists services.","name":"list_services"}`) {
		t.Errorf("tools = %s", b)
	}
	models, err := p.Models(context.Background())
	if err != nil || strings.Join(models, ",") != "model-a" {
		t.Errorf("models = %v, %v", models, err)
	}
}

func TestProviderErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
	}))
	defer srv.Close()
	p := &anthropic{model: "m", key: "bad", base: srv.URL}
	_, err := p.Complete(context.Background(), "", []Turn{{Role: "user", Text: "hi"}}, nil)
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 401 || apiErr.Message != "invalid x-api-key" {
		t.Errorf("error = %v", err)
	}
}
