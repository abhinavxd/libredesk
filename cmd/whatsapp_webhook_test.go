package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/conversation"
	"github.com/abhinavxd/libredesk/internal/inbox"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/abhinavxd/libredesk/internal/user"
	wmodels "github.com/abhinavxd/libredesk/internal/webhook/models"
	"github.com/abhinavxd/libredesk/internal/whatsapp"
	"github.com/abhinavxd/libredesk/internal/ws"
	"github.com/alicebob/miniredis/v2"
	"github.com/jmoiron/sqlx"
	"github.com/knadh/go-i18n"
	"github.com/redis/go-redis/v9"
	"github.com/zerodha/logf"
)

type noWebhooks struct{}

func (noWebhooks) HasSubscribers(wmodels.WebhookEvent) bool { return false }

func (noWebhooks) TriggerEvent(wmodels.WebhookEvent, any) {}

func (noWebhooks) TriggerWebhook(int, wmodels.WebhookEvent, any) {}

func TestIngestWhatsAppMessageBlockedContact(t *testing.T) {
	app, db := newWhatsAppIngestApp(t)

	var downloads atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downloads.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(server.Close)
	app.whatsappClient = whatsapp.New(app.lo)
	app.whatsappClient.SetBaseURL(server.URL)

	var inboxID int
	if err := db.Get(&inboxID, `INSERT INTO inboxes (channel, name, "from", config, reopen_window_hours)
		VALUES ('whatsapp', 'Blocking test', '', '{"phone_number_id":"PN-BLOCKING"}', 24) RETURNING id`); err != nil {
		t.Fatal(err)
	}

	for i, category := range []string{"none", "open", "resolved", "duplicate"} {
		t.Run(category, func(t *testing.T) {
			var contactID int
			if err := db.Get(&contactID, `INSERT INTO users (type, first_name, last_name, enabled)
				VALUES ('contact', 'Customer', '', false) RETURNING id`); err != nil {
				t.Fatal(err)
			}
			from := fmt.Sprintf("155500001%02d", i)
			if _, err := app.user.LinkChannelIdentity(contactID, "whatsapp", from); err != nil {
				t.Fatal(err)
			}
			if category != "none" {
				statusCategory := category
				if category == "duplicate" {
					statusCategory = "open"
				}
				var conversationID int
				if err := db.Get(&conversationID, `INSERT INTO conversations (contact_id, inbox_id, status_id, resolved_at, last_inbound_at)
					VALUES ($1, $2, (SELECT id FROM conversation_statuses WHERE category = $3 LIMIT 1), NOW(), NOW() - INTERVAL '2 days')
					RETURNING id`, contactID, inboxID, statusCategory); err != nil {
					t.Fatal(err)
				}
				if category == "duplicate" {
					if _, err := db.Exec(`INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, content, text_content, content_type, source_id)
						VALUES ($1, $2, 'contact', 'incoming', 'received', 'Hello', 'Hello', 'text', $3)`, conversationID, contactID, "wamid.blocked."+from+"text"); err != nil {
						t.Fatal(err)
					}
				}
			}
			snapshot := func() string {
				t.Helper()
				var state string
				if err := db.Get(&state, `SELECT COALESCE(jsonb_agg(jsonb_build_object(
					'id', id, 'status_id', status_id, 'last_inbound_at', last_inbound_at)), '[]'::jsonb)
					FROM conversations WHERE contact_id = $1`, contactID); err != nil {
					t.Fatal(err)
				}
				return state
			}
			before := snapshot()
			for _, typ := range []string{"text", "image", "unsupported"} {
				msg := whatsapp.ParsedMessage{ID: "wamid.blocked." + from + typ, From: from, Type: typ, Text: "Hello", Timestamp: time.Now()}
				if typ == "image" {
					msg.MediaID = "blocked-media"
				}
				for range 2 {
					if err := ingestWhatsAppMessage(t.Context(), app, inboxID, msg); err != nil {
						t.Fatalf("blocked delivery must be acknowledged: %v", err)
					}
				}
			}
			if after := snapshot(); after != before {
				t.Fatalf("blocked messages changed conversations: before %s, after %s", before, after)
			}
			var count int
			if err := db.Get(&count, `SELECT COUNT(*) FROM conversation_messages WHERE sender_id = $1`, contactID); err != nil {
				t.Fatal(err)
			}
			wantCount := 0
			if category == "duplicate" {
				wantCount = 1
			}
			if count != wantCount || downloads.Load() != 0 {
				t.Fatalf("blocked delivery produced %d messages and %d downloads", count, downloads.Load())
			}

			if _, err := db.Exec(`UPDATE users SET enabled = true WHERE id = $1`, contactID); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			msg := whatsapp.ParsedMessage{ID: "wamid.unblocked." + from, From: from, Type: "text", Text: "Hello", Timestamp: time.Now()}
			if err := ingestWhatsAppMessage(ctx, app, inboxID, msg); !errors.Is(err, context.Canceled) {
				t.Fatalf("unblocked contact did not resume ingestion: %v", err)
			}
		})
	}
}

func TestIngestWhatsAppMessageBSUIDContact(t *testing.T) {
	app, db := newWhatsAppIngestApp(t)

	var inboxID int
	if err := db.Get(&inboxID, `INSERT INTO inboxes (channel, name, "from", config)
		VALUES ('whatsapp', 'BSUID test', '', '{"phone_number_id":"PN-BSUID","waba_id":"WABA-A"}') RETURNING id`); err != nil {
		t.Fatal(err)
	}

	// Cancellation stops ingestion after contact matching.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	ingest := func(id, from, fromUserID string) {
		t.Helper()
		msg := whatsapp.ParsedMessage{ID: id, From: from, FromUserID: fromUserID, Type: "text", Text: "Hello", ContactName: "Jane Doe", Timestamp: time.Now()}
		if err := ingestWhatsAppMessage(ctx, app, inboxID, msg); !errors.Is(err, context.Canceled) {
			t.Fatalf("ingesting %s: %v", id, err)
		}
	}
	contactFor := func(identifier string) int {
		t.Helper()
		id, err := app.user.GetContactIDByChannelIdentity("whatsapp", identifier)
		if err != nil {
			t.Fatalf("no contact for %s: %v", identifier, err)
		}
		return id
	}
	phoneOf := func(contactID int) string {
		t.Helper()
		var phone string
		if err := db.Get(&phone, `SELECT COALESCE(phone_number, '') FROM users WHERE id = $1`, contactID); err != nil {
			t.Fatal(err)
		}
		return phone
	}

	ingest("wamid.bsuid.1", "", "CO.100")
	contactID := contactFor("CO.100")
	if phone := phoneOf(contactID); phone != "" {
		t.Fatalf("a BSUID must not be stored as a phone number, got %q", phone)
	}

	ingest("wamid.bsuid.2", "573001112233", "CO.100")
	if got := contactFor("573001112233"); got != contactID {
		t.Fatalf("phone linked to contact %d, want %d", got, contactID)
	}
	if phone := phoneOf(contactID); phone != "573001112233" {
		t.Fatalf("expected the shared phone number to be stored, got %q", phone)
	}

	if to, err := app.user.GetChannelRecipient(contactID, inbox.ChannelWhatsApp, "WABA-A"); err != nil || to != "573001112233" {
		t.Fatalf("outbound identity = %q, %v, want the shared phone number", to, err)
	}

	// Meta can report a number change without disclosing the new number.
	sys := whatsapp.ParsedMessage{ID: "wamid.bsuid.sys", Type: "system", WABAID: "WABA-A", SystemType: "user_changed_user_id", SystemPreviousUserID: "CO.100", SystemNewUserID: "CO.200"}
	if err := ingestWhatsAppMessage(t.Context(), app, inboxID, sys); err != nil {
		t.Fatalf("applying user id change: %v", err)
	}
	if to, err := app.user.GetChannelRecipient(contactID, inbox.ChannelWhatsApp, "WABA-A"); err != nil || to != "CO.200" {
		t.Fatalf("outbound identity = %q, %v, want the new BSUID", to, err)
	}
	if phone := phoneOf(contactID); phone != "573001112233" {
		t.Fatalf("private change altered the saved profile phone to %q", phone)
	}
	for _, retired := range []string{"573001112233", "CO.100"} {
		if _, err := app.user.GetContactIDByChannelIdentity("whatsapp", retired); err == nil {
			t.Fatalf("%s still resolves after the private number change", retired)
		}
	}

	ingest("wamid.bsuid.3", "573001112244", "CO.200")
	if err := ingestWhatsAppMessage(t.Context(), app, inboxID, sys); err != nil {
		t.Fatal(err)
	}
	if got := contactFor("573001112244"); got != contactID {
		t.Fatalf("replayed change removed the newly shared number from contact %d", contactID)
	}

	// A message can reveal the new number before the change notice arrives.
	ingest("wamid.bsuid.4", "573009998877", "CO.200")
	if got, err := app.user.GetChannelRecipient(contactID, inbox.ChannelWhatsApp, "WABA-A"); err != nil || got != "573009998877" {
		t.Fatalf("recipient before the change notice = %q, %v", got, err)
	}
	numChange := whatsapp.ParsedMessage{ID: "wamid.bsuid.num", Type: "system", WABAID: "WABA-A", SystemType: "user_changed_number",
		From: "573001112244", SystemNewWAID: "573009998877", SystemPreviousUserID: "CO.200", SystemNewUserID: "CO.300", Timestamp: time.Now()}
	results := make(chan error, 2)
	for range cap(results) {
		go func() { results <- ingestWhatsAppMessage(t.Context(), app, inboxID, numChange) }()
	}
	for range cap(results) {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	if phone := phoneOf(contactID); phone != "573001112233" {
		t.Fatalf("profile phone after number change = %q", phone)
	}
	for _, identifier := range []string{"573009998877", "CO.300"} {
		if got := contactFor(identifier); got != contactID {
			t.Fatalf("%s linked to contact %d, want %d", identifier, got, contactID)
		}
	}
	for _, retired := range []string{"573001112244", "CO.200"} {
		if _, err := app.user.GetContactIDByChannelIdentity("whatsapp", retired); err == nil {
			t.Fatalf("%s still resolves after the number change", retired)
		}
	}

	for _, tc := range []struct {
		name, oldPhone, newPhone      string
		oldID, newID, claimedID, want string
	}{
		{"phone taken", "573007770000", "573007770001", "", "CO.801", "", "CO.801"},
		{"both taken", "573007770010", "573007770011", "CO.810", "CO.811", "CO.811", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ingest("wamid.old", tc.oldPhone, tc.oldID)
			ingest("wamid.new", tc.newPhone, tc.claimedID)
			owner, other := contactFor(tc.oldPhone), contactFor(tc.newPhone)
			change := whatsapp.ParsedMessage{SystemType: "user_changed_number", WABAID: "WABA-A",
				From: tc.oldPhone, SystemNewWAID: tc.newPhone, SystemPreviousUserID: tc.oldID, SystemNewUserID: tc.newID}
			if err := applyWhatsAppSystemEvent(app, change); err != nil {
				t.Fatal(err)
			}
			if contactFor(tc.newPhone) != other || (tc.claimedID != "" && contactFor(tc.claimedID) != other) {
				t.Fatal("moved another contact's identifiers")
			}
			if got := phoneOf(owner); got != tc.oldPhone {
				t.Fatalf("conflicting change altered the saved profile phone to %q", got)
			}
			if to, err := app.user.GetChannelRecipient(owner, inbox.ChannelWhatsApp, "WABA-A"); err != nil || to != tc.want {
				t.Fatalf("recipient = %q, %v, want %q", to, err, tc.want)
			}
		})
	}
}

func TestWhatsAppUsernameMetadata(t *testing.T) {
	app, db := newWhatsAppIngestApp(t)
	_, contactID, conversationID := newWhatsAppTestConversation(t, db)
	db.MustExec(`UPDATE users SET meta = '{"other":"kept"}' WHERE id = $1`, contactID)
	if err := app.user.UpdateChannelUsername(contactID, inbox.ChannelWhatsApp, "alice", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := app.user.SaveCustomAttributes(contactID, map[string]any{"plan": "basic"}, true /** replace **/); err != nil {
		t.Fatal(err)
	}
	contact, err := app.user.GetContactOrVisitor(contactID, "" /** email **/)
	if err != nil {
		t.Fatal(err)
	}
	conv, err := app.conversation.GetConversation(conversationID, "" /** uuid **/, "" /** refNum **/)
	if err != nil {
		t.Fatal(err)
	}
	for source, raw := range map[string]json.RawMessage{"contact": contact.Meta, "conversation": conv.Contact.Meta} {
		meta := contactMetadata(t, raw)
		if meta["other"] != "kept" || meta["whatsapp_username"] != "alice" || meta["whatsapp_username_seen_at"] == nil {
			t.Errorf("%s returned incomplete contact metadata: %s", source, raw)
		}
	}
}

func TestWhatsAppReceiptAndParentIDChange(t *testing.T) {
	app, db := newWhatsAppIngestApp(t)
	inboxID, contactID, conversationID := newWhatsAppTestConversation(t, db)
	if _, err := db.Exec(`INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, source_id)
		VALUES ($1, $2, 'agent', 'outgoing', 'sent', 'wamid.receipt')`, conversationID, contactID); err != nil {
		t.Fatal(err)
	}
	receipt := whatsapp.ParsedStatus{MessageID: "wamid.receipt", Status: "delivered", WABAID: "A", PhoneNumberID: "PN-A",
		RecipientUserID: "US.1", RecipientParentUserID: "US.ENT.1", Timestamp: time.Unix(1700000000, 0)}
	for range 2 {
		if err := applyWhatsAppReceipt(app, receipt); err != nil {
			t.Fatal(err)
		}
	}
	wrong := receipt
	wrong.WABAID = "B"
	if err := applyWhatsAppReceipt(app, wrong); !errors.Is(err, conversation.ErrMessageNotFound) {
		t.Fatalf("receipt from another account: %v", err)
	}
	if got, err := app.user.GetChannelRecipient(contactID, inbox.ChannelWhatsApp, "B"); err != nil || got != "" {
		t.Fatalf("another account can use the recipient: %q, %v", got, err)
	}
	for _, id := range []string{"US.1", "US.ENT.1"} {
		if owner, err := app.user.GetContactIDByChannelIdentity("whatsapp", id); err != nil || owner != contactID {
			t.Fatalf("receipt linked %s to %d, %v", id, owner, err)
		}
	}
	payload, err := whatsapp.ParsePayload([]byte(`{"entry":[{"id":"A","changes":[{"field":"messages","value":{
		"metadata":{"phone_number_id":"PN-A"},
		"contacts":[{"parent_user_id":"US.ENT.2","profile":{"username":"@alice"}}],
		"messages":[
			{"type":"text","id":"wamid.reply","from_parent_user_id":"US.ENT.2","timestamp":"1700000002","text":{"body":"Hi"}},
			{"type":"system","id":"wamid.change","timestamp":"1700000001","system":{"type":"user_changed_user_id",
				"previous_parent_user_id":"US.ENT.1","parent_user_id":"US.ENT.2","previous_user_id":"US.1","user_id":"US.2"}}
		]}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := processWhatsAppPayload(ctx, app, inboxID, payload); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation after resolving contact, got %v", err)
	}
	receipt.Status, receipt.Timestamp = "read", time.Now()
	if err := applyWhatsAppReceipt(app, receipt); err != nil {
		t.Fatal(err)
	}
	contact, err := app.user.GetContactOrVisitor(contactID, "" /** email **/)
	if err != nil || contactMetadata(t, contact.Meta)["whatsapp_username"] != "alice" || contact.PhoneNumber.String != "5552223333" {
		t.Fatalf("profile metadata %s, phone %q, %v", contact.Meta, contact.PhoneNumber.String, err)
	}
	for _, id := range []string{"US.1", "US.ENT.1"} {
		if _, err := app.user.GetContactIDByChannelIdentity("whatsapp", id); err == nil {
			t.Fatalf("late receipt restored %s", id)
		}
	}
	for _, id := range []string{"US.2", "US.ENT.2"} {
		if owner, err := app.user.GetContactIDByChannelIdentity("whatsapp", id); err != nil || owner != contactID {
			t.Fatalf("rotation linked %s to %d, %v", id, owner, err)
		}
	}

	// Repeating the current username must advance its timestamp so older names cannot replace it.
	for _, update := range []struct {
		name string
		at   int64
	}{{"alice", 1700000004}, {"older", 1700000003}} {
		msg := whatsapp.ParsedMessage{FromUserID: "US.2", ContactUsername: update.name, Timestamp: time.Unix(update.at, 0)}
		if _, err := upsertWhatsAppContact(app, inboxID, msg, whatsAppSenderIdentities(msg), "A"); err != nil {
			t.Fatal(err)
		}
	}
	contact, err = app.user.GetContactOrVisitor(contactID, "" /** email **/)
	if err != nil || contactMetadata(t, contact.Meta)["whatsapp_username"] != "alice" {
		t.Fatalf("profile metadata after delayed message: %s, %v", contact.Meta, err)
	}

	// The first message can reveal a new parent ID before the change notice arrives.
	early := whatsapp.ParsedMessage{FromParentUserID: "US.ENT.3", Timestamp: time.Now()}
	earlyID, err := upsertWhatsAppContact(app, inboxID, early, whatsAppSenderIdentities(early), "A")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := app.user.GetChannelRecipient(earlyID, inbox.ChannelWhatsApp, "A"); err != nil || got != early.FromParentUserID {
		t.Fatalf("parent-only recipient: %q, %v", got, err)
	}
	change := whatsapp.ParsedMessage{SystemType: "user_changed_user_id", WABAID: "A", Timestamp: receipt.Timestamp.Add(-time.Hour),
		SystemPreviousParentUserID: "US.ENT.OLD", SystemNewParentUserID: early.FromParentUserID, SystemNewUserID: "US.3"}
	if err := applyWhatsAppSystemEvent(app, change); err != nil {
		t.Fatal(err)
	}
	if id, err := app.user.GetContactIDByChannelIdentity("whatsapp", "US.3"); err != nil || id != earlyID {
		t.Fatalf("early parent linked to %d, %v, want %d", id, err, earlyID)
	}

	if got, err := app.user.ResolveHistoricalSender(inbox.ChannelWhatsApp, []string{change.SystemPreviousParentUserID}, change.Timestamp.Add(-time.Minute), "" /** phone **/); err != nil || got != earlyID {
		t.Fatalf("late message from the previous parent ID resolved to %d, %v, want %d", got, err, earlyID)
	}

	// An open conversation takes priority over a phone match on another contact.
	phone := whatsapp.ParsedMessage{From: "15554445555"}
	other, err := upsertWhatsAppContact(app, inboxID, phone, whatsAppSenderIdentities(phone), "A")
	if err != nil || other == contactID {
		t.Fatalf("creating separate phone contact: %d, %v", other, err)
	}
	phone.FromParentUserID = "US.ENT.2"
	if id, err := upsertWhatsAppContact(app, inboxID, phone, whatsAppSenderIdentities(phone), "A"); err != nil || id != contactID {
		t.Fatalf("lost the existing conversation: %d, %v", id, err)
	}
	if _, err := db.Exec(`INSERT INTO conversations (contact_id, inbox_id, status_id)
		VALUES ($1, $2, (SELECT id FROM conversation_statuses WHERE category = 'resolved' LIMIT 1))`, other, inboxID); err != nil {
		t.Fatal(err)
	}
	if id, err := upsertWhatsAppContact(app, inboxID, phone, whatsAppSenderIdentities(phone), "A"); err != nil || id != contactID {
		t.Fatalf("resolved phone history displaced the open conversation: %d, %v", id, err)
	}
	if owner, err := app.user.GetContactIDByChannelIdentity("whatsapp", phone.From); err != nil || owner != other {
		t.Fatalf("phone ownership changed: %d, %v", owner, err)
	}
}

func TestWhatsAppOutOfOrderReceipts(t *testing.T) {
	app, db := newWhatsAppIngestApp(t)
	_, contactID, conversationID := newWhatsAppTestConversation(t, db)
	if _, err := db.Exec(`INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, source_id)
		VALUES ($1, $2, 'agent', 'outgoing', 'sent', 'wamid.delayed')`, conversationID, contactID); err != nil {
		t.Fatal(err)
	}
	if _, err := app.user.ActivateChannelIdentity(contactID, inbox.ChannelWhatsApp, "15552223333", time.Unix(50, 0)); err != nil {
		t.Fatal(err)
	}
	receipt := whatsapp.ParsedStatus{MessageID: "wamid.delayed", WABAID: "A", PhoneNumberID: "PN-A", RecipientUserID: "US.OLD"}
	for _, event := range []struct {
		status string
		at     int64
	}{{"read", 300}, {"sent", 100}, {"sent", 100}, {"delivered", 250}} {
		receipt.Status, receipt.Timestamp = event.status, time.Unix(event.at, 0)
		if err := applyWhatsAppReceipt(app, receipt); err != nil {
			t.Fatal(err)
		}
	}
	var linked bool
	if err := db.Get(&linked, `SELECT valid_from = $1 AND channel_account_ids = ARRAY['A']
		FROM contact_channel_identities WHERE contact_id = $2 AND identifier = $3`, time.Unix(100, 0), contactID, receipt.RecipientUserID); err != nil || !linked {
		t.Fatalf("receipts lost the earliest timestamp or duplicated the account: %v", err)
	}
	change := whatsapp.ParsedMessage{SystemType: "user_changed_user_id", WABAID: "A", Timestamp: time.Unix(200, 0),
		SystemPreviousUserID: receipt.RecipientUserID, SystemNewUserID: "US.NEW"}
	if err := applyWhatsAppSystemEvent(app, change); err != nil {
		t.Fatal(err)
	}
	if got, err := app.user.GetChannelRecipient(contactID, inbox.ChannelWhatsApp, "A"); err != nil || got != change.SystemNewUserID {
		t.Fatalf("recipient after delayed change = %q, %v", got, err)
	}
}

func TestWhatsAppDelayedPhoneHistory(t *testing.T) {
	app, db := newWhatsAppIngestApp(t)
	at := time.Unix(200, 0)
	before, after := at.Add(-time.Minute), at.Add(time.Minute)
	resolve := whatsAppTestResolver(t, app)
	original := resolve("" /** phone **/, "CO.OLD", "A", before)
	change := whatsapp.ParsedMessage{SystemType: "user_changed_user_id", WABAID: "A", Timestamp: at,
		SystemPreviousUserID: "CO.OLD", SystemNewUserID: "CO.CURRENT"}
	if err := applyWhatsAppSystemEvent(app, change); err != nil {
		t.Fatal(err)
	}
	phone := "573001119999"
	for range 2 {
		if resolve(phone, "CO.OLD", "A", before) != original || resolve(phone, "" /** bsuid **/, "A", before.Add(time.Second)) != original {
			t.Fatal("delayed messages split the contact")
		}
	}
	if got, err := app.user.GetChannelRecipient(original, inbox.ChannelWhatsApp, "A"); err != nil || got != change.SystemNewUserID {
		t.Fatalf("old phone affected replies: %q, %v", got, err)
	}
	if resolve(phone, "" /** bsuid **/, "A", after) == original {
		t.Fatal("phone reuse matched its previous owner")
	}
	var count int
	if err := db.Get(&count, `SELECT COUNT(*) FROM contact_channel_identities
		WHERE contact_id = $1 AND identifier = $2 AND valid_from = $3 AND retired_at = $4`, original, phone, before, at); err != nil || count != 1 {
		t.Fatalf("expected one historical phone record, got %d, %v", count, err)
	}
}

func TestWhatsAppIdentityHistory(t *testing.T) {
	app, _ := newWhatsAppIngestApp(t)
	at := time.Now().UTC().Truncate(time.Second)
	resolve := whatsAppTestResolver(t, app)
	before := at.Add(-time.Hour)
	after := at.Add(time.Hour)
	first := resolve("573001112233", "" /** bsuid **/, "A", after)
	// The delayed message establishes who owned both identifiers when the change took effect.
	if resolve("573001112233", "CO.A", "A", after) != first ||
		resolve("573001112233", "CO.A", "A", before) != first ||
		resolve("573001112233", "CO.B", "B", before) != first ||
		resolve("" /** phone **/, "CO.A", "A2", before) != first {
		t.Fatal("shared identifiers split the contact")
	}
	change := whatsapp.ParsedMessage{Type: "system", SystemType: "user_changed_user_id", WABAID: "A",
		SystemPreviousUserID: "CO.A", SystemNewUserID: "CO.ANEW", Timestamp: at}
	if err := applyWhatsAppSystemEvent(app, change); err != nil {
		t.Fatal(err)
	}
	for account, want := range map[string]string{"A": "CO.ANEW", "A2": "CO.ANEW", "B": "CO.B", "C": ""} {
		if got, err := app.user.GetChannelRecipient(first, inbox.ChannelWhatsApp, account); err != nil || got != want {
			t.Fatalf("account %s received %q, %v, want %q", account, got, err, want)
		}
	}
	if resolve("573001112233", "CO.A", "A", before) != first {
		t.Fatal("an unsaved media retry created another contact")
	}
	if _, err := app.user.GetContactIDByChannelIdentity("whatsapp", "573001112233"); err == nil {
		t.Fatal("late delivery reactivated the old phone")
	}
	// A phone first seen after this message must not override its known sender.
	earlier := before.Add(-time.Hour)
	sender := resolve("" /** phone **/, "CO.PREV", "A", earlier)
	if got := resolve("573001112233", "CO.PREV", "A2", earlier); got != sender {
		t.Fatalf("delayed message went to %d, want %d", got, sender)
	}
	if got, err := app.user.GetChannelRecipient(sender, inbox.ChannelWhatsApp, "A2"); err != nil || got != "CO.PREV" {
		t.Fatalf("reply recipient through the receiving account = %q, %v", got, err)
	}
	second := resolve("573001112233", "CO.NEWOWNER", "A", after)
	if second == first || resolve("573001112233", "", "A", before) != first {
		t.Fatal("phone reuse mixed customer histories")
	}

	move := whatsapp.ParsedMessage{Type: "system", SystemType: "user_changed_number", WABAID: "A",
		From: "573001112233", SystemNewWAID: "573001112244", Timestamp: after.Add(time.Hour)}
	if err := applyWhatsAppSystemEvent(app, move); err != nil {
		t.Fatal(err)
	}
	third := resolve("573001112233", "CO.THIRD", "A", after.Add(2*time.Hour))
	if err := applyWhatsAppSystemEvent(app, move); err != nil {
		t.Fatal(err)
	}
	if id, err := app.user.GetContactIDByChannelIdentity("whatsapp", "573001112233"); err != nil || id != third || third == second {
		t.Fatalf("replayed change affected the new owner %d, got %d, %v", third, id, err)
	}
	if resolve("573001112233", "", "A", after) != second || resolve("573001112233", "", "A", before) != first {
		t.Fatal("delayed messages went to the wrong owner after two changes")
	}

	// A delayed change can identify the original owner through a retired replacement number.
	current := "573001112255"
	if resolve(current, "CO.ANEW", "A", after) != first {
		t.Fatal("new phone belongs to a different contact")
	}
	move.From, move.SystemNewWAID, move.Timestamp = current, "573001112233", before
	if err := applyWhatsAppSystemEvent(app, move); err != nil {
		t.Fatal(err)
	}
	contact, err := app.user.GetContactOrVisitor(first, "" /** email **/)
	if err != nil || contact.PhoneNumber.String != "573001112233" {
		t.Fatalf("profile phone after delayed notice = %q, %v", contact.PhoneNumber.String, err)
	}
	if got, err := app.user.GetChannelRecipient(first, inbox.ChannelWhatsApp, "A"); err != nil || got != current {
		t.Fatalf("recipient after delayed notice = %q, %v", got, err)
	}
}

func TestWhatsAppConflictingPreviousOwners(t *testing.T) {
	app, db := newWhatsAppIngestApp(t)
	_, first, _ := newWhatsAppTestConversation(t, db)
	_, second, _ := newWhatsAppTestConversation(t, db)
	previous := map[string]int{"15550000001": first, "US.A": first, "US.ENT.A": second}
	for identifier, id := range previous {
		if _, err := app.user.ActivateChannelIdentity(id, inbox.ChannelWhatsApp, identifier, time.Unix(100, 0)); err != nil {
			t.Fatal(err)
		}
	}
	change := whatsapp.ParsedMessage{
		SystemType: "user_changed_number", WABAID: "A", Timestamp: time.Unix(200, 0),
		From: "15550000001", SystemNewWAID: "15550000002",
		SystemPreviousUserID: "US.A", SystemNewUserID: "US.B",
		SystemPreviousParentUserID: "US.ENT.A", SystemNewParentUserID: "US.ENT.B",
	}
	if err := applyWhatsAppSystemEvent(app, change); err != nil {
		t.Fatal(err)
	}
	for identifier, want := range previous {
		if got, err := app.user.GetContactIDByChannelIdentity("whatsapp", identifier); err != nil || got != want {
			t.Errorf("previous identifier %s belongs to %d, want %d, %v", identifier, got, want, err)
		}
	}
	for _, identifier := range []string{change.SystemNewWAID, change.SystemNewUserID, change.SystemNewParentUserID} {
		if got, err := app.user.GetContactIDByChannelIdentity("whatsapp", identifier); err == nil {
			t.Errorf("conflicting change linked %s to %d", identifier, got)
		}
	}
}

func TestWhatsAppFirstMessageBeforeNumberChange(t *testing.T) {
	payload, err := whatsapp.ParsePayload([]byte(`{"entry":[{"id":"A","changes":[{"field":"messages","value":{
		"metadata":{"phone_number_id":"PN-A"},
		"messages":[
			{"type":"text","id":"wamid.new","timestamp":"300","from":"15550000002"},
			{"type":"system","id":"wamid.move","timestamp":"200","from":"15550000001","system":{"type":"user_changed_number","wa_id":"15550000002"}},
			{"type":"text","id":"wamid.old","timestamp":"100","from":"15550000001"}
		]
	}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, known := range []bool{false, true} {
		t.Run(fmt.Sprintf("known replacement %t", known), func(t *testing.T) {
			app, db := newWhatsAppIngestApp(t)
			inboxID, _, _ := newWhatsAppTestConversation(t, db)
			if known {
				msg := whatsapp.ParsedMessage{From: "15550000002", Timestamp: time.Unix(300, 0)}
				if _, err := upsertWhatsAppContact(app, inboxID, msg, whatsAppSenderIdentities(msg), "A"); err != nil {
					t.Fatal(err)
				}
			}
			// Stop after contact resolution so the test only needs the identity and inbox stores.
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			if err := processWhatsAppPayload(ctx, app, inboxID, payload); !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
			id, err := app.user.GetContactIDByChannelIdentity(inbox.ChannelWhatsApp, "15550000002")
			if err != nil {
				t.Fatal(err)
			}
			old, err := app.user.ResolveHistoricalSender(inbox.ChannelWhatsApp, []string{"15550000001"}, time.Unix(100, 0), "15550000001")
			if err != nil || old != id {
				t.Fatalf("old number belongs to %d, want %d, %v", old, id, err)
			}
		})
	}
}

func TestWhatsAppNumberChangeWithoutFrom(t *testing.T) {
	app, db := newWhatsAppIngestApp(t)
	inboxID, agentContact, conversationID := newWhatsAppTestConversation(t, db)
	msg := whatsapp.ParsedMessage{From: "16505550001", FromUserID: "US.A", Timestamp: time.Unix(100, 0)}
	id, err := upsertWhatsAppContact(app, inboxID, msg, whatsAppSenderIdentities(msg), "A")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.user.ActivateChannelIdentity(agentContact, inbox.ChannelWhatsApp, "15552223333", msg.Timestamp); err != nil {
		t.Fatal(err)
	}
	db.MustExec(`INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, source_id)
		VALUES ($1, $2, 'agent', 'outgoing', 'sent', 'wamid.receipt')`, conversationID, agentContact)
	payload, err := whatsapp.ParsePayload([]byte(`{"entry":[{"id":"A","changes":[{"field":"messages","value":{
		"statuses":[{"id":"wamid.receipt","status":"delivered","timestamp":"200","recipient_parent_user_id":"US.ENT.A"}],
		"messages":[
		{"type":"system","id":"wamid.number","timestamp":"200","system":{"type":"user_changed_number",
			"previous_user_id":"US.A","user_id":"US.B","wa_id":"16505550002"}},
		{"type":"system","id":"wamid.parent","timestamp":"200","system":{"type":"user_changed_number",
			"previous_parent_user_id":"US.ENT.A","parent_user_id":"US.ENT.B","wa_id":"15552224444"}}
	]}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := processWhatsAppPayload(t.Context(), app, inboxID, payload); err != nil {
			t.Fatal(err)
		}
		if got, err := app.user.GetChannelRecipient(agentContact, inbox.ChannelWhatsApp, "A"); err != nil || got != "15552224444" {
			t.Fatalf("recipient after the receipt and number change = %q, %v", got, err)
		}
	}
	for _, tc := range []struct {
		contactID                   int
		oldPhone, newPhone, profile string
	}{
		{id, msg.From, "16505550002", msg.From},
		{agentContact, "15552223333", "15552224444", "5552223333"},
	} {
		if got, err := app.user.GetContactIDByChannelIdentity("whatsapp", tc.oldPhone); err == nil {
			t.Errorf("old number %s still routes to %d", tc.oldPhone, got)
		}
		if got, err := app.user.GetChannelRecipient(tc.contactID, inbox.ChannelWhatsApp, "A"); err != nil || got != tc.newPhone {
			t.Errorf("recipient = %q, want %q, %v", got, tc.newPhone, err)
		}
		if got, err := app.user.GetContactOrVisitor(tc.contactID, "" /** email **/); err != nil || got.PhoneNumber.String != tc.profile {
			t.Errorf("profile phone = %q, want %q, %v", got.PhoneNumber.String, tc.profile, err)
		}
	}
}

func TestWhatsAppIdentityChangeFailures(t *testing.T) {
	app, db := newWhatsAppIngestApp(t)
	inboxID, contactID, conversationID := newWhatsAppTestConversation(t, db)
	if _, err := app.user.ActivateChannelIdentity(contactID, inbox.ChannelWhatsApp, "US.A", time.Unix(100, 0)); err != nil {
		t.Fatal(err)
	}
	db.MustExec(`INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, source_id)
		VALUES ($1, $2, 'agent', 'outgoing', 'sent', 'wamid.other')`, conversationID, contactID)
	payload, err := whatsapp.ParsePayload([]byte(fmt.Sprintf(`{"entry":[{"id":"A","changes":[{"field":"messages","value":{
		"metadata":{"phone_number_id":"PN-A"},
		"messages":[
			{"type":"system","id":"wamid.long","timestamp":"200","system":{"type":"user_changed_user_id","previous_user_id":"US.A","user_id":"%s"}},
			{"type":"system","id":"wamid.phone","timestamp":"201","from":"15550000001","system":{"type":"user_changed_number","wa_id":"%s"}},
			{"type":"system","id":"wamid.change","timestamp":"300","system":{"type":"user_changed_user_id","previous_user_id":"US.A","user_id":"US.B"}},
			{"type":"system","id":"wamid.next","timestamp":"400","system":{"type":"user_changed_user_id","previous_user_id":"US.B","user_id":"US.C"}}
		],
		"statuses":[{"id":"wamid.other","status":"delivered","timestamp":"500"}]
	}}]}]}`, strings.Repeat("x", 1001), strings.Repeat("1", 21))))
	if err != nil {
		t.Fatal(err)
	}

	// An unrelated receipt must still succeed when the first ID change fails.
	db.MustExec(`ALTER TABLE contact_channel_identities ADD CONSTRAINT reject_b CHECK (identifier <> 'US.B')`)
	if err := processWhatsAppPayload(t.Context(), app, inboxID, payload); err == nil || !strings.Contains(err.Error(), "reject_b") {
		t.Fatalf("expected the database failure for US.B, got %v", err)
	}
	var delivered bool
	if err := db.Get(&delivered, `SELECT meta ? 'provider_delivered_at' FROM conversation_messages WHERE source_id = 'wamid.other'`); err != nil || !delivered {
		t.Fatalf("unrelated receipt was skipped: %v", err)
	}
	db.MustExec(`ALTER TABLE contact_channel_identities DROP CONSTRAINT reject_b`)
	if err := processWhatsAppPayload(t.Context(), app, inboxID, payload); err != nil {
		t.Fatal(err)
	}
	if got, err := app.user.GetChannelRecipient(contactID, inbox.ChannelWhatsApp, "A"); err != nil || got != "US.C" {
		t.Fatalf("recipient after retry = %q, %v", got, err)
	}
}

func TestWhatsAppDefersRelatedMessages(t *testing.T) {
	app, db := newWhatsAppIngestApp(t)
	inboxID, contactID, conversationID := newWhatsAppTestConversation(t, db)
	db.MustExec(`INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, source_id)
		VALUES ($1, $2, 'agent', 'outgoing', 'sent', 'wamid.receipt')`, conversationID, contactID)
	if _, err := app.user.ActivateChannelIdentity(contactID, inbox.ChannelWhatsApp, "US.A", time.Unix(100, 0)); err != nil {
		t.Fatal(err)
	}
	payload, err := whatsapp.ParsePayload([]byte(`{"entry":[{"id":"A","changes":[{"field":"messages","value":{
		"metadata":{"phone_number_id":"PN-A"},
		"messages":[
			{"type":"system","id":"wamid.change","timestamp":"200","system":{"type":"user_changed_user_id","previous_user_id":"US.A","user_id":"US.B"}},
			{"type":"system","id":"wamid.next","timestamp":"300","system":{"type":"user_changed_user_id","previous_user_id":"US.B","user_id":"US.C"}},
			{"type":"text","id":"wamid.dependent","timestamp":"400","from_user_id":"US.C","text":{"body":"Hello"}},
			{"type":"text","id":"wamid.parent","timestamp":"410","from_parent_user_id":"US.P","text":{"body":"Hi"}},
			{"type":"text","id":"wamid.other","timestamp":"400","from_user_id":"US.X","text":{"body":"Hi"}}
		],
		"statuses":[{"id":"wamid.receipt","status":"delivered","timestamp":"350","recipient_user_id":"US.C","recipient_parent_user_id":"US.P"}]
	}}]}]}`))
	if err != nil {
		t.Fatal(err)
	}

	// Stop each incoming message after contact resolution.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	db.MustExec(`ALTER TABLE contact_channel_identities ADD CONSTRAINT reject_b CHECK (identifier <> 'US.B')`)
	if err := processWhatsAppPayload(ctx, app, inboxID, payload); err == nil || !strings.Contains(err.Error(), "reject_b") {
		t.Fatalf("expected the database failure for US.B, got %v", err)
	}
	if owner, err := app.user.GetContactIDByChannelIdentity("whatsapp", "US.X"); err != nil || owner == contactID {
		t.Fatalf("unrelated sender resolved to %d, %v", owner, err)
	}
	for _, id := range []string{"US.C", "US.P"} {
		if owner, err := app.user.GetContactIDByChannelIdentity("whatsapp", id); err == nil {
			t.Errorf("%s already belongs to contact %d", id, owner)
		}
	}

	db.MustExec(`ALTER TABLE contact_channel_identities DROP CONSTRAINT reject_b`)
	if err := processWhatsAppPayload(ctx, app, inboxID, payload); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, id := range []string{"US.C", "US.P"} {
		if owner, err := app.user.GetContactIDByChannelIdentity("whatsapp", id); err != nil || owner != contactID {
			t.Fatalf("%s belongs to %d after retry, want %d, %v", id, owner, contactID, err)
		}
	}
	if got, err := app.user.GetChannelRecipient(contactID, inbox.ChannelWhatsApp, "A"); err != nil || got == "" {
		t.Fatalf("original contact recipient after retry = %q, %v", got, err)
	}
}

func TestWhatsAppReceiptBeforeSourceID(t *testing.T) {
	app, db := newWhatsAppIngestApp(t)
	inboxID, contactID, conversationID := newWhatsAppTestConversation(t, db)
	now := time.Now().Unix()
	payload, err := whatsapp.ParsePayload([]byte(fmt.Sprintf(`{"entry":[{"id":"A","changes":[{"field":"messages","value":{
		"metadata":{"phone_number_id":"PN-A"},
		"statuses":[{"id":"wamid.pending","status":"sent","timestamp":"%d","recipient_user_id":"US.A","recipient_parent_user_id":"US.P"}],
		"messages":[
			{"type":"text","id":"wamid.user","timestamp":"%d","from_user_id":"US.A"},
			{"type":"text","id":"wamid.parent","timestamp":"%d","from_parent_user_id":"US.P"}
		]
	}}]}]}`, now, now+1, now+2)))
	if err != nil {
		t.Fatal(err)
	}
	// Stop inbound messages after contact resolution.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := processWhatsAppPayload(ctx, app, inboxID, payload); !errors.Is(err, conversation.ErrMessageNotFound) || errors.Is(err, context.Canceled) {
		t.Fatalf("expected only the missing receipt target, got %v", err)
	}
	db.MustExec(`INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, source_id)
		VALUES ($1, $2, 'agent', 'outgoing', 'sent', 'wamid.pending')`, conversationID, contactID)
	if err := processWhatsAppPayload(ctx, app, inboxID, payload); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected inbound messages after retry, got %v", err)
	}
	for _, id := range []string{"US.A", "US.P"} {
		if owner, err := app.user.GetContactIDByChannelIdentity(inbox.ChannelWhatsApp, id); err != nil || owner != contactID {
			t.Fatalf("%s belongs to %d after retry, want %d, %v", id, owner, contactID, err)
		}
	}
}

func TestWhatsAppIgnoresUnknownIdentityChanges(t *testing.T) {
	app, db := newWhatsAppIngestApp(t)
	change := user.ChannelIdentityChange{
		OldPhone: "15550000001", NewPhone: "15550000002", OldUserID: "US.A", NewUserID: "US.B",
		AccountID: "A", ChangedAt: time.Unix(200, 0),
	}
	for range 2 {
		if err := app.user.UpdateChannelIdentities(inbox.ChannelWhatsApp, change); !errors.Is(err, user.ErrUnknownChannelIdentity) {
			t.Fatalf("unexpected result for an unknown change: %v", err)
		}
	}
	var count int
	if err := db.Get(&count, "SELECT count(*) FROM contact_channel_identities"); err != nil || count != 0 {
		t.Fatalf("unknown change created %d identities, %v", count, err)
	}

	// A later message must not inherit a phone number from an ignored change.
	msg := whatsapp.ParsedMessage{FromUserID: change.NewUserID, Timestamp: time.Unix(300, 0)}
	id, err := upsertWhatsAppContact(app, 0 /** inboxID **/, msg, whatsAppSenderIdentities(msg), change.AccountID)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := app.user.GetChannelRecipient(id, inbox.ChannelWhatsApp, change.AccountID); err != nil || got != change.NewUserID {
		t.Fatalf("unknown change supplied a phone to a later message: %q, %v", got, err)
	}
	if old, err := app.user.ResolveHistoricalSender(inbox.ChannelWhatsApp, []string{change.OldUserID}, time.Unix(100, 0), "" /** phone **/); err != nil || old != 0 {
		t.Fatalf("unknown change created identity history for contact %d, %v", old, err)
	}
}

func TestWhatsAppReplacementArrivesFirst(t *testing.T) {
	app, _ := newWhatsAppIngestApp(t)
	resolve := func(phone, bsuid string, timestamp int64) int {
		t.Helper()
		msg := whatsapp.ParsedMessage{From: phone, FromUserID: bsuid, Timestamp: time.Unix(timestamp, 0)}
		id, err := upsertWhatsAppContact(app, 0 /** inboxID **/, msg, whatsAppSenderIdentities(msg), "A")
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	latest := resolve("" /** phone **/, "US.C", 400)
	phone := resolve("15550000002", "" /** bsuid **/, 400)
	for _, change := range []user.ChannelIdentityChange{
		{OldUserID: "US.B", NewUserID: "US.C", AccountID: "A", ChangedAt: time.Unix(300, 0)},
		{OldUserID: "US.A", NewUserID: "US.B", AccountID: "A", ChangedAt: time.Unix(200, 0)},
		{OldPhone: "15550000001", NewPhone: "15550000002", OldUserID: "US.D", NewUserID: "US.E", AccountID: "A", ChangedAt: time.Unix(200, 0)},
	} {
		if err := app.user.UpdateChannelIdentities(inbox.ChannelWhatsApp, change); err != nil {
			t.Fatal(err)
		}
	}

	if resolve("" /** phone **/, "US.A", 100) != latest || resolve("" /** phone **/, "US.B", 250) != latest {
		t.Error("a delayed message split the ID chain across contacts")
	}
	if got, err := app.user.GetChannelRecipient(latest, inbox.ChannelWhatsApp, "A"); err != nil || got != "US.C" {
		t.Errorf("recipient after delayed messages = %q, %v", got, err)
	}

	if resolve("" /** phone **/, "US.E", 500) != phone || resolve("15550000001", "" /** bsuid **/, 100) != phone {
		t.Error("the replacement phone and ID resolved to different contacts")
	}

	// The number belongs to someone else by the time the change notice arrives.
	reused := resolve("15550000001", "" /** bsuid **/, 600)
	earlier := user.ChannelIdentityChange{OldPhone: "15550000000", NewPhone: "15550000001", AccountID: "A", ChangedAt: time.Unix(90, 0)}
	if err := app.user.UpdateChannelIdentities(inbox.ChannelWhatsApp, earlier); err != nil {
		t.Fatal(err)
	}
	if reused == phone || resolve(earlier.OldPhone, "" /** bsuid **/, 80) != phone {
		t.Error("a recycled phone mixed the two owners' messages")
	}

	delayed := user.ChannelIdentityChange{OldPhone: "15550000001", NewPhone: "15550000005", AccountID: "A", ChangedAt: time.Unix(300, 0)}
	if err := app.user.UpdateChannelIdentities(inbox.ChannelWhatsApp, delayed); !errors.Is(err, user.ErrUnknownChannelIdentity) {
		t.Fatalf("expected no owner at the time of the change, got %v", err)
	}
	if got, err := app.user.GetChannelRecipient(reused, inbox.ChannelWhatsApp, "A"); err != nil || got != delayed.OldPhone {
		t.Fatalf("recycled phone redirected to %q, %v", got, err)
	}
}

func TestWhatsAppConcurrentIdentityChange(t *testing.T) {
	app, _ := newWhatsAppIngestApp(t)
	at := time.Now().UTC().Truncate(time.Second)
	change := user.ChannelIdentityChange{OldUserID: "US.OLD", NewUserID: "US.NEW", AccountID: "A", ChangedAt: at}
	original := whatsapp.ParsedMessage{FromUserID: change.OldUserID, Timestamp: at.Add(-time.Minute)}
	if _, err := upsertWhatsAppContact(app, 0 /** inboxID **/, original, whatsAppSenderIdentities(original), change.AccountID); err != nil {
		t.Fatal(err)
	}
	if err := app.user.UpdateChannelIdentities(inbox.ChannelWhatsApp, change); err != nil {
		t.Fatal(err)
	}
	owners := make(chan int, 2)
	for _, msg := range []whatsapp.ParsedMessage{
		{FromUserID: change.OldUserID, Timestamp: at.Add(-time.Second)},
		{FromUserID: change.NewUserID, Timestamp: at.Add(time.Second)},
	} {
		go func() {
			id, err := upsertWhatsAppContact(app, 0 /** inboxID **/, msg, whatsAppSenderIdentities(msg), change.AccountID)
			if err != nil {
				t.Error(err)
			}
			owners <- id
		}()
	}
	first, second := <-owners, <-owners
	if first != second {
		t.Fatalf("messages before and after the change created contacts %d and %d", first, second)
	}
	if got, err := app.user.GetChannelRecipient(first, inbox.ChannelWhatsApp, change.AccountID); err != nil || got != change.NewUserID {
		t.Fatalf("reply would go to %q, %v", got, err)
	}
}

func TestWhatsAppNumberChangeAcrossAccounts(t *testing.T) {
	app, _ := newWhatsAppIngestApp(t)
	at := time.Now().UTC().Truncate(time.Second)
	create := func(msg whatsapp.ParsedMessage) int {
		t.Helper()
		id, err := upsertWhatsAppContact(app, 0 /** inboxID **/, msg, whatsAppSenderIdentities(msg), msg.WABAID)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	original := create(whatsapp.ParsedMessage{FromUserID: "CO.A1", WABAID: "A", Timestamp: at.Add(-time.Hour)})
	move := whatsapp.ParsedMessage{SystemType: "user_changed_number", WABAID: "A", Timestamp: at,
		From: "573000001111", SystemNewWAID: "573000002222", SystemPreviousUserID: "CO.A1", SystemNewUserID: "CO.A2"}
	if err := applyWhatsAppSystemEvent(app, move); err != nil {
		t.Fatal(err)
	}
	if got := create(whatsapp.ParsedMessage{From: move.From, WABAID: "A", Timestamp: at.Add(-time.Minute)}); got != original {
		t.Errorf("late delivery with previously unseen phone went to %d, want %d", got, original)
	}
	if owner, err := app.user.GetContactIDByChannelIdentity("whatsapp", move.SystemNewWAID); err != nil || owner != original {
		t.Fatalf("new phone linked to %d, %v, want %d", owner, err, original)
	}
	if contact, err := app.user.GetContactOrVisitor(original, "" /** email **/); err != nil || contact.PhoneNumber.String != move.SystemNewWAID {
		t.Fatalf("expected the new phone on the empty profile, got %q, %v", contact.PhoneNumber.String, err)
	}

	// Only one account sees the new number. It must stay active in either delivery order.
	for _, privateFirst := range []bool{false, true} {
		oldPhone, newPhone := "573000003333", "573000004444"
		if privateFirst {
			oldPhone, newPhone = "573000005555", "573000006666"
		}
		previous := create(whatsapp.ParsedMessage{From: oldPhone, FromUserID: "CO." + oldPhone, WABAID: "B", Timestamp: at.Add(-time.Hour)})
		// The contact already had the new number before either notice arrived.
		if _, err := app.user.ActivateChannelIdentity(previous, inbox.ChannelWhatsApp, newPhone, at.Add(-time.Minute)); err != nil {
			t.Fatal(err)
		}
		events := []whatsapp.ParsedMessage{
			{SystemType: "user_changed_number", WABAID: "A", Timestamp: at, From: oldPhone, SystemNewWAID: newPhone},
			{SystemType: "user_changed_user_id", WABAID: "B", Timestamp: at, SystemPreviousUserID: "CO." + oldPhone, SystemNewUserID: "CO." + newPhone},
		}
		if privateFirst {
			slices.Reverse(events)
		}
		for _, event := range events {
			if err := applyWhatsAppSystemEvent(app, event); err != nil {
				t.Fatal(err)
			}
		}
		if owner, err := app.user.GetContactIDByChannelIdentity("whatsapp", newPhone); err != nil || owner != previous {
			t.Fatalf("private first = %t, phone owner = %d, %v, want %d", privateFirst, owner, err, previous)
		}
	}

	// A delayed notice from another account must preserve a number shared after the change.
	for _, account := range []string{"A", "B", "C"} {
		create(whatsapp.ParsedMessage{From: "573000007777", FromUserID: "CO." + account + "7", WABAID: account, Timestamp: at.Add(-time.Hour)})
	}
	for _, account := range []string{"A", "B"} {
		event := whatsapp.ParsedMessage{SystemType: "user_changed_user_id", WABAID: account, Timestamp: at,
			SystemPreviousUserID: "CO." + account + "7", SystemNewUserID: "CO." + account + "8"}
		if err := applyWhatsAppSystemEvent(app, event); err != nil {
			t.Fatal(err)
		}
		if account == "A" {
			create(whatsapp.ParsedMessage{From: "573000008888", FromUserID: "CO.A8", WABAID: "A", Timestamp: at.Add(time.Hour)})
		}
	}
	if _, err := app.user.GetContactIDByChannelIdentity("whatsapp", "573000008888"); err != nil {
		t.Error("delayed change retired a newly shared phone")
	}
	for _, event := range []whatsapp.ParsedMessage{
		{SystemType: "user_changed_number", WABAID: "A", Timestamp: at.Add(2 * time.Hour), From: "573000008888", SystemNewWAID: "573000009999", SystemPreviousUserID: "CO.A8", SystemNewUserID: "CO.A9"},
		{SystemType: "user_changed_number", WABAID: "C", Timestamp: at, From: "573000007777", SystemNewWAID: "573000008888", SystemPreviousUserID: "CO.C7", SystemNewUserID: "CO.C8"},
	} {
		if err := applyWhatsAppSystemEvent(app, event); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := app.user.GetContactIDByChannelIdentity("whatsapp", "573000008888"); err == nil {
		t.Error("delayed change reactivated a number retired by a later change")
	}
}

func TestWhatsAppRedeliveryAfterIdentityChange(t *testing.T) {
	app, db := newWhatsAppIngestApp(t)
	inboxID, contactID, conversationID := newWhatsAppTestConversation(t, db)
	if _, err := db.Exec(`INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, content, text_content, content_type, source_id)
		VALUES ($1, $2, 'contact', 'incoming', 'received', 'Hello', 'Hello', 'text', 'wamid.old')`, conversationID, contactID); err != nil {
		t.Fatal(err)
	}
	msg := whatsapp.ParsedMessage{ID: "wamid.old", FromUserID: "CO.OLD", Type: "text", Timestamp: time.Now().Truncate(time.Second)}
	if err := ingestWhatsAppMessage(t.Context(), app, inboxID, msg); err != nil {
		t.Fatal(err)
	}
	var contacts int
	if err := db.Get(&contacts, `SELECT count(*) FROM users WHERE type = 'contact'`); err != nil || contacts != 1 {
		t.Fatalf("contacts after redelivery = %d, %v, want 1", contacts, err)
	}
	var inbound time.Time
	if err := db.Get(&inbound, `SELECT last_inbound_at FROM conversations WHERE id = $1`, conversationID); err != nil || !inbound.Equal(msg.Timestamp) {
		t.Fatalf("window after redelivery = %v, %v, want %v", inbound, err, msg.Timestamp)
	}
}

func TestIngestWhatsAppMessageDropsMalformed(t *testing.T) {
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	app := &App{lo: &lo}
	for name, msg := range map[string]whatsapp.ParsedMessage{
		"no id":     {From: "919876543210", Type: "text"},
		"no sender": {ID: "wamid.X", Type: "text"},
	} {
		if err := ingestWhatsAppMessage(t.Context(), app, 1, msg); err != nil {
			t.Fatalf("%s: expected the message to be dropped, got %v", name, err)
		}
	}
}

func TestWhatsAppSenderIdentitiesDeduplicateLockKeys(t *testing.T) {
	msg := whatsapp.ParsedMessage{From: "919876543210", FromUserID: "IN.100", FromParentUserID: "IN.100"}
	if got := whatsAppSenderIdentities(msg); !slices.Equal(got, []string{msg.From, msg.FromUserID}) {
		t.Fatalf("unexpected sender lock keys: %v", got)
	}
}

func TestTextPreview(t *testing.T) {
	tests := []struct {
		name string
		msg  whatsapp.ParsedMessage
		want string
	}{
		{"text wins", whatsapp.ParsedMessage{Type: "text", Text: "hello"}, "hello"},
		{"caption when there is no text", whatsapp.ParsedMessage{Type: "image", Caption: "the box"}, "the box"},
		{"image placeholder", whatsapp.ParsedMessage{Type: "image"}, "[image]"},
		{"video placeholder", whatsapp.ParsedMessage{Type: "video"}, "[video]"},
		{"audio placeholder", whatsapp.ParsedMessage{Type: "audio"}, "[audio]"},
		{"voice note placeholder", whatsapp.ParsedMessage{Type: "voice"}, "[audio]"},
		{"document placeholder", whatsapp.ParsedMessage{Type: "document"}, "[document]"},
		{"sticker placeholder", whatsapp.ParsedMessage{Type: "sticker"}, "[sticker]"},
		{"unsupported explains itself", whatsapp.ParsedMessage{Type: "unsupported"}, "[unsupported message: not delivered by WhatsApp]"},
		{"unknown type falls back", whatsapp.ParsedMessage{Type: "order"}, "[whatsapp message]"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := textPreview(tc.msg); got != tc.want {
				t.Fatalf("expected %q, got %q", tc.want, got)
			}
		})
	}
}

func TestDefaultMediaFilename(t *testing.T) {
	tests := []struct {
		messageType string
		mime        string
		want        string
	}{
		{"image", "image/jpeg", "image.jpeg"},
		{"video", "video/mp4", "video.mp4"},
		{"audio", "audio/ogg; codecs=opus", "audio.ogg"},
		{"voice", "audio/ogg", "audio.ogg"},
		{"document", "application/pdf", "document.pdf"},
		{"sticker", "image/webp", "sticker.webp"},
		{"unknown", "application/pdf", "attachment.pdf"},
		{"image", "", "image.bin"},
	}
	for _, tc := range tests {
		t.Run(tc.messageType+"/"+tc.mime, func(t *testing.T) {
			if got := defaultMediaFilename(tc.messageType, tc.mime); got != tc.want {
				t.Fatalf("expected %q, got %q", tc.want, got)
			}
		})
	}
}

func TestSplitName(t *testing.T) {
	tests := []struct {
		in    string
		first string
		last  string
	}{
		{"Ravi Kumar", "Ravi", "Kumar"},
		{"Ravi", "Ravi", ""},
		{"Ravi Kumar Singh", "Ravi", "Kumar Singh"},
		{"", whatsAppDefaultContactName, ""},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			first, last := splitName(tc.in)
			if first != tc.first || last != tc.last {
				t.Fatalf("expected (%q, %q), got (%q, %q)", tc.first, tc.last, first, last)
			}
		})
	}
}

// A permanent error stores a placeholder, anything transient is retried.
func TestIsPermanentMediaError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"404 from meta", &whatsapp.MetaAPIError{StatusCode: http.StatusNotFound}, true},
		{"400 from meta", &whatsapp.MetaAPIError{StatusCode: http.StatusBadRequest}, true},
		{"401 is retryable, a replaced token recovers the media", &whatsapp.MetaAPIError{StatusCode: http.StatusUnauthorized}, false},
		{"403 is retryable", &whatsapp.MetaAPIError{StatusCode: http.StatusForbidden}, false},
		{"408 is retryable", &whatsapp.MetaAPIError{StatusCode: http.StatusRequestTimeout}, false},
		{"429 is retryable", &whatsapp.MetaAPIError{StatusCode: http.StatusTooManyRequests}, false},
		{"500 is retryable", &whatsapp.MetaAPIError{StatusCode: http.StatusInternalServerError}, false},
		{"wrapped meta error", fmt.Errorf("downloading: %w", &whatsapp.MetaAPIError{StatusCode: http.StatusGone}), true},
		{"deadline exceeded is retryable", context.DeadlineExceeded, false},
		{"truncated body is retryable", io.ErrUnexpectedEOF, false},
		{"network error is retryable", &net.DNSError{IsTimeout: true}, false},
		{"decode failure is permanent", errors.New("decoding media info"), true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isPermanentMediaError(tc.err); got != tc.want {
				t.Fatalf("expected %v, got %v", tc.want, got)
			}
		})
	}
}

func TestLocalPhoneNumber(t *testing.T) {
	app := testI18nApp(t)
	tests := []struct {
		name     string
		phone    string
		dialCode string
		want     string
		wantErr  bool
	}{
		{"bare local number", "9876543210", "91", "9876543210", false},
		{"local number with spaces", "98765 43210", "91", "9876543210", false},
		{"plus prefixed", "+919876543210", "91", "9876543210", false},
		{"plus prefixed with spaces", "+91 98765 43210", "91", "9876543210", false},
		{"double zero prefixed", "00919876543210", "91", "9876543210", false},
		{"local number with trunk zero", "07700 900123", "44", "7700900123", false},
		{"plus with the wrong country", "+15550001111", "91", "", true},
		{"country code only", "+91", "91", "", true},
		{"empty", "", "91", "", true},
		{"punctuation only", "+ - ", "91", "", true},
		// A local number that happens to start with the dial code must not be trimmed.
		{"local number starting with the dial code", "9198765432", "91", "9198765432", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := localPhoneNumber(app, tc.phone, tc.dialCode)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected an error, got %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("expected %q, got %q", tc.want, got)
			}
		})
	}
}

func TestWhatsAppCallbackURLFromRoot(t *testing.T) {
	tests := []struct {
		root string
		want string
	}{
		{"https://desk.example.com", "https://desk.example.com/webhooks/whatsapp/7"},
		{"https://desk.example.com/", "https://desk.example.com/webhooks/whatsapp/7"},
		{"", ""},
	}
	for _, tc := range tests {
		if got := whatsAppCallbackURLFromRoot(tc.root, 7); got != tc.want {
			t.Errorf("%q: expected %q, got %q", tc.root, tc.want, got)
		}
	}
}

// Meta has to reach the callback URL, so anything local or plain HTTP must not be auto-registered.
func TestIsPublicWebhookURL(t *testing.T) {
	tests := map[string]bool{
		"https://desk.example.com":  true,
		"https://desk.example.com/": true,
		" https://desk.example.com": true,
		"http://desk.example.com":   false,
		"https://localhost:9000":    false,
		"https://127.0.0.1:9000":    false,
		"https://[::1]:9000":        false,
		"https://":                  false,
		"":                          false,
		"not a url":                 false,
	}
	for root, want := range tests {
		if got := isPublicWebhookURL(root); got != want {
			t.Errorf("%q: expected %v, got %v", root, want, got)
		}
	}
}

// testI18nApp carries the real language file, so a renamed i18n key fails the test.
func testI18nApp(t *testing.T) *App {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("..", "i18n", "en-US.json"))
	if err != nil {
		t.Fatalf("reading the language file: %v", err)
	}
	lang, err := i18n.New(raw)
	if err != nil {
		t.Fatalf("loading i18n: %v", err)
	}
	return &App{i18n: lang}
}

// GetAll fails wholesale when any single inbox row cannot be decoded, and reporting that as "no inbox" drops the message.
func TestResolveWhatsAppInboxSeparatesLookupFailureFromUnroutable(t *testing.T) {
	app, db := testInboxApp(t)

	var okID int
	if err := db.QueryRow(`INSERT INTO inboxes (channel, config, "name", enabled, "from")
		VALUES ('whatsapp', '{"phone_number_id":"PN-A"}'::jsonb, 'wa-ok', true, '') RETURNING id`).Scan(&okID); err != nil {
		t.Fatalf("seeding the routable inbox: %v", err)
	}

	// An unknown phone number id with every inbox readable is genuinely unroutable: drop it.
	if _, _, err := resolveWhatsAppInbox(app, okID, "PN-UNKNOWN"); !errors.Is(err, errNoEnabledWhatsAppInbox) {
		t.Fatalf("expected an unroutable message to stay droppable, got %v", err)
	}

	// One undecodable row makes GetAll fail for every caller, and the message is still deliverable on a retry.
	if _, err := db.Exec(`INSERT INTO inboxes (channel, config, "name", enabled, "from")
		VALUES ('whatsapp', '"corrupt"'::jsonb, 'wa-corrupt', true, '')`); err != nil {
		t.Fatalf("seeding the undecodable inbox: %v", err)
	}
	_, _, err := resolveWhatsAppInbox(app, okID, "PN-B")
	if err == nil {
		t.Fatal("expected the lookup failure to surface")
	}
	if errors.Is(err, errNoEnabledWhatsAppInbox) {
		t.Fatal("a failed inbox lookup was reported as unroutable, so the queue acks and drops the customer's message")
	}
}

func testInboxApp(t *testing.T) (*App, *sqlx.DB) {
	app, db, _ := testInboxAppWithRedis(t, "")
	return app, db
}

// addr "" points the app at a redis that is not listening.
func testInboxAppWithRedis(t *testing.T, addr string) (*App, *sqlx.DB, *miniredis.Miniredis) {
	t.Helper()
	var mr *miniredis.Miniredis
	if addr == "" {
		addr = "127.0.0.1:1"
	} else if addr == "live" {
		mr = miniredis.RunT(t)
		addr = mr.Addr()
	}
	app, db := newInboxApp(t)
	app.redis = redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { app.redis.Close() })
	return app, db, mr
}

func contactMetadata(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var meta map[string]any
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatal(err)
	}
	return meta
}

// Resolve test messages through the webhook's contact matching and account registration.
func whatsAppTestResolver(t *testing.T, app *App) func(string, string, string, time.Time) int {
	t.Helper()
	return func(phone, bsuid, account string, sentAt time.Time) int {
		t.Helper()
		msg := whatsapp.ParsedMessage{From: phone, FromUserID: bsuid, Timestamp: sentAt}
		id, err := upsertWhatsAppContact(app, 0 /** inboxID **/, msg, whatsAppSenderIdentities(msg), account)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
}

func newWhatsAppTestConversation(t *testing.T, db *sqlx.DB) (int, int, int) {
	t.Helper()
	var inboxID, contactID, conversationID int
	if err := db.Get(&inboxID, `INSERT INTO inboxes (channel, name, "from", config)
		VALUES ('whatsapp', 'WhatsApp', '', '{"phone_number_id":"PN-A","waba_id":"A"}') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&contactID, `INSERT INTO users (type, first_name, last_name, phone_number, phone_number_country_code)
		VALUES ('contact', 'Customer', '', '5552223333', 'US') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&conversationID, `INSERT INTO conversations (contact_id, inbox_id, status_id)
		VALUES ($1, $2, (SELECT id FROM conversation_statuses WHERE category = 'open' LIMIT 1)) RETURNING id`, contactID, inboxID); err != nil {
		t.Fatal(err)
	}
	return inboxID, contactID, conversationID
}

func newWhatsAppIngestApp(t *testing.T) (*App, *sqlx.DB) {
	t.Helper()
	app, db := newInboxApp(t)
	app.whatsappIngester.Store(&WhatsAppIngester{sourceLocks: &keyedLock{entries: make(map[string]*keyedLockEntry)}})
	var err error
	app.user, err = user.New(app.i18n, user.Opts{DB: db, Lo: app.lo})
	if err != nil {
		t.Fatal(err)
	}
	app.conversation, err = conversation.New(
		ws.NewHub(app.lo, nil /** userStore **/),
		app.i18n,
		nil, /** slaStore **/
		nil, /** statusStore **/
		nil, /** priorityStore **/
		app.inbox,
		app.user,
		nil, /** teamStore **/
		nil, /** mediaStore **/
		nil, /** settingsStore **/
		nil, /** csatStore **/
		nil, /** automation **/
		nil, /** template **/
		noWebhooks{},
		nil, /** dispatcher **/
		conversation.Opts{DB: db, Lo: app.lo},
	)
	if err != nil {
		t.Fatal(err)
	}
	return app, db
}

func newInboxApp(t *testing.T) (*App, *sqlx.DB) {
	t.Helper()
	db := testutil.NewDB(t, "cmd_whatsapp")

	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	raw, err := os.ReadFile(filepath.Join("..", "i18n", "en-US.json"))
	if err != nil {
		t.Fatalf("reading the language file: %v", err)
	}
	lang, err := i18n.New(raw)
	if err != nil {
		t.Fatalf("loading i18n: %v", err)
	}
	mgr, err := inbox.New(&lo, db, lang, "0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatalf("inbox.New: %v", err)
	}
	return &App{lo: &lo, i18n: lang, inbox: mgr}, db
}

// An install with no WhatsApp inbox must boot with Redis unreachable.
func TestWhatsAppIngesterStaysOffWithoutAWhatsAppInbox(t *testing.T) {
	app, db, _ := testInboxAppWithRedis(t, "")

	if _, err := db.Exec(`INSERT INTO inboxes (channel, config, "name", enabled, "from")
		VALUES ('email', '{}'::jsonb, 'mail', true, 'a@b.test')`); err != nil {
		t.Fatalf("seeding an email inbox: %v", err)
	}

	if err := ensureWhatsAppIngester(app); err != nil {
		t.Fatalf("an install with no whatsapp inbox must boot with redis down, got %v", err)
	}
	if app.ingester() != nil {
		t.Fatal("expected no ingester workers on an install with no whatsapp inbox")
	}
}

func TestWhatsAppIngesterStartsForAWhatsAppInbox(t *testing.T) {
	app, db, mr := testInboxAppWithRedis(t, "live")

	if err := ensureWhatsAppIngester(app); err != nil {
		t.Fatalf("ensure with no whatsapp inbox: %v", err)
	}
	if app.ingester() != nil {
		t.Fatal("expected the ingester to stay off before a whatsapp inbox exists")
	}

	if _, err := db.Exec(`INSERT INTO inboxes (channel, config, "name", enabled, "from")
		VALUES ('whatsapp', '{"phone_number_id":"PN-A"}'::jsonb, 'wa', true, '')`); err != nil {
		t.Fatalf("seeding a whatsapp inbox: %v", err)
	}
	if err := ensureWhatsAppIngester(app); err != nil {
		t.Fatalf("ensure after the inbox exists: %v", err)
	}
	started := app.ingester()
	if started == nil {
		t.Fatal("expected the ingester to start once a whatsapp inbox exists")
	}
	t.Cleanup(started.Close)
	if !mr.Exists(whatsAppStream) {
		t.Fatal("expected the durable stream to be created")
	}

	// Every inbox save calls this, so it must not replace a running ingester.
	if err := ensureWhatsAppIngester(app); err != nil {
		t.Fatalf("repeat ensure: %v", err)
	}
	if app.ingester() != started {
		t.Fatal("a second call replaced the running ingester")
	}
}
