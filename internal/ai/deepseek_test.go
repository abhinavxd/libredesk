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
	if c.cfg.Vision || c.cfg.ReasoningEffort != "" {
		t.Fatal("DeepSeek must not send images or reasoning_effort")
	}
}

// deepseek-reasoner returns its reasoning apart from the answer and expects it back while a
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
	payload := models.ChatCompletionPayload{Messages: []models.ChatMessage{{Role: "user", Content: "hi", Images: []models.ChatImage{{MediaType: "image/png", Data: "AA=="}}}}}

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

	// The DeepSeek request carried no image parts.
	if content, ok := bodies[0]["messages"].([]any)[1].(map[string]any)["content"].(string); !ok || content != "hi" {
		t.Fatalf("DeepSeek request should send plain text content, got %#v", bodies[0]["messages"])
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
