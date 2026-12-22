package conversation

import (
	"slices"
	"testing"

	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/abhinavxd/libredesk/internal/user"
	wmodels "github.com/abhinavxd/libredesk/internal/webhook/models"
	"github.com/abhinavxd/libredesk/internal/ws"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

func TestSubmitHandoffForm(t *testing.T) {
	db := testutil.NewDB(t, "handoff_form_pending")
	var contactID, assistantID, inboxID, conversationID int
	if err := db.Get(&contactID, `INSERT INTO users (type, email, first_name, last_name) VALUES ('visitor', 'customer@example.com', 'Customer', '') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&assistantID, `INSERT INTO users (type, first_name) VALUES ('ai_assistant', 'Assistant') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&inboxID, `INSERT INTO inboxes (name, channel) VALUES ('Chat', 'livechat') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&conversationID, `INSERT INTO conversations (contact_id, inbox_id, assigned_user_id, status_id) VALUES ($1, $2, $3, (SELECT id FROM conversation_statuses LIMIT 1)) RETURNING id`, contactID, inboxID, assistantID); err != nil {
		t.Fatal(err)
	}
	insertMessage := func(meta string) string {
		var uuid string
		if err := db.Get(&uuid, `INSERT INTO conversation_messages (type, status, conversation_id, sender_id, sender_type, content, meta) VALUES ('outgoing', 'sent', $1, $2, 'agent', 'Please fill the form', $3) RETURNING uuid`, conversationID, assistantID, meta); err != nil {
			t.Fatal(err)
		}
		return uuid
	}

	lo := logf.New(logf.Opts{})
	lang := testutil.NewI18n(t)
	webhooks := &webhookRecorder{}
	users, err := user.New(lang, user.Opts{DB: db, Lo: &lo, Webhook: webhooks})
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{lo: &lo, i18n: lang, userStore: users, webhookStore: webhooks, wsHub: ws.NewHub(&lo, nil /** userStore **/)}
	if err := dbutil.ScanSQLFile("queries.sql", &m.q, db, efs); err != nil {
		t.Fatal(err)
	}

	conv := models.Conversation{ID: conversationID, ContactID: contactID, AssignedUserID: null.IntFrom(assistantID)}
	conv.Contact.Type = "visitor"
	pending := insertMessage(`{"handoff_form_pending": true, "ai_assistant_id": 7, "handoff_form_fields": ["email"]}`)
	prompt, err := m.GetPendingHandoffPrompt(conv)
	if err != nil || !slices.Equal(prompt.Fields, []string{"email"}) {
		t.Fatalf("pending prompt = %+v, %v", prompt, err)
	}
	form := models.ChatForm{HandoffPromptID: prompt.ID, Email: "sam@example.com", ContactAttributes: map[string]any{"plan": "pro"}, ConversationAttributes: map[string]any{"topic": "billing"}}
	if err := m.SubmitHandoffForm(conv, form); err != nil {
		t.Fatal(err)
	}
	sent := webhooks.take()
	if len(sent) != 3 || sent[0].event != wmodels.EventContactUpdated || sent[1].event != wmodels.EventContactAttributesChanged || sent[2].event != wmodels.EventConversationAttributesChanged {
		t.Fatalf("webhooks = %+v, want contact.updated, contact.attributes_changed and conversation.attributes_changed", sent)
	}
	var flag, savedAssistant string
	if err := db.QueryRow(`SELECT meta->>'handoff_form_pending', meta->>'ai_assistant_id' FROM conversation_messages WHERE uuid = $1`, pending).Scan(&flag, &savedAssistant); err != nil {
		t.Fatal(err)
	}
	if flag != "false" || savedAssistant != "7" {
		t.Fatalf("unexpected metadata after submission: %q, %q", flag, savedAssistant)
	}

	form.Email = "changed@example.com"
	reject := func() {
		t.Helper()
		err := m.SubmitHandoffForm(conv, form)
		if e, ok := err.(envelope.Error); !ok || e.ErrorType != envelope.ConflictError {
			t.Fatalf("expected a form conflict, got %v", err)
		}
	}
	reject()
	insertMessage(`{}`)
	reject()
	insertMessage(`{"handoff_form_pending": true}`)
	reject()
	legacy, err := m.GetPendingHandoffPrompt(conv)
	if err != nil || legacy.Fields != nil {
		t.Fatalf("legacy prompt = %+v, %v", legacy, err)
	}
	form.HandoffPromptID = legacy.ID
	db.MustExec(`UPDATE users SET type = 'contact' WHERE id = $1`, contactID)
	reject()

	conv.Contact.Type = "contact"
	if err := m.SubmitHandoffForm(conv, form); err != nil {
		t.Fatal(err)
	}
	if sent := webhooks.take(); len(sent) != 0 {
		t.Fatalf("a form that changed nothing sent %+v", sent)
	}
	var email string
	if err := db.Get(&email, `SELECT email FROM users WHERE id = $1`, contactID); err != nil {
		t.Fatal(err)
	}
	if email != "sam@example.com" {
		t.Fatalf("handoff changed the saved email to %q", email)
	}
}
