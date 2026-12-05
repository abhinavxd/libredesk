package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/conversation"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	metaChannel "github.com/abhinavxd/libredesk/internal/inbox/channel/meta"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/abhinavxd/libredesk/internal/user"
	"github.com/abhinavxd/libredesk/internal/ws"
	"github.com/alicebob/miniredis/v2"
	"github.com/jmoiron/sqlx"
	"github.com/redis/go-redis/v9"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
)

func newMetaTestApp(t *testing.T) (*App, *sqlx.DB) {
	t.Helper()
	app, db := newInboxApp(t)
	var err error
	app.ctx = context.Background()
	app.user, err = user.New(app.i18n, user.Opts{DB: db, Lo: app.lo})
	if err != nil {
		t.Fatal(err)
	}
	app.conversation, err = conversation.New(ws.NewHub(app.lo, nil), app.i18n, nil, nil, nil, app.inbox, app.user, nil, nil, nil, nil, nil, nil, nil, nil, conversation.Opts{DB: db, Lo: app.lo})
	if err != nil {
		t.Fatal(err)
	}

	// Meta answers profile lookups with a name.
	graph := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"first_name":"Ana","last_name":"López","name":"Ana López","username":"ana.lopez"}`))
	}))
	t.Cleanup(graph.Close)
	old := ko.String("meta.api_url")
	if err := ko.Set("meta.api_url", graph.URL); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ko.Set("meta.api_url", old) })

	// The full pipeline (attachments, automations, webhooks) is tested in the conversation
	// package; here the message is only inserted.
	store := storeMetaMessage
	storeMetaMessage = func(app *App, msg cmodels.Message, _ bool) error {
		_, err := db.Exec(`INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, content, text_content, content_type, source_id)
			VALUES ($1, $2, 'contact', 'incoming', 'received', $3, $3, 'text', $4)`, msg.ConversationID, msg.SenderID, msg.Content, msg.SourceID)
		return err
	}
	t.Cleanup(func() { storeMetaMessage = store })
	return app, db
}

func createMetaInbox(t *testing.T, app *App, channel string, cfg metaChannel.Config) imodels.Inbox {
	t.Helper()
	raw, _ := json.Marshal(cfg)
	inb, err := app.inbox.Create(imodels.Inbox{Channel: channel, Name: channel + " " + cfg.PageID, Enabled: true, Config: raw})
	if err != nil {
		t.Fatal(err)
	}
	return inb
}

func metaRequest(app *App, method string, inboxID int, body []byte, secret string) *fastglue.Request {
	ctx := &fasthttp.RequestCtx{}
	ctx.Request.Header.SetMethod(method)
	ctx.SetUserValue("inbox_id", strconv.Itoa(inboxID))
	if body != nil {
		ctx.Request.SetBody(body)
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		ctx.Request.Header.Set("X-Hub-Signature-256", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	return &fastglue.Request{RequestCtx: ctx, Context: app}
}

func metaMessage(object, accountID, sender, mid, text string) []byte {
	ev := map[string]any{"sender": map[string]string{"id": sender}, "recipient": map[string]string{"id": accountID}, "timestamp": 1700000000000,
		"message": map[string]any{"mid": mid, "text": text}}
	b, _ := json.Marshal(map[string]any{"object": object, "entry": []any{map[string]any{"id": accountID, "time": 1700000000000, "messaging": []any{ev}}}})
	return b
}

func TestMetaWebhookVerification(t *testing.T) {
	app, _ := newMetaTestApp(t)
	inb := createMetaInbox(t, app, metaChannel.ChannelMessenger, metaChannel.Config{PageID: "111", AccessToken: "tok", AppSecret: "sec", VerifyToken: "vt-1"})
	verify := handleMetaWebhookVerify(metaChannel.ChannelMessenger)
	for _, tc := range []struct {
		token string
		code  int
	}{{"vt-1", 200}, {"wrong", 403}, {"", 403}} {
		r := metaRequest(app, "GET", inb.ID, nil, "")
		r.RequestCtx.QueryArgs().Set("hub.mode", "subscribe")
		r.RequestCtx.QueryArgs().Set("hub.verify_token", tc.token)
		r.RequestCtx.QueryArgs().Set("hub.challenge", "42")
		_ = verify(r)
		if got := r.RequestCtx.Response.StatusCode(); got != tc.code {
			t.Errorf("token %q: HTTP %d", tc.token, got)
		}
		if tc.code == 200 && string(r.RequestCtx.Response.Body()) != "42" {
			t.Errorf("challenge not echoed: %s", r.RequestCtx.Response.Body())
		}
	}
	// The Instagram URL of a Messenger inbox does not answer.
	r := metaRequest(app, "GET", inb.ID, nil, "")
	r.RequestCtx.QueryArgs().Set("hub.mode", "subscribe")
	r.RequestCtx.QueryArgs().Set("hub.verify_token", "vt-1")
	_ = handleMetaWebhookVerify(metaChannel.ChannelInstagram)(r)
	if r.RequestCtx.Response.StatusCode() != 404 {
		t.Errorf("instagram url of a messenger inbox: HTTP %d", r.RequestCtx.Response.StatusCode())
	}
}

func TestMetaWebhookStoresMessagesOnce(t *testing.T) {
	app, db := newMetaTestApp(t)
	inb := createMetaInbox(t, app, metaChannel.ChannelMessenger, metaChannel.Config{PageID: "111", AccessToken: "tok", AppSecret: "sec"})
	// Another page of the same Meta app: its events reach the first inbox's URL.
	other := createMetaInbox(t, app, metaChannel.ChannelMessenger, metaChannel.Config{PageID: "222", AccessToken: "tok2", AppSecret: "sec"})
	// A page of a different app is not reachable through it.
	foreign := createMetaInbox(t, app, metaChannel.ChannelMessenger, metaChannel.Config{PageID: "333", AccessToken: "tok3", AppSecret: "other-app"})
	handle := handleMetaWebhookEvent(metaChannel.ChannelMessenger)

	post := func(body []byte, secret string) int {
		r := metaRequest(app, "POST", inb.ID, body, secret)
		_ = handle(r)
		return r.RequestCtx.Response.StatusCode()
	}
	count := func(inboxID int) int {
		var n int
		if err := db.Get(&n, `SELECT COUNT(*) FROM conversation_messages m JOIN conversations c ON c.id = m.conversation_id WHERE c.inbox_id = $1 AND m.type = 'incoming'`, inboxID); err != nil {
			t.Fatal(err)
		}
		return n
	}

	if code := post(metaMessage("page", "111", "psid-1", "m.1", "Hola"), "forged"); code != 403 {
		t.Fatalf("forged signature: HTTP %d", code)
	}
	for range 2 {
		if code := post(metaMessage("page", "111", "psid-1", "m.1", "Hola"), "sec"); code != 200 {
			t.Fatalf("HTTP %d", code)
		}
	}
	if n := count(inb.ID); n != 1 {
		t.Fatalf("%d messages after a redelivery", n)
	}
	var name, content, identity string
	if err := db.QueryRow(`SELECT u.first_name || ' ' || u.last_name, m.content, ci.identifier FROM conversation_messages m
		JOIN users u ON u.id = m.sender_id JOIN contact_channel_identities ci ON ci.contact_id = u.id AND ci.channel = 'messenger'
		WHERE m.source_id = 'messenger:m.1'`).Scan(&name, &content, &identity); err != nil {
		t.Fatal(err)
	}
	if name != "Ana López" || content != "Hola" || identity != "psid-1" {
		t.Fatalf("got %q %q %q", name, content, identity)
	}

	// Echoes of the page's own replies, button taps and other pages.
	echo := metaMessage("page", "111", "111", "m.2", "reply from the page")
	if post(echo, "sec") != 200 || count(inb.ID) != 1 {
		t.Fatal("an echo was stored")
	}
	postback, _ := json.Marshal(map[string]any{"object": "page", "entry": []any{map[string]any{"id": "111", "messaging": []any{map[string]any{
		"sender": map[string]string{"id": "psid-1"}, "recipient": map[string]string{"id": "111"}, "timestamp": 1700000001000,
		"postback": map[string]string{"mid": "m.3", "title": "Ver pedidos", "payload": "ORDERS"}}}}}})
	if post(postback, "sec") != 200 || count(inb.ID) != 2 {
		t.Fatal("a button tap was not stored")
	}
	if post(metaMessage("page", "222", "psid-9", "m.4", "Otra página"), "sec") != 200 || count(other.ID) != 1 {
		t.Fatal("an event of another page of the same app was not routed to its inbox")
	}
	if post(metaMessage("page", "333", "psid-9", "m.5", "Otra app"), "sec") != 200 || count(foreign.ID) != 0 {
		t.Fatal("an event was routed to an inbox of another app")
	}
	if post(metaMessage("instagram", "111", "psid-1", "m.6", "ig"), "sec") != 200 || count(inb.ID) != 2 {
		t.Fatal("an instagram event was stored in a messenger inbox")
	}
}

func TestMetaWebhookQueuedDelivery(t *testing.T) {
	app, db := newMetaTestApp(t)
	mr := miniredis.RunT(t)
	app.redis = redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = app.redis.Close() })
	inb := createMetaInbox(t, app, metaChannel.ChannelMessenger, metaChannel.Config{PageID: "111", AccessToken: "tok", AppSecret: "sec"})

	// Accepted while no worker runs: the delivery waits in Redis.
	q, err := newInboundQueue(app)
	if err != nil {
		t.Fatal(err)
	}
	app.inboundQueue = q
	r := metaRequest(app, "POST", inb.ID, metaMessage("page", "111", "psid-1", "m.q1", "En cola"), "sec")
	_ = handleMetaWebhookEvent(metaChannel.ChannelMessenger)(r)
	if code := r.RequestCtx.Response.StatusCode(); code != 200 {
		t.Fatalf("HTTP %d", code)
	}
	count := func() int {
		var n int
		if err := db.Get(&n, `SELECT COUNT(*) FROM conversation_messages WHERE source_id = 'messenger:m.q1'`); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := count(); n != 0 {
		t.Fatalf("stored before a worker ran: %d", n)
	}
	if n, _ := app.redis.XLen(context.Background(), inboundStream).Result(); n != 1 {
		t.Fatalf("stream length %d, want 1", n)
	}

	// A worker started later, as after a restart, stores it.
	go q.Run()
	t.Cleanup(q.Close)
	deadline := time.Now().Add(10 * time.Second)
	for count() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("queued delivery was not processed")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if n := count(); n != 1 {
		t.Fatalf("%d messages", n)
	}
}
