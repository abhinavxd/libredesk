package ai

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/ai/models"
	"github.com/abhinavxd/libredesk/internal/crypto"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/jmoiron/sqlx/types"
	"github.com/knadh/go-i18n"
	"github.com/zerodha/logf"
)

const testEncryptionKey = "01234567890123456789012345678901"

func newTestManager(t *testing.T) *Manager {
	t.Helper()
	tr, err := i18n.New([]byte(`{"_.code":"en","_.name":"English"}`))
	if err != nil {
		t.Fatalf("i18n init: %v", err)
	}
	lo := logf.New(logf.Opts{})
	return &Manager{lo: &lo, i18n: tr, encryptionKey: testEncryptionKey, pendingRuns: make(map[string]*pendingAgentRun)}
}

func TestToolDisplayNameDefaultsToName(t *testing.T) {
	m := newTestManager(t)
	for _, tc := range []struct{ displayName, want string }{
		{"", "get_order"},
		{"   ", "get_order"},
		{"  Look up order  ", "Look up order"},
	} {
		tool := &models.Tool{Name: "get_order", DisplayName: tc.displayName, URL: "https://api.example.com/order", Method: "GET"}
		if err := m.validateToolInput(tool); err != nil {
			t.Fatalf("display name %q: %v", tc.displayName, err)
		}
		if tool.DisplayName != tc.want {
			t.Fatalf("display name %q: got %q, want %q", tc.displayName, tool.DisplayName, tc.want)
		}
	}
}

func decodeToolAuth(t *testing.T, raw types.JSONText) models.ToolAuth {
	t.Helper()
	var auth models.ToolAuth
	if err := json.Unmarshal(raw, &auth); err != nil {
		t.Fatalf("unmarshal auth: %v", err)
	}
	return auth
}

func TestValidateToolInput(t *testing.T) {
	m := newTestManager(t)
	base := func() *models.Tool {
		return &models.Tool{Name: "get_order", URL: "https://api.example.com/order", Method: "GET", Parameters: types.JSONText(`{}`)}
	}
	cases := []struct {
		name    string
		mutate  func(*models.Tool)
		wantErr bool
	}{
		{"valid", func(*models.Tool) {}, false},
		{"lowercase method ok", func(tl *models.Tool) { tl.Method = "post" }, false},
		{"empty params ok", func(tl *models.Tool) { tl.Parameters = types.JSONText("") }, false},
		{"64-char name ok", func(tl *models.Tool) { tl.Name = strings.Repeat("a", 64) }, false},
		{"empty name", func(tl *models.Tool) { tl.Name = "" }, true},
		{"name with space", func(tl *models.Tool) { tl.Name = "bad name" }, true},
		{"name with symbol", func(tl *models.Tool) { tl.Name = "bad!name" }, true},
		{"name too long", func(tl *models.Tool) { tl.Name = strings.Repeat("a", 65) }, true},
		{"reserved name", func(tl *models.Tool) { tl.Name = "resolve" }, true},
		{"disallowed method", func(tl *models.Tool) { tl.Method = "DELETE" }, true},
		{"non-http url", func(tl *models.Tool) { tl.URL = "ftp://x/y" }, true},
		{"url without host", func(tl *models.Tool) { tl.URL = "http:///nohost" }, true},
		{"invalid params json", func(tl *models.Tool) { tl.Parameters = types.JSONText("not json") }, true},
		{"140-char display name ok", func(tl *models.Tool) { tl.DisplayName = strings.Repeat("a", 140) }, false},
		{"display name too long", func(tl *models.Tool) { tl.DisplayName = strings.Repeat("a", 141) }, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tool := base()
			tc.mutate(tool)
			err := m.validateToolInput(tool)
			if !tc.wantErr {
				if err != nil {
					t.Fatalf("expected no error, got %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected a rejection, got nil")
			}
			e, ok := err.(envelope.Error)
			if !ok || e.ErrorType != envelope.InputError {
				t.Fatalf("expected InputError (400), got %#v", err)
			}
		})
	}
}

func TestUpdateToolReportsCredentialChangesBeforeMasking(t *testing.T) {
	db := testutil.NewDB(t, "ai_tool_auth")
	lo := logf.New(logf.Opts{})
	m, err := New(Opts{Ctx: t.Context(), DB: db, Lo: &lo, I18n: testutil.NewI18n(t), EncryptionKey: testEncryptionKey})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	tool, err := m.CreateTool(models.Tool{
		Name: "get_order", Method: "GET", URL: "https://api.example.com/order",
		Auth: types.JSONText(`{"headers":[{"key":"Authorization","value":"original"}]}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	masked := tool.Auth
	for _, tc := range []struct {
		name    string
		auth    types.JSONText
		changed bool
	}{
		{"masked", masked, false},
		{"blank", types.JSONText(`{"headers":[{"key":"Authorization","value":""}]}`), false},
		{"replaced", types.JSONText(`{"headers":[{"key":"Authorization","value":"replacement"}]}`), true},
		{"masked after replacement", masked, false},
	} {
		tool.Auth = tc.auth
		saved, err := m.UpdateTool(tool.ID, tool, nil /** requiresApproval **/)
		if err != nil {
			t.Fatal(err)
		}
		if saved.AuthChanged != tc.changed {
			t.Errorf("%s: changed = %v, want %v", tc.name, saved.AuthChanged, tc.changed)
		}
		if string(saved.Before.Auth) != string(masked) || string(saved.After.Auth) != string(masked) {
			t.Errorf("%s: tool credentials were not masked", tc.name)
		}
	}
}

func TestPrepareToolAuthNewTool(t *testing.T) {
	m := newTestManager(t)
	raw, _ := json.Marshal(models.ToolAuth{Headers: []models.ToolAuthHeader{
		{Key: "Authorization", Value: "Bearer secret"},
		{Key: "X-Api-Key", Value: "apikey123"},
	}})

	stored, err := m.prepareToolAuth(types.JSONText(raw), nil)
	if err != nil {
		t.Fatalf("prepareToolAuth: %v", err)
	}
	auth := decodeToolAuth(t, stored)
	if len(auth.Headers) != 2 {
		t.Fatalf("expected 2 headers, got %d", len(auth.Headers))
	}
	for _, h := range auth.Headers {
		if !crypto.IsEncrypted(h.Value) {
			t.Fatalf("header %q value not encrypted: %q", h.Key, h.Value)
		}
		plain, err := crypto.Decrypt(h.Value, testEncryptionKey)
		if err != nil {
			t.Fatalf("decrypt %q: %v", h.Key, err)
		}
		if h.Key == "Authorization" && plain != "Bearer secret" {
			t.Fatalf("Authorization roundtrip mismatch: %q", plain)
		}
		if h.Key == "X-Api-Key" && plain != "apikey123" {
			t.Fatalf("X-Api-Key roundtrip mismatch: %q", plain)
		}
	}
}

func TestPrepareToolAuthEditKeepsDummyChangesOther(t *testing.T) {
	m := newTestManager(t)
	existingRaw, _ := json.Marshal(models.ToolAuth{Headers: []models.ToolAuthHeader{
		{Key: "Authorization", Value: "Bearer secret"},
		{Key: "X-Api-Key", Value: "apikey123"},
	}})
	existing, err := m.prepareToolAuth(types.JSONText(existingRaw), nil)
	if err != nil {
		t.Fatalf("prepareToolAuth (initial): %v", err)
	}

	dummy := strings.Repeat(stringutil.PasswordDummy, 10)
	incomingRaw, _ := json.Marshal(models.ToolAuth{Headers: []models.ToolAuthHeader{
		{Key: "Authorization", Value: dummy},
		{Key: "X-Api-Key", Value: "new-apikey"},
	}})

	updated, err := m.prepareToolAuth(types.JSONText(incomingRaw), existing)
	if err != nil {
		t.Fatalf("prepareToolAuth (update): %v", err)
	}
	auth := decodeToolAuth(t, updated)
	if len(auth.Headers) != 2 {
		t.Fatalf("expected 2 headers, got %d", len(auth.Headers))
	}
	for _, h := range auth.Headers {
		plain, err := crypto.Decrypt(h.Value, testEncryptionKey)
		if err != nil {
			t.Fatalf("decrypt %q: %v", h.Key, err)
		}
		switch h.Key {
		case "Authorization":
			if plain != "Bearer secret" {
				t.Fatalf("Authorization should be unchanged, got %q", plain)
			}
		case "X-Api-Key":
			if plain != "new-apikey" {
				t.Fatalf("X-Api-Key should be updated, got %q", plain)
			}
		default:
			t.Fatalf("unexpected header %q", h.Key)
		}
	}
}

func TestPrepareToolAuthEditRemovesHeader(t *testing.T) {
	m := newTestManager(t)
	existingRaw, _ := json.Marshal(models.ToolAuth{Headers: []models.ToolAuthHeader{
		{Key: "Authorization", Value: "Bearer secret"},
		{Key: "X-Api-Key", Value: "apikey123"},
	}})
	existing, err := m.prepareToolAuth(types.JSONText(existingRaw), nil)
	if err != nil {
		t.Fatalf("prepareToolAuth (initial): %v", err)
	}

	incomingRaw, _ := json.Marshal(models.ToolAuth{Headers: []models.ToolAuthHeader{
		{Key: "Authorization", Value: strings.Repeat(stringutil.PasswordDummy, 10)},
	}})

	updated, err := m.prepareToolAuth(types.JSONText(incomingRaw), existing)
	if err != nil {
		t.Fatalf("prepareToolAuth (remove): %v", err)
	}
	auth := decodeToolAuth(t, updated)
	if len(auth.Headers) != 1 || auth.Headers[0].Key != "Authorization" {
		t.Fatalf("expected only Authorization header to remain, got %+v", auth.Headers)
	}
}

func TestMaskToolAuthMasksAllHeaders(t *testing.T) {
	m := newTestManager(t)
	raw, _ := json.Marshal(models.ToolAuth{Headers: []models.ToolAuthHeader{
		{Key: "Authorization", Value: "Bearer secret"},
		{Key: "X-Api-Key", Value: "apikey123"},
	}})
	stored, err := m.prepareToolAuth(types.JSONText(raw), nil)
	if err != nil {
		t.Fatalf("prepareToolAuth: %v", err)
	}

	masked := maskToolAuth(stored)
	auth := decodeToolAuth(t, masked)
	if len(auth.Headers) != 2 {
		t.Fatalf("expected 2 headers, got %d", len(auth.Headers))
	}
	dummy := strings.Repeat(stringutil.PasswordDummy, 10)
	for _, h := range auth.Headers {
		if h.Value != dummy {
			t.Fatalf("header %q value not masked: %q", h.Key, h.Value)
		}
	}
}
