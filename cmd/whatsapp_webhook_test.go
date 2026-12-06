package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/conversation"
	"github.com/abhinavxd/libredesk/internal/inbox"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/abhinavxd/libredesk/internal/user"
	"github.com/abhinavxd/libredesk/internal/whatsapp"
	"github.com/alicebob/miniredis/v2"
	"github.com/jmoiron/sqlx"
	"github.com/knadh/go-i18n"
	"github.com/redis/go-redis/v9"
	"github.com/zerodha/logf"
)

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

// Users who don't share their phone number arrive with only a business-scoped user ID (BSUID). A phone number shared later must land on the same contact.
func TestIngestWhatsAppMessageBSUIDContact(t *testing.T) {
	app, db := newWhatsAppIngestApp(t)

	var inboxID int
	if err := db.Get(&inboxID, `INSERT INTO inboxes (channel, name, "from", config)
		VALUES ('whatsapp', 'BSUID test', '', '{"phone_number_id":"PN-BSUID"}') RETURNING id`); err != nil {
		t.Fatal(err)
	}

	// A cancelled context stops ingestion right after the contact is resolved.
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

	// Older payloads carry only the phone number.
	ingest("wamid.bsuid.3", "573001112233", "")
	ingest("wamid.bsuid.4", "", "CO.100")
	var contacts int
	if err := db.Get(&contacts, `SELECT COUNT(*) FROM users WHERE type = 'contact'`); err != nil {
		t.Fatal(err)
	}
	if contacts != 1 {
		t.Fatalf("expected one contact, got %d", contacts)
	}

	sys := whatsapp.ParsedMessage{ID: "wamid.bsuid.sys", Type: "system", SystemType: "user_changed_user_id", SystemPreviousUserID: "CO.100", SystemNewUserID: "CO.200"}
	if err := ingestWhatsAppMessage(t.Context(), app, inboxID, sys); err != nil {
		t.Fatalf("applying user id change: %v", err)
	}
	if got := contactFor("CO.200"); got != contactID {
		t.Fatalf("new user id linked to contact %d, want %d", got, contactID)
	}

	// Replies go to the phone number, which works from any business portfolio, even though the BSUID was linked first.
	if to, err := app.user.GetChannelIdentity(contactID, "whatsapp"); err != nil || to != "573001112233" {
		t.Fatalf("outbound identity = %q, %v; want the phone number", to, err)
	}

	// A number change regenerates the BSUID too. Applying it twice (a redelivery) must leave both transitions done.
	numChange := whatsapp.ParsedMessage{ID: "wamid.bsuid.num", Type: "system", SystemType: "user_changed_number",
		From: "573001112233", SystemNewWAID: "573009998877", SystemPreviousUserID: "CO.200", SystemNewUserID: "CO.300"}
	for range 2 {
		if err := ingestWhatsAppMessage(t.Context(), app, inboxID, numChange); err != nil {
			t.Fatalf("applying number change: %v", err)
		}
	}
	for _, identifier := range []string{"573009998877", "CO.300"} {
		if got := contactFor(identifier); got != contactID {
			t.Fatalf("%s linked to contact %d, want %d", identifier, got, contactID)
		}
	}
	for _, retired := range []string{"573001112233", "CO.200"} {
		if _, err := app.user.GetContactIDByChannelIdentity("whatsapp", retired); err == nil {
			t.Fatalf("%s still resolves after the number change", retired)
		}
	}

	// A contact stored under only one of the old identifiers still picks up both new ones.
	for _, tc := range []struct{ name, from, fromUserID, newWAID, oldUserID, newUserID string }{
		{"phone only", "573004440000", "", "573004440001", "CO.400", "CO.500"},
		{"bsuid only", "", "CO.600", "573006660001", "CO.600", "CO.700"},
	} {
		ingest("wamid.legacy."+tc.name, tc.from, tc.fromUserID)
		legacyID := contactFor(firstNonEmpty(tc.from, tc.fromUserID))
		ev := whatsapp.ParsedMessage{ID: "wamid.legacy.sys." + tc.name, Type: "system", SystemType: "user_changed_number",
			From: firstNonEmpty(tc.from, "573006660000"), SystemNewWAID: tc.newWAID, SystemPreviousUserID: tc.oldUserID, SystemNewUserID: tc.newUserID}
		if err := ingestWhatsAppMessage(t.Context(), app, inboxID, ev); err != nil {
			t.Fatalf("%s: applying number change: %v", tc.name, err)
		}
		for _, identifier := range []string{tc.newWAID, tc.newUserID} {
			if got := contactFor(identifier); got != legacyID {
				t.Fatalf("%s: %s linked to contact %d, want %d", tc.name, identifier, got, legacyID)
			}
		}
	}

	applyChange := func(name, from, newWAID, oldUserID, newUserID string) {
		t.Helper()
		ev := whatsapp.ParsedMessage{ID: "wamid.change." + name, Type: "system", SystemType: "user_changed_number",
			From: from, SystemNewWAID: newWAID, SystemPreviousUserID: oldUserID, SystemNewUserID: newUserID}
		if err := ingestWhatsAppMessage(t.Context(), app, inboxID, ev); err != nil {
			t.Fatalf("%s: applying number change: %v", name, err)
		}
	}

	// The new number already belongs to another contact. The event still belongs to the contact holding the old number.
	ingest("wamid.taken.1", "573007770000", "")
	ingest("wamid.taken.2", "573007770001", "")
	ownerID, otherID := contactFor("573007770000"), contactFor("573007770001")
	applyChange("taken", "573007770000", "573007770001", "CO.800", "CO.801")
	if got := contactFor("CO.801"); got != ownerID {
		t.Fatalf("new user id linked to contact %d, want the old number's contact %d", got, ownerID)
	}
	if contactFor("573007770000") != ownerID || contactFor("573007770001") != otherID {
		t.Fatal("a conflicting number change must leave both numbers where they were")
	}

	// A message from the new number (same BSUID) arrived before the event, so the contact already holds both numbers. The retired one must go.
	ingest("wamid.early.1", "573008880000", "CO.900")
	earlyID := contactFor("CO.900")
	ingest("wamid.early.2", "573008880001", "CO.900")
	applyChange("early", "573008880000", "573008880001", "", "")
	if _, err := app.user.GetContactIDByChannelIdentity("whatsapp", "573008880000"); err == nil {
		t.Fatal("the retired number still resolves")
	}
	if to, err := app.user.GetChannelIdentity(earlyID, "whatsapp"); err != nil || to != "573008880001" {
		t.Fatalf("outbound identity = %q, %v; want the new number", to, err)
	}
}

// Redelivering a message without an id or sender cannot fix it, so it must not keep the stream entry pending.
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

func TestWhatsAppSenderIdentities(t *testing.T) {
	cases := []struct {
		from, fromUserID string
		want             []string
		lockKey          string
	}{
		{"919876543210", "", []string{"919876543210"}, "919876543210"},
		{"", "CO.100", []string{"CO.100"}, "CO.100"},
		{"919876543210", "IN.100", []string{"919876543210", "IN.100"}, "IN.100"},
		{"", "", nil, ""},
	}
	for _, c := range cases {
		m := whatsapp.ParsedMessage{From: c.from, FromUserID: c.fromUserID}
		if got := whatsAppSenderIdentities(m); !slices.Equal(got, c.want) {
			t.Errorf("whatsAppSenderIdentities(%q, %q) = %v, want %v", c.from, c.fromUserID, got, c.want)
		}
		if got := whatsAppSenderLockKey(m); got != c.lockKey {
			t.Errorf("whatsAppSenderLockKey(%q, %q) = %q, want %q", c.from, c.fromUserID, got, c.lockKey)
		}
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

// newWhatsAppIngestApp wires the user and conversation managers ingestWhatsAppMessage needs.
func newWhatsAppIngestApp(t *testing.T) (*App, *sqlx.DB) {
	t.Helper()
	app, db := newInboxApp(t)
	var err error
	app.user, err = user.New(app.i18n, user.Opts{DB: db, Lo: app.lo})
	if err != nil {
		t.Fatal(err)
	}
	app.conversation, err = conversation.New(
		nil, /** wsHub **/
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
		nil, /** webhook **/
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
