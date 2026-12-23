package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strings"
	"testing"
	"unicode/utf8"

	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/inbox/channel/livechat"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/abhinavxd/libredesk/internal/user"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/valyala/fasthttp"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/fastglue"
	"github.com/zerodha/logf"
)

func TestValidateAttributeValuePreservesUTF8(t *testing.T) {
	lo := logf.New(logf.Opts{})
	app := &App{lo: &lo}
	for _, char := range []string{"a", "é", "界", "😀"} {
		for padding := range len(char) {
			prefix := strings.Repeat("a", padding)
			value := prefix + strings.Repeat(char, 1001)
			want := prefix + strings.Repeat(char, (1000-padding)/len(char))
			got := validateAttributeValue("description", value, app).(string)
			if !utf8.ValidString(got) || got != want {
				t.Fatalf("padding %d: got %q, want %q", padding, got, want)
			}
		}
	}
}

func TestIsFormFieldValuePresent(t *testing.T) {
	tests := []struct {
		name  string
		field livechat.PreChatFormField
		value any
		want  bool
	}{
		{name: "text", field: livechat.PreChatFormField{Type: "text"}, value: "answer", want: true},
		{name: "blank text", field: livechat.PreChatFormField{Type: "text"}, value: "  "},
		{name: "wrong text type", field: livechat.PreChatFormField{Type: "text"}, value: []string{"answer"}},
		{name: "number", field: livechat.PreChatFormField{Type: "number"}, value: float64(0), want: true},
		{name: "invalid number", field: livechat.PreChatFormField{Type: "number"}, value: math.NaN()},
		{name: "checkbox", field: livechat.PreChatFormField{Type: "checkbox"}, value: false, want: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isFormFieldValuePresent(tc.field, tc.value); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestInitialChatConfigDisablesHandoffOnlyForm(t *testing.T) {
	var config livechat.Config
	config.PreChatForm.Enabled = true
	config.PreChatForm.HandoffOnly = true

	initial := resolveInitialChatConfig(config, true)
	if initial.PreChatForm.Enabled {
		t.Fatal("handoff-only form remained enabled for initial chat")
	}
	if !config.PreChatForm.Enabled {
		t.Fatal("input config was mutated")
	}
}

func TestInitialChatConfigUsesAudienceSetting(t *testing.T) {
	var config livechat.Config
	config.PreChatForm.Enabled = true
	showVisitors := true
	showUsers := false
	config.PreChatForm.Visitors = &livechat.AudiencePreChatFormConfig{Enabled: &showVisitors}
	config.PreChatForm.Users = &livechat.AudiencePreChatFormConfig{Enabled: &showUsers}

	if !resolveInitialChatConfig(config, true).PreChatForm.Enabled {
		t.Fatal("visitor pre-chat form was disabled")
	}
	if resolveInitialChatConfig(config, false).PreChatForm.Enabled {
		t.Fatal("user pre-chat form remained enabled")
	}
}

func TestHandoffOnlyAcceptsMissingFields(t *testing.T) {
	app := newValidatorTestApp(t)
	config := livechat.Config{PreChatForm: livechat.PreChatFormConfig{
		Enabled: true, HandoffOnly: true,
		Fields: []livechat.PreChatFormField{
			{Key: "name", Type: "text", Enabled: true, Required: true, IsDefault: true},
			{Key: "email", Type: "email", Enabled: true, Required: true, IsDefault: true},
			{Key: "phone", Type: "phone", Enabled: true, Required: true, IsDefault: true},
		},
	}}
	for _, kind := range []string{"visitor", "contact"} {
		conv := cmodels.Conversation{Contact: cmodels.ConversationContact{
			Type: kind, FirstName: "Known", Email: null.StringFrom("sam@example.com"),
		}}
		resolved := config.ResolveHandoffForm(conv, app.customAttribute.Get)
		data := map[string]any{"phone": "1234567890", "phone_country_code": "+91"}
		if err := validateRequiredFormFields(data, resolved, app); err != nil {
			t.Fatal(err)
		}
		data["name"], data["email"] = "Changed", "other@example.com"
		form, err := validateFormData(app, data, resolved)
		if err != nil || form.Name != "" || form.Email != "" || form.Phone != "1234567890" || form.PhoneCountryCode != "+91" {
			t.Fatalf("%s submitted form = %+v, %v", kind, form, err)
		}

		conv.Contact.PhoneNumber = null.StringFrom(form.Phone)
		conv.Contact.PhoneNumberCountryCode = null.StringFrom(form.PhoneCountryCode)
		if fields := config.ResolveHandoffForm(conv, app.customAttribute.Get).PreChatForm.Fields; len(fields) != 0 {
			t.Fatalf("%s should skip the form, got %+v", kind, fields)
		}
	}
}

func TestPendingHandoffAfterRequiredFieldAdded(t *testing.T) {
	app := newValidatorTestApp(t)
	conv := cmodels.Conversation{Contact: cmodels.ConversationContact{Type: "visitor"}}
	config := livechat.Config{PreChatForm: livechat.PreChatFormConfig{
		Enabled: true, HandoffOnly: true,
		Fields: []livechat.PreChatFormField{
			{Key: "phone", Type: "phone", Enabled: true, Required: true, IsDefault: true},
			{Key: "email", Type: "email", Enabled: true, Required: true, IsDefault: true},
		},
	}}
	data := map[string]any{"phone": "1234567890", "phone_country_code": "+91"}
	pending := resolvePendingHandoffForm(app, config, conv, []string{"phone"})
	if err := validateRequiredFormFields(data, pending, app); err != nil {
		t.Fatal(err)
	}
	if err := validateRequiredFormFields(nil /** formData **/, pending, app); err == nil {
		t.Fatal("missing requested phone was accepted")
	}
	for _, keys := range [][]string{nil, {"phone", "email"}} {
		current := resolvePendingHandoffForm(app, config, conv, keys)
		if err := validateRequiredFormFields(data, current, app); err == nil {
			t.Fatalf("missing email was accepted for prompt %v", keys)
		}
	}
	data["email"] = "unrequested@example.com"
	if form, err := validateFormData(app, data, pending); err != nil || form.Email != "" || form.Phone != data["phone"] {
		t.Fatalf("pending form = %+v, %v", form, err)
	}
}

func TestWidgetSessionAfterContactUpgrade(t *testing.T) {
	db := testutil.NewDB(t, "widget_session_upgrade")
	app := newValidatorTestApp(t)
	var err error
	app.user, err = user.New(app.i18n, user.Opts{DB: db, Lo: app.lo})
	if err != nil {
		t.Fatal(err)
	}
	app.redis = redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { app.redis.Close() })
	var id int
	if err := db.Get(&id, `INSERT INTO users (type, first_name, email) VALUES ('visitor', 'Sam', 'sam@example.com') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	inbox := imodels.Inbox{ID: 1, Secret: null.StringFrom("first-secret")}
	token, err := generateSessionToken(app, id, inbox, "" /** externalUserID **/, defaultSessionTTL)
	if err != nil {
		t.Fatal(err)
	}
	if upgraded, err := app.user.UpgradeVisitorToContact(id, "sam@example.com"); err != nil || !upgraded {
		t.Fatalf("expected visitor upgrade, got %v, %v", upgraded, err)
	}
	if _, err := loadSession(app, token, imodels.Inbox{ID: 2}, livechat.Config{}); err == nil {
		t.Fatal("session accepted in another inbox")
	}
	if contact, err := loadSession(app, token, inbox, livechat.Config{}); err != nil || contact.Type != "contact" {
		t.Fatalf("expected an upgraded contact session, got %v, %v", contact.Type, err)
	}
	newSecret := imodels.Inbox{ID: 1, Secret: null.StringFrom("second-secret")}
	if _, err := loadSession(app, token, newSecret, livechat.Config{}); err != nil {
		t.Fatalf("a changed secret ended a session that never used it: %v", err)
	}
	if _, err := app.user.SetExternalUserID(id, "customer"); err != nil {
		t.Fatal(err)
	}
	if _, err := loadSession(app, token, inbox, livechat.Config{}); err == nil {
		t.Fatal("visitor session inherited an external login")
	}

	signedIn, err := generateSessionToken(app, id, inbox, "customer", defaultSessionTTL)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := loadSession(app, signedIn, inbox, livechat.Config{}); err != nil {
		t.Fatalf("expected a signed-in session, got %v", err)
	}
	if _, err := loadSession(app, signedIn, newSecret, livechat.Config{}); err == nil {
		t.Fatal("session outlived a changed inbox secret")
	}

	var otherID int
	if err := db.Get(&otherID, `INSERT INTO users (type, first_name) VALUES ('contact', 'Alex') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	var claims Claims
	payload := fmt.Sprintf(`{"user_id":%d,"external_user_id":"customer","first_name":"Sam","email":"sam@example.com"}`, otherID)
	if err := json.Unmarshal([]byte(payload), &claims); err != nil {
		t.Fatal(err)
	}
	if got, err := resolveOrCreateExternalContact(app, claims); err != nil || got != id {
		t.Fatalf("expected external login to resolve contact %d, got %d, %v", id, got, err)
	}
}

func TestWidgetSessionStorageFailureIsVisible(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { client.Close() })
	var logs bytes.Buffer
	lo := logf.New(logf.Opts{Writer: &logs})
	app := &App{lo: &lo, redis: client}
	const token = "private-session-token"
	inbox := imodels.Inbox{ID: 1}
	if _, err := loadSession(app, token, inbox, livechat.Config{}); err == nil {
		t.Fatal("missing session accepted")
	}
	if logs.Len() != 0 {
		t.Fatal("expired session produced an application error")
	}
	server.SetError("storage unavailable")
	if _, err := loadSession(app, token, inbox, livechat.Config{}); err == nil {
		t.Fatal("storage failure ignored")
	}
	if !strings.Contains(logs.String(), "level=error") || strings.Contains(logs.String(), token) {
		t.Fatalf("storage failure logging is missing or exposes the session: %s", logs.String())
	}
}

func TestWidgetUploadDailyLimit(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	t.Cleanup(func() { client.Close() })
	lo := logf.New(logf.Opts{Writer: io.Discard})
	app := &App{lo: &lo, redis: client}
	const file = 20 << 20

	for i := range maxWidgetUploadBytes / file {
		if !allowWidgetUpload(t.Context(), app, "192.0.2.1", file) {
			t.Fatalf("upload %d refused below the limit", i+1)
		}
	}
	if allowWidgetUpload(t.Context(), app, "192.0.2.1", 1) {
		t.Fatal("upload accepted above the limit")
	}
	if !allowWidgetUpload(t.Context(), app, "192.0.2.2", file) {
		t.Fatal("another IP was refused")
	}
	server.FastForward(widgetUploadWindow)
	if !allowWidgetUpload(t.Context(), app, "192.0.2.1", file) {
		t.Fatal("upload refused after the window ended")
	}
	server.SetError("storage unavailable")
	if !allowWidgetUpload(t.Context(), app, "192.0.2.1", maxWidgetUploadBytes+1) {
		t.Fatal("upload refused while Redis is down")
	}
}

func TestRejectedChatCreatesNoVisitor(t *testing.T) {
	db := testutil.NewDB(t, "chat_rejected")
	app := newValidatorTestApp(t)
	var err error
	app.user, err = user.New(app.i18n, user.Opts{DB: db, Lo: app.lo})
	if err != nil {
		t.Fatal(err)
	}
	ctx := &fasthttp.RequestCtx{}
	ctx.SetUserValue(ctxWidgetInbox, imodels.Inbox{ID: 1})
	ctx.SetUserValue(ctxWidgetConfig, livechat.Config{})
	ctx.Request.Header.SetContentType("application/json")
	ctx.Request.SetBodyString(`{"message":"Hello","form_data":{"name":"Sam","email":"sam@example.com"}}`)
	if err := handleChatInit(&fastglue.Request{RequestCtx: ctx, Context: app}); err != nil {
		t.Fatal(err)
	}
	if ctx.Response.StatusCode() != fasthttp.StatusBadRequest {
		t.Fatalf("status = %d, want 400", ctx.Response.StatusCode())
	}
	var visitors int
	if err := db.Get(&visitors, `SELECT COUNT(*) FROM users WHERE type = 'visitor'`); err != nil || visitors != 0 {
		t.Fatalf("a rejected chat created %d visitors, %v", visitors, err)
	}
}

func TestNormalizeChatSubject(t *testing.T) {
	ascii := strings.Repeat("a", maxChatSubjectLength)
	cyrillic := strings.Repeat("ж", maxChatSubjectLength)
	emoji := strings.Repeat("😀", maxChatSubjectLength)

	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty stays empty", "", ""},
		{"whitespace only", " \t\n\r ", ""},
		{"whitespace collapsed and trimmed", "  Login \t fails\n after  update  ", "Login fails after update"},
		{"ascii at the limit", ascii, ascii},
		{"ascii over the limit", ascii + "extra", ascii},
		{"cyrillic at the limit", cyrillic, cyrillic},
		{"cyrillic over the limit", cyrillic + "ж", cyrillic},
		{"emoji over the limit", emoji + "😀", emoji},
		{"mixed character widths", strings.Repeat("aé界😀", 100), strings.Repeat("aé界😀", 63) + "aé界"},
		{"normalize before truncating", strings.Repeat(" \t\n", 300) + ascii + "extra", ascii},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := normalizeChatSubject(tt.in)
			if !utf8.ValidString(got) || got != tt.want {
				t.Fatalf("normalizeChatSubject(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
