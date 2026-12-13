package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Provider is a language model API.
type Provider interface {
	// Complete returns the model's next turn.
	Complete(ctx context.Context, system string, history []Turn, tools []Tool) (Turn, error)
	// Models lists the models the account may use.
	Models(ctx context.Context) ([]string, error)
}

// Addresses of the hosted APIs; tests point them elsewhere.
var (
	AnthropicURL = "https://api.anthropic.com/v1"
	GeminiURL    = "https://generativelanguage.googleapis.com/v1beta"
)

var client = &http.Client{Timeout: 3 * time.Minute}

func newProvider(s Settings, key string) Provider {
	switch s.Provider {
	case Anthropic:
		return &anthropic{model: s.Model, key: key, base: AnthropicURL}
	case Gemini:
		return &gemini{model: s.Model, key: key, base: GeminiURL}
	default:
		return &openAI{model: s.Model, key: key, base: s.BaseURL}
	}
}

// List returns the models a provider offers with the given settings, to
// choose from before saving them. An empty key uses the stored one.
func (s *Store) List(ctx context.Context, st Settings) ([]string, error) {
	st.Model = "x"
	if err := validate(&st); err != nil {
		return nil, err
	}
	key := st.APIKey
	if key == "" {
		if old, err := s.Get(ctx); err == nil && old.Provider == st.Provider {
			if key, err = s.key(ctx); err != nil {
				return nil, err
			}
		}
	}
	return newProvider(st, key).Models(ctx)
}

// APIError is an error the provider reported.
type APIError struct {
	Status  int
	Message string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("the provider answered %d", e.Status)
	}
	return fmt.Sprintf("the provider answered %d: %s", e.Status, e.Message)
}

// call sends a JSON request and decodes the JSON answer into out.
func call(ctx context.Context, method, url string, headers map[string]string, body, out any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		var uerr *urlError
		if errors.As(err, &uerr) {
			return fmt.Errorf("could not reach the provider: %w", uerr.Err)
		}
		return fmt.Errorf("could not reach the provider: %w", err)
	}
	defer resp.Body.Close() //nolint:errcheck // read fully below
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		// Every provider puts a message in error.message, or error as a string.
		var e struct {
			Error json.RawMessage `json:"error"`
		}
		msg := ""
		if json.Unmarshal(data, &e) == nil && len(e.Error) > 0 {
			var inner struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(e.Error, &inner) == nil && inner.Message != "" {
				msg = inner.Message
			} else {
				_ = json.Unmarshal(e.Error, &msg)
			}
		}
		return &APIError{Status: resp.StatusCode, Message: truncate(msg, 300)}
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("the provider's answer could not be read: %w", err)
	}
	return nil
}

type urlError = url.Error

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}

func schema(t Tool) map[string]any {
	if t.Parameters != nil {
		return t.Parameters
	}
	return map[string]any{"type": "object", "properties": map[string]any{}}
}

// openAI speaks the chat completions API most providers offer.
type openAI struct{ model, key, base string }

func (p *openAI) headers() map[string]string {
	if p.key == "" {
		return nil
	}
	return map[string]string{"Authorization": "Bearer " + p.key}
}

func (p *openAI) Complete(ctx context.Context, system string, history []Turn, tools []Tool) (Turn, error) {
	type fn struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	}
	type toolCall struct {
		ID       string `json:"id"`
		Type     string `json:"type"`
		Function fn     `json:"function"`
	}
	type message struct {
		Role       string     `json:"role"`
		Content    *string    `json:"content"`
		ToolCalls  []toolCall `json:"tool_calls,omitempty"`
		ToolCallID string     `json:"tool_call_id,omitempty"`
	}
	text := func(s string) *string { return &s }
	messages := []message{{Role: "system", Content: text(system)}}
	for _, t := range history {
		switch t.Role {
		case "user":
			messages = append(messages, message{Role: "user", Content: text(t.Text)})
		case "assistant":
			m := message{Role: "assistant"}
			if t.Text != "" || len(t.Calls) == 0 {
				m.Content = text(t.Text)
			}
			for _, c := range t.Calls {
				m.ToolCalls = append(m.ToolCalls, toolCall{ID: c.ID, Type: "function", Function: fn{Name: c.Name, Arguments: string(c.Args)}})
			}
			messages = append(messages, m)
		case "tool":
			for _, r := range t.Results {
				messages = append(messages, message{Role: "tool", ToolCallID: r.CallID, Content: text(r.Content)})
			}
		}
	}
	body := map[string]any{"model": p.model, "messages": messages}
	if len(tools) > 0 {
		var specs []map[string]any
		for _, t := range tools {
			specs = append(specs, map[string]any{"type": "function", "function": map[string]any{"name": t.Name, "description": t.Description, "parameters": schema(t)}})
		}
		body["tools"] = specs
	}
	var resp struct {
		Choices []struct {
			Message struct {
				Content   *string    `json:"content"`
				ToolCalls []toolCall `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := call(ctx, http.MethodPost, p.base+"/chat/completions", p.headers(), body, &resp); err != nil {
		return Turn{}, err
	}
	if len(resp.Choices) == 0 {
		return Turn{}, errors.New("the provider sent no answer")
	}
	msg := resp.Choices[0].Message
	turn := Turn{}
	if msg.Content != nil {
		turn.Text = *msg.Content
	}
	for _, c := range msg.ToolCalls {
		args := json.RawMessage(c.Function.Arguments)
		if !json.Valid(args) {
			args = json.RawMessage("{}")
		}
		turn.Calls = append(turn.Calls, Call{ID: c.ID, Name: c.Function.Name, Args: args})
	}
	return turn, nil
}

func (p *openAI) Models(ctx context.Context) ([]string, error) {
	var resp struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := call(ctx, http.MethodGet, p.base+"/models", p.headers(), nil, &resp); err != nil {
		return nil, err
	}
	var ids []string
	for _, m := range resp.Data {
		ids = append(ids, m.ID)
	}
	sort.Strings(ids)
	return ids, nil
}

// anthropic speaks Anthropic's Messages API.
type anthropic struct{ model, key, base string }

func (p *anthropic) headers() map[string]string {
	return map[string]string{"x-api-key": p.key, "anthropic-version": "2023-06-01"}
}

func (p *anthropic) Complete(ctx context.Context, system string, history []Turn, tools []Tool) (Turn, error) {
	type message struct {
		Role    string            `json:"role"`
		Content []json.RawMessage `json:"content"`
	}
	var messages []message
	add := func(role string, blocks ...json.RawMessage) {
		// Consecutive turns of one role become one message.
		if n := len(messages); n > 0 && messages[n-1].Role == role {
			messages[n-1].Content = append(messages[n-1].Content, blocks...)
			return
		}
		messages = append(messages, message{Role: role, Content: blocks})
	}
	block := func(v any) json.RawMessage {
		b, _ := json.Marshal(v)
		return b
	}
	for _, t := range history {
		switch t.Role {
		case "user":
			add("user", block(map[string]string{"type": "text", "text": t.Text}))
		case "assistant":
			var blocks []json.RawMessage
			if json.Unmarshal(t.Raw, &blocks) != nil {
				blocks = nil
			}
			add("assistant", blocks...)
		case "tool":
			for _, r := range t.Results {
				add("user", block(map[string]any{"type": "tool_result", "tool_use_id": r.CallID, "content": r.Content, "is_error": r.IsError}))
			}
		}
	}
	body := map[string]any{"model": p.model, "max_tokens": 4096, "system": system, "messages": messages}
	if len(tools) > 0 {
		var specs []map[string]any
		for _, t := range tools {
			specs = append(specs, map[string]any{"name": t.Name, "description": t.Description, "input_schema": schema(t)})
		}
		body["tools"] = specs
	}
	var resp struct {
		Content []json.RawMessage `json:"content"`
	}
	if err := call(ctx, http.MethodPost, p.base+"/messages", p.headers(), body, &resp); err != nil {
		return Turn{}, err
	}
	turn := Turn{}
	turn.Raw, _ = json.Marshal(resp.Content)
	for _, raw := range resp.Content {
		var b struct {
			Type  string          `json:"type"`
			Text  string          `json:"text"`
			ID    string          `json:"id"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		}
		if json.Unmarshal(raw, &b) != nil {
			continue
		}
		switch b.Type {
		case "text":
			turn.Text += b.Text
		case "tool_use":
			turn.Calls = append(turn.Calls, Call{ID: b.ID, Name: b.Name, Args: b.Input})
		}
	}
	return turn, nil
}

func (p *anthropic) Models(ctx context.Context) ([]string, error) {
	var resp struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := call(ctx, http.MethodGet, p.base+"/models?limit=1000", p.headers(), nil, &resp); err != nil {
		return nil, err
	}
	var ids []string
	for _, m := range resp.Data {
		ids = append(ids, m.ID)
	}
	return ids, nil
}

// gemini speaks the Gemini API's generateContent.
type gemini struct{ model, key, base string }

func (p *gemini) headers() map[string]string { return map[string]string{"x-goog-api-key": p.key} }

func (p *gemini) Complete(ctx context.Context, system string, history []Turn, tools []Tool) (Turn, error) {
	type content struct {
		Role  string            `json:"role"`
		Parts []json.RawMessage `json:"parts"`
	}
	var contents []content
	add := func(role string, parts ...json.RawMessage) {
		if n := len(contents); n > 0 && contents[n-1].Role == role {
			contents[n-1].Parts = append(contents[n-1].Parts, parts...)
			return
		}
		contents = append(contents, content{Role: role, Parts: parts})
	}
	part := func(v any) json.RawMessage {
		b, _ := json.Marshal(v)
		return b
	}
	for _, t := range history {
		switch t.Role {
		case "user":
			add("user", part(map[string]string{"text": t.Text}))
		case "assistant":
			// The model's parts go back unchanged: they carry the thought
			// signatures later turns need.
			var parts []json.RawMessage
			if json.Unmarshal(t.Raw, &parts) != nil {
				parts = nil
			}
			add("model", parts...)
		case "tool":
			for _, r := range t.Results {
				resp := map[string]any{"name": r.Name, "response": map[string]any{"result": r.Content}}
				if !strings.HasPrefix(r.CallID, "call-") {
					resp["id"] = r.CallID
				}
				add("user", part(map[string]any{"functionResponse": resp}))
			}
		}
	}
	body := map[string]any{
		"systemInstruction": map[string]any{"parts": []map[string]string{{"text": system}}},
		"contents":          contents,
	}
	if len(tools) > 0 {
		var decls []map[string]any
		for _, t := range tools {
			d := map[string]any{"name": t.Name, "description": t.Description}
			// Gemini refuses objects without properties; such tools take none.
			if props, _ := schema(t)["properties"].(map[string]any); len(props) > 0 {
				d["parameters"] = schema(t)
			}
			decls = append(decls, d)
		}
		body["tools"] = []map[string]any{{"functionDeclarations": decls}}
	}
	var resp struct {
		Candidates []struct {
			Content struct {
				Parts []json.RawMessage `json:"parts"`
			} `json:"content"`
			FinishReason string `json:"finishReason"`
		} `json:"candidates"`
	}
	if err := call(ctx, http.MethodPost, p.base+"/models/"+url.PathEscape(p.model)+":generateContent", p.headers(), body, &resp); err != nil {
		return Turn{}, err
	}
	if len(resp.Candidates) == 0 {
		return Turn{}, errors.New("the provider sent no answer")
	}
	parts := resp.Candidates[0].Content.Parts
	turn := Turn{}
	turn.Raw, _ = json.Marshal(parts)
	for _, raw := range parts {
		var pt struct {
			Text         string `json:"text"`
			Thought      bool   `json:"thought"`
			FunctionCall *struct {
				ID   string          `json:"id"`
				Name string          `json:"name"`
				Args json.RawMessage `json:"args"`
			} `json:"functionCall"`
		}
		if json.Unmarshal(raw, &pt) != nil || pt.Thought {
			continue
		}
		turn.Text += pt.Text
		if fc := pt.FunctionCall; fc != nil {
			turn.Calls = append(turn.Calls, Call{ID: fc.ID, Name: fc.Name, Args: fc.Args})
		}
	}
	if turn.Text == "" && len(turn.Calls) == 0 && resp.Candidates[0].FinishReason != "STOP" {
		return Turn{}, fmt.Errorf("the provider stopped: %s", resp.Candidates[0].FinishReason)
	}
	return turn, nil
}

func (p *gemini) Models(ctx context.Context) ([]string, error) {
	var resp struct {
		Models []struct {
			Name    string   `json:"name"`
			Methods []string `json:"supportedGenerationMethods"`
		} `json:"models"`
	}
	if err := call(ctx, http.MethodGet, p.base+"/models?pageSize=1000", p.headers(), nil, &resp); err != nil {
		return nil, err
	}
	var ids []string
	for _, m := range resp.Models {
		for _, method := range m.Methods {
			if method == "generateContent" {
				ids = append(ids, strings.TrimPrefix(m.Name, "models/"))
			}
		}
	}
	sort.Strings(ids)
	return ids, nil
}
