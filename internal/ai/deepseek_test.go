package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/ai/models"
	"github.com/knadh/go-i18n"
	"github.com/zerodha/logf"
)

func TestDeepSeekDefaults(t *testing.T) {
	lo := logf.New(logf.Opts{Writer: &bytes.Buffer{}})
	c := NewOpenAIClient(models.ProviderConfig{Provider: models.ProviderDeepSeek, Vision: true, ReasoningEffort: "high"}, &lo, http.DefaultClient, time.UTC)
	if c.cfg.BaseURL != defaultDeepSeekBaseURL || c.cfg.Model != defaultDeepSeekModel {
		t.Fatalf("unexpected defaults: %q %q", c.cfg.BaseURL, c.cfg.Model)
	}
	// deepseek-flash reads images and takes reasoning_effort, so both are kept.
	if !c.cfg.Vision || c.cfg.ReasoningEffort != "high" {
		t.Fatal("DeepSeek must keep vision and reasoning_effort as configured")
	}
}

// With tools, DeepSeek's thinking mode rejects a request whose earlier assistant turns lack
// their reasoning, so thinking is turned off for such requests only.
func TestDeepSeekThinkingOffWithoutReasoningHistory(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		w.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer srv.Close()
	lo := logf.New(logf.Opts{Writer: &bytes.Buffer{}})
	tools := []models.ToolDef{{Type: "function", Function: models.ToolFunction{Name: "search", Parameters: []byte(`{}`)}}}
	history := []models.ChatMessage{{Role: "user", Content: "a"}, {Role: models.RoleAssistant, Content: "b"}, {Role: "user", Content: "c"}}
	withReasoning := []models.ChatMessage{{Role: "user", Content: "a"}, {Role: models.RoleAssistant, ReasoningContent: "r", ToolCalls: []models.ToolCall{{ID: "1", Type: "function"}}}}

	cases := []struct {
		name     string
		effort   string
		msgs     []models.ChatMessage
		tools    []models.ToolDef
		provider string
		want     any
	}{
		{"history without reasoning", "high", history, tools, models.ProviderDeepSeek, "none"},
		{"default effort is thinking", "", history, tools, models.ProviderDeepSeek, "none"},
		{"reasoning kept in the run", "high", withReasoning, tools, models.ProviderDeepSeek, "high"},
		{"no tools", "high", history, nil, models.ProviderDeepSeek, "high"},
		{"other providers untouched", "high", history, tools, models.ProviderOpenAI, "high"},
	}
	for i, c := range cases {
		client := NewOpenAIClient(models.ProviderConfig{Provider: c.provider, BaseURL: srv.URL, APIKey: "k", Model: "m", ReasoningEffort: c.effort}, &lo, srv.Client(), time.UTC)
		if _, err := client.SendChatCompletion(context.Background(), models.ChatCompletionPayload{Messages: c.msgs, Tools: c.tools}); err != nil {
			t.Fatal(err)
		}
		if got := bodies[i]["reasoning_effort"]; got != c.want {
			t.Errorf("%s: reasoning_effort %v, want %v", c.name, got, c.want)
		}
	}
}

// DeepSeek's thinking mode returns its reasoning apart from the answer and expects it back while a
// run keeps calling tools. Other providers must neither keep nor send it.
func TestDeepSeekReasoningRoundTrip(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decoding request body: %v", err)
		}
		bodies = append(bodies, body)
		w.Write([]byte(`{"choices":[{"message":{"content":"","reasoning_content":"look it up","tool_calls":[{"id":"c1","type":"function","function":{"name":"search","arguments":"{}"}}]}}]}`))
	}))
	defer srv.Close()
	lo := logf.New(logf.Opts{Writer: &bytes.Buffer{}})
	payload := models.ChatCompletionPayload{Messages: []models.ChatMessage{{Role: "user", Content: "hi"}}}

	for _, tc := range []struct {
		provider string
		want     string
	}{{models.ProviderDeepSeek, "look it up"}, {models.ProviderOpenAI, ""}} {
		client := NewOpenAIClient(models.ProviderConfig{Provider: tc.provider, BaseURL: srv.URL, APIKey: "k", Model: "m-" + tc.provider}, &lo, srv.Client(), time.UTC)
		res, err := client.SendChatCompletion(context.Background(), payload)
		if err != nil {
			t.Fatal(err)
		}
		if res.ReasoningContent != tc.want {
			t.Fatalf("%s: reasoning %q, want %q", tc.provider, res.ReasoningContent, tc.want)
		}
	}


	b, err := json.Marshal(models.ChatMessage{Role: models.RoleAssistant, ReasoningContent: "look it up"})
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	_ = json.Unmarshal(b, &wire)
	if wire["reasoning_content"] != "look it up" {
		t.Fatalf("assistant message must carry reasoning_content back: %s", b)
	}
	b, _ = json.Marshal(models.ChatMessage{Role: models.RoleAssistant, Content: "x"})
	if bytes.Contains(b, []byte("reasoning_content")) {
		t.Fatalf("messages without reasoning must not send the field: %s", b)
	}
}

func TestProviderForRejectsDeepSeekEmbeddings(t *testing.T) {
	tr, err := i18n.New([]byte(`{"_.code": "en", "_.name": "English", "admin.ai.deepseekNoEmbeddings": "no embeddings"}`))
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{i18n: tr}
	if p, err := m.providerFor(models.ProviderTypeCompletion, models.ProviderDeepSeek); err != nil || p != models.ProviderDeepSeek {
		t.Fatalf("completion: %q %v", p, err)
	}
	if _, err := m.providerFor(models.ProviderTypeEmbedding, models.ProviderDeepSeek); err == nil {
		t.Fatal("DeepSeek has no embeddings API and must be refused for embeddings")
	}
	if p, _ := m.providerFor(models.ProviderTypeEmbedding, "anything"); p != models.ProviderOpenAI {
		t.Fatalf("unknown providers fall back to openai, got %q", p)
	}
}
