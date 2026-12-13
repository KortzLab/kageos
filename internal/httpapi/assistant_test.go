package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KortzLab/kageos/internal/assistant"
	"github.com/KortzLab/kageos/internal/services"
)

type fakeServices struct {
	mu   sync.Mutex
	done []string
}

func (f *fakeServices) List(context.Context) ([]services.Unit, error) {
	return []services.Unit{{Name: "nginx.service", ActiveState: "failed", SubState: "failed"}, {Name: "ssh.service", ActiveState: "active", SubState: "running"}}, nil
}

func (f *fakeServices) Get(_ context.Context, name string) (services.Unit, error) {
	return services.Unit{Name: name, ActiveState: "active", SubState: "running"}, nil
}

func (f *fakeServices) Do(_ context.Context, name string, action services.Action) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.done = append(f.done, string(action)+" "+name)
	return nil
}

// fakeModel is an OpenAI-compatible API answering from a script, and
// keeps the names of the tools each request offered.
type fakeModel struct {
	mu      sync.Mutex
	answers []string
	offered [][]string
}

func (f *fakeModel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.URL.Path == "/v1/models" {
		_, _ = io.WriteString(w, `{"data":[{"id":"local-model"}]}`)
		return
	}
	var req struct {
		Tools []struct {
			Function struct {
				Name string `json:"name"`
			} `json:"function"`
		} `json:"tools"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	var names []string
	for _, t := range req.Tools {
		names = append(names, t.Function.Name)
	}
	f.offered = append(f.offered, names)
	answer := `{"choices":[{"message":{"content":"Nothing more."}}]}`
	if len(f.answers) > 0 {
		answer, f.answers = f.answers[0], f.answers[1:]
	}
	_, _ = io.WriteString(w, answer)
}

func TestAssistant(t *testing.T) {
	model := &fakeModel{answers: []string{
		`{"choices":[{"message":{"content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"list_services","arguments":"{\"state\":\"problems\"}"}}]}}]}`,
		`{"choices":[{"message":{"content":"nginx has failed.","tool_calls":[{"id":"c2","type":"function","function":{"name":"service_action","arguments":"{\"unit\":\"nginx.service\",\"action\":\"restart\"}"}}]}}]}`,
		`{"choices":[{"message":{"content":"nginx runs again."}}]}`,
	}}
	api := httptest.NewServer(model)
	defer api.Close()
	base := "http://localhost:" + api.URL[strings.LastIndex(api.URL, ":")+1:] + "/v1"
	fake := &fakeServices{}
	srv := newTestServer(t).with(func(o *Options) { o.Services = fake })
	token, err := srv.auth.PrepareSetup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	admin := &session{t: t, h: srv.h, ip: "192.0.2.10"}
	result := runSetup(t, admin, token, srv.clock.now())
	viewer := enrol(t, srv, admin, "vic", "viewer", map[string]string{"assistant": "write"})
	operator := enrol(t, srv, admin, "olga", "operator", nil)

	if rec := admin.send(http.MethodPost, "/api/assistant/conversations", nil); rec.Code != http.StatusConflict {
		t.Errorf("conversation before setup = %d", rec.Code)
	}
	settings := map[string]string{"provider": "openai", "base_url": base, "model": "local-model"}
	if rec := operator.send(http.MethodPut, "/api/assistant/settings", settings); rec.Code != http.StatusForbidden {
		t.Errorf("operator choosing the provider = %d", rec.Code)
	}
	if rec := admin.send(http.MethodPut, "/api/assistant/settings", settings); rec.Code != http.StatusForbidden {
		t.Errorf("unconfirmed provider change = %d", rec.Code)
	}
	if models := decode[map[string][]string](t, admin.send(http.MethodPost, "/api/assistant/models", settings))["models"]; !slices.Equal(models, []string{"local-model"}) {
		t.Errorf("models = %v", models)
	}
	srv.clock.t = srv.clock.t.Add(30 * time.Second)
	admin.send(http.MethodPost, "/api/auth/confirm", map[string]string{"password": "correct horse battery", "code": totpCode(t, result.secret, srv.clock.now())})
	if rec := admin.send(http.MethodPut, "/api/assistant/settings", settings); rec.Code != http.StatusNoContent {
		t.Fatalf("provider change = %d %s", rec.Code, rec.Body)
	}

	// The operator's conversation: a look-up, then an action to approve.
	id := decode[map[string]string](t, operator.send(http.MethodPost, "/api/assistant/conversations", nil))["id"]
	if rec := viewer.send(http.MethodPost, "/api/assistant/conversations/"+id+"/messages", map[string]string{"text": "hi"}); rec.Code != http.StatusNotFound {
		t.Errorf("another account's conversation = %d", rec.Code)
	}
	rec := operator.send(http.MethodPost, "/api/assistant/conversations/"+id+"/messages", map[string]string{"text": "Why is the site down?"})
	if rec.Code != http.StatusOK {
		t.Fatalf("message = %d %s", rec.Code, rec.Body)
	}
	events := decode[map[string][]assistant.Event](t, rec)["events"]
	if len(events) != 3 || events[0].Result != "nginx.service failed/failed \n" || events[2].Kind != "approval" || events[2].Summary != "Restart nginx.service" {
		t.Fatalf("events = %+v", events)
	}
	fake.mu.Lock()
	if len(fake.done) != 0 {
		t.Error("the action ran before approval")
	}
	fake.mu.Unlock()
	rec = operator.send(http.MethodPost, "/api/assistant/conversations/"+id+"/calls/c2", map[string]bool{"approve": true})
	events = decode[map[string][]assistant.Event](t, rec)["events"]
	if len(events) != 2 || events[1].Text != "nginx runs again." {
		t.Fatalf("events after approval = %+v", events)
	}
	fake.mu.Lock()
	if !slices.Equal(fake.done, []string{"restart nginx.service"}) {
		t.Errorf("actions = %v", fake.done)
	}
	fake.mu.Unlock()

	// A viewer is offered read tools only.
	id = decode[map[string]string](t, viewer.send(http.MethodPost, "/api/assistant/conversations", nil))["id"]
	viewer.send(http.MethodPost, "/api/assistant/conversations/"+id+"/messages", map[string]string{"text": "Status?"})
	model.mu.Lock()
	offeredOperator, offeredViewer := model.offered[0], model.offered[len(model.offered)-1]
	model.mu.Unlock()
	if !slices.Contains(offeredOperator, "service_action") || slices.Contains(offeredViewer, "service_action") || !slices.Contains(offeredViewer, "list_services") {
		t.Errorf("operator was offered %v, viewer %v", offeredOperator, offeredViewer)
	}
	if rec := enrol(t, srv, admin, "una", "viewer", nil).send(http.MethodPost, "/api/assistant/conversations", nil); rec.Code != http.StatusForbidden {
		t.Errorf("viewer without the assistant = %d", rec.Code)
	}

	var found bool
	for _, e := range decode[[]auditEntry](t, admin.send(http.MethodGet, "/api/audit?module=services", nil)) {
		if e.Actor == "olga" && e.Action == "restart" && e.Target == "nginx.service" && e.Detail == "approved in the assistant" {
			found = true
		}
	}
	if !found {
		t.Error("the approved action is not in the audit log")
	}
}
