package aiagent

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/aiagent/models"
	"github.com/abhinavxd/libredesk/internal/attachment"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

const testEncryptionKey = "0123456789abcdef0123456789abcdef"

func newBotTestManager(t *testing.T) *Manager {
	t.Helper()
	db := testutil.NewDB(t, "aiagent_bots")
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	m, err := New(Opts{DB: db, Lo: &lo, I18n: testutil.NewI18n(t), EncryptionKey: testEncryptionKey, BotTimeout: 2 * time.Second}, nil, nil, nil, nil, nil, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func noBotRetryWait(t *testing.T) {
	old := botRetryDelays
	botRetryDelays = []time.Duration{time.Millisecond, time.Millisecond}
	t.Cleanup(func() { botRetryDelays = old })
}

func TestCreatingABotGivesItASecretAndAToken(t *testing.T) {
	m := newBotTestManager(t)
	bot, err := m.CreateAssistant(models.Assistant{Name: "Menu bot", Kind: models.KindWebhook, WebhookURL: "https://bots.example.com/hook", Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if bot.Kind != models.KindWebhook || bot.WebhookURL != "https://bots.example.com/hook" {
		t.Fatalf("got %+v", bot)
	}
	if !strings.HasPrefix(bot.WebhookSecret, "whsec_") || !strings.HasPrefix(bot.BotToken, "ldbot_") {
		t.Fatalf("secret %q token %q", bot.WebhookSecret, bot.BotToken)
	}
	var stored string
	if err := m.db.Get(&stored, `SELECT token FROM ai_assistant_webhooks WHERE assistant_id = $1`, bot.ID); err != nil || strings.Contains(stored, bot.BotToken) {
		t.Fatalf("token stored in clear: %q %v", stored, err)
	}

	found, err := m.botByToken(bot.BotToken)
	if err != nil || found.ID != bot.ID {
		t.Fatalf("token lookup: %+v %v", found, err)
	}
	if _, err := m.botByToken("ldbot_wrong"); err == nil {
		t.Fatal("a wrong token was accepted")
	}

	// Saving without a secret keeps both; asking for a new token replaces only the token.
	firstSecret := bot.WebhookSecret
	bot.WebhookSecret = ""
	bot.WebhookURL = "https://bots.example.com/v2"
	same, err := m.UpdateAssistant(bot.ID, bot)
	if err != nil {
		t.Fatal(err)
	}
	if same.WebhookSecret != firstSecret || same.BotToken != bot.BotToken || same.WebhookURL != "https://bots.example.com/v2" {
		t.Fatalf("update changed credentials: %+v", same)
	}
	same.RegenerateToken = true
	same.WebhookSecret = "my-own-secret"
	rotated, err := m.UpdateAssistant(bot.ID, same)
	if err != nil {
		t.Fatal(err)
	}
	if rotated.BotToken == bot.BotToken || rotated.WebhookSecret != "my-own-secret" {
		t.Fatalf("rotation: %+v", rotated)
	}
	if _, err := m.botByToken(bot.BotToken); err == nil {
		t.Fatal("the old token still works")
	}

	// A disabled bot cannot act.
	rotated.Enabled = false
	if _, err := m.UpdateAssistant(bot.ID, rotated); err != nil {
		t.Fatal(err)
	}
	if _, err := m.botByToken(rotated.BotToken); err == nil {
		t.Fatal("a disabled bot's token was accepted")
	}

	// Turning it into a language-model assistant drops the webhook.
	rotated.Kind = models.KindLLM
	llm, err := m.UpdateAssistant(bot.ID, rotated)
	if err != nil {
		t.Fatal(err)
	}
	if llm.Kind != models.KindLLM || llm.WebhookURL != "" || llm.BotToken != "" {
		t.Fatalf("got %+v", llm)
	}
}

func TestABotNeedsAValidURL(t *testing.T) {
	m := newBotTestManager(t)
	for _, u := range []string{"", "ftp://example.com", "https://", "not a url", "https://example.com/" + strings.Repeat("a", 2048)} {
		_, err := m.CreateAssistant(models.Assistant{Name: "Bot", Kind: models.KindWebhook, WebhookURL: u})
		if err == nil {
			t.Errorf("url %q was accepted", u)
		}
	}
	if _, err := m.CreateAssistant(models.Assistant{Name: "Bot", Kind: "robot"}); err == nil {
		t.Error("an unknown kind was accepted")
	}
}

func TestCallBotSignsRetriesAndReturnsTheAnswer(t *testing.T) {
	noBotRetryWait(t)
	m := newBotTestManager(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if r.Header.Get("X-Libredesk-Signature") != signBotPayload(body, "s3cret") || r.Header.Get("X-Libredesk-Event") != botEventIncoming {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`{"reply":"Hi!","action":"handoff"}`))
	}))
	defer srv.Close()

	out, err := m.callBot(context.Background(), models.Assistant{WebhookURL: srv.URL}, "s3cret", "d1", []byte(`{"event":"message.incoming"}`))
	if err != nil {
		t.Fatal(err)
	}
	var action models.BotAction
	if err := json.Unmarshal(out, &action); err != nil || action.Reply != "Hi!" || action.Action != models.BotActionHandoff {
		t.Fatalf("got %s %v", out, err)
	}
	if calls.Load() != 2 {
		t.Fatalf("%d calls", calls.Load())
	}
}

func TestCallBotGivesUp(t *testing.T) {
	noBotRetryWait(t)
	m := newBotTestManager(t)
	for _, tc := range []struct {
		status int
		calls  int32
	}{{http.StatusInternalServerError, 3}, {http.StatusNotFound, 1}, {http.StatusFound, 1}} {
		var calls atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls.Add(1)
			if tc.status == http.StatusFound {
				http.Redirect(w, r, "http://169.254.169.254/", tc.status)
				return
			}
			w.WriteHeader(tc.status)
		}))
		_, err := m.callBot(context.Background(), models.Assistant{WebhookURL: srv.URL}, "s", "d", []byte(`{}`))
		srv.Close()
		if err == nil || calls.Load() != tc.calls {
			t.Errorf("status %d: err %v after %d calls, want %d", tc.status, err, calls.Load(), tc.calls)
		}
	}

	// A bot that does not answer in time counts as a failure.
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(time.Second):
		}
	}))
	defer slow.Close()
	m.botClient.Timeout = 50 * time.Millisecond
	if _, err := m.callBot(context.Background(), models.Assistant{WebhookURL: slow.URL}, "s", "d", []byte(`{}`)); err == nil {
		t.Error("a slow bot did not fail")
	}
}

func TestBotPayloadLabelsSendersAndSkipsPrivateNotes(t *testing.T) {
	m := &Manager{}
	conv := cmodels.Conversation{UUID: "c-1", ContactID: 7, InboxChannel: "livechat", Status: null.StringFrom("Open")}
	conv.Contact.ID = 7
	conv.Contact.FirstName = "Ana"
	conv.Contact.Email = null.StringFrom("ana@example.com")
	msgs := []cmodels.Message{
		{UUID: "m1", SenderID: 7, SenderType: cmodels.SenderTypeContact, Content: "<p>Hello</p>", TextContent: "Hello", Type: cmodels.MessageIncoming},
		{UUID: "m2", SenderID: 3, SenderType: "agent", Content: "<p>Note</p>", TextContent: "Note", Private: true, Type: cmodels.MessageOutgoing},
		{UUID: "m3", SenderID: 9, SenderType: "agent", Content: "<p>Menu</p>", TextContent: "Menu", Type: cmodels.MessageOutgoing, Meta: json.RawMessage(`{"ai_assistant_id": 1}`)},
		{UUID: "m4", SenderID: 8, SenderType: cmodels.SenderTypeContact, Content: "<p>Me too</p>", TextContent: "Me too", Type: cmodels.MessageIncoming},
		{UUID: "m5", SenderID: 7, SenderType: cmodels.SenderTypeContact, Content: "<p>2</p>", TextContent: "2", Type: cmodels.MessageIncoming,
			Attachments: attachment.Attachments{{Name: "a.png", ContentType: "image/png", Size: 10, URL: "/uploads/a.png"}}},
	}
	p := m.botPayload(conv, models.Assistant{ID: 1, Name: "Bot"}, msgs, &msgs[4])
	var senders []string
	for _, msg := range p.Messages {
		senders = append(senders, msg.UUID+":"+msg.Sender)
	}
	if got := strings.Join(senders, ","); got != "m1:contact,m3:bot,m4:participant,m5:contact" {
		t.Fatalf("senders %s", got)
	}
	if p.Message.UUID != "m5" || p.Message.Text != "2" || len(p.Message.Attachments) != 1 || p.Contact.Email != "ana@example.com" || p.Conversation.Status != "Open" {
		t.Fatalf("payload %+v", p)
	}
}

func TestApplyBotActionRejectsUnknownActions(t *testing.T) {
	m := &Manager{i18n: testutil.NewI18n(t)}
	err := m.applyBotAction(cmodels.Conversation{}, models.Assistant{}, models.BotAction{Action: "delete"})
	if e, ok := err.(envelope.Error); !ok || e.ErrorType != envelope.InputError {
		t.Fatalf("got %v", err)
	}
	err = m.applyBotAction(cmodels.Conversation{}, models.Assistant{}, models.BotAction{Reply: strings.Repeat("x", maxBotReply+1)})
	if e, ok := err.(envelope.Error); !ok || e.ErrorType != envelope.InputError {
		t.Fatalf("got %v", err)
	}
}
