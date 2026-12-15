package translation

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type staticConfigLoader struct {
	cfg Config
	err error
}

func (s staticConfigLoader) GetTranslationConfig() (Config, error) {
	return s.cfg, s.err
}

func TestProtectAndRestoreTokens(t *testing.T) {
	input := "Hola @alice, revisa https://example.com/docs?a=1&b=2 y ejecuta `go test ./...` o:\n```go\nfmt.Println(\"hi\")\n```"
	protected, tokens := protectTokens(input)

	if len(tokens) != 4 {
		t.Fatalf("expected 4 protected tokens, got %d: %v", len(tokens), tokens)
	}
	if protected == input {
		t.Fatal("expected input to be tokenized")
	}

	restored := restoreTokens(protected, tokens)
	if restored != input {
		t.Fatalf("restored mismatch:\nwant: %s\ngot:  %s", input, restored)
	}
}

func TestNormalizeAndLanguageName(t *testing.T) {
	if got := NormalizeLang("en-US"); got != "en" {
		t.Fatalf("expected en, got %q", got)
	}
	if got := NormalizeLang("zh_CN"); got != "zh" {
		t.Fatalf("expected zh, got %q", got)
	}
	if got := LanguageName("es-MX"); got != "Spanish" {
		t.Fatalf("expected Spanish, got %q", got)
	}
}

func TestTranslateDeepLAndFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var reqBody struct {
			Text []string `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&reqBody)
		translated := strings.ReplaceAll(reqBody.Text[0], "Hola", "Hello")
		translated = strings.ReplaceAll(translated, "mira", "check")

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"translations": []map[string]string{
				{
					"detected_source_language": "ES",
					"text":                     translated,
				},
			},
		})
	}))
	defer srv.Close()

	mgr := New(Opts{
		ConfigLoader: staticConfigLoader{cfg: Config{
			Enabled:  true,
			Provider: ProviderDeepL,
			APIKey:   "test-key",
			Endpoint: srv.URL,
		}},
		HTTPClient: srv.Client(),
	})

	res := mgr.Translate(context.Background(), TranslateRequest{
		MessageUUID: "msg-1",
		Text:        "Hola @agent mira https://libredesk.io",
		TargetLang:  "en",
	})
	if !res.Translated {
		t.Fatal("expected translated=true")
	}
	if res.DetectedLang != "es" || res.DetectedLangName != "Spanish" {
		t.Fatalf("unexpected detected lang: %+v", res)
	}
	if res.TranslatedText != "Hello @agent check https://libredesk.io" {
		t.Fatalf("unexpected translated text: %q", res.TranslatedText)
	}

	// Verify graceful fallback when provider fails.
	failMgr := New(Opts{
		ConfigLoader: staticConfigLoader{cfg: Config{
			Enabled:  true,
			Provider: ProviderDeepL,
			APIKey:   "test-key",
			Endpoint: "http://127.0.0.1:1/unreachable",
		}},
	})
	fallback := failMgr.Translate(context.Background(), TranslateRequest{
		MessageUUID: "msg-2",
		Text:        "Original text",
		TargetLang:  "en",
	})
	if fallback.Translated {
		t.Fatal("expected fallback translated=false on error")
	}
	if fallback.TranslatedText != "Original text" {
		t.Fatalf("expected original text on fallback, got %q", fallback.TranslatedText)
	}
}
