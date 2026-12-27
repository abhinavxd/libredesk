package main

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/inbox"
	"github.com/abhinavxd/libredesk/internal/inbox/channel/livechat"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/abhinavxd/libredesk/internal/user"
	"github.com/alicebob/miniredis/v2"
	"github.com/fasthttp/websocket"
	"github.com/redis/go-redis/v9"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"github.com/zerodha/logf"
)

func TestWidgetWSClosesAfterJoinLimit(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	lo := logf.New(logf.Opts{})
	app := &App{lo: &lo}
	server := &fasthttp.Server{Handler: func(ctx *fasthttp.RequestCtx) {
		_ = handleWidgetWS(&fastglue.Request{RequestCtx: ctx, Context: app})
	}}
	go server.Serve(listener)
	t.Cleanup(func() { server.Shutdown() })
	conn, _, err := websocket.DefaultDialer.Dial("ws://"+listener.Addr().String()+"/widget/ws", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	join := WidgetMessage{Type: WidgetMsgTypeJoin, Data: json.RawMessage(`[]`)}
	for range wsMaxJoinsPerConn {
		if err := conn.WriteJSON(join); err != nil {
			t.Fatal(err)
		}
		conn.SetReadDeadline(time.Now().Add(time.Second))
		var msg WidgetMessage
		if err := conn.ReadJSON(&msg); err != nil || msg.Type != WidgetMsgTypeError {
			t.Fatalf("expected rejected join, type=%q err=%v", msg.Type, err)
		}
	}
	conn.WriteJSON(join)
	conn.SetReadDeadline(time.Now().Add(time.Second))
	if _, _, err := conn.ReadMessage(); !websocket.IsCloseError(err, websocket.ClosePolicyViolation) {
		t.Fatalf("expected policy violation close after join limit, got %v", err)
	}
}

func TestPortalLogoutStopsOpenChat(t *testing.T) {
	db := testutil.NewDB(t, "portal_widget_ws")
	lo := logf.New(logf.Opts{Writer: io.Discard})
	lang := testutil.NewI18n(t)
	users, err := user.New(lang, user.Opts{DB: db, Lo: &lo})
	if err != nil {
		t.Fatal(err)
	}
	inboxes, err := inbox.New(&lo, db, lang, "01234567890123456789012345678901")
	if err != nil {
		t.Fatal(err)
	}
	var (
		contact, inboxID int
		inboxUUID        string
	)
	if err := db.Get(&contact, `INSERT INTO users (type, first_name, last_name, email) VALUES ('contact', 'Customer', '', 'customer@example.test') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(`INSERT INTO inboxes (name, channel, "from", config) VALUES ('Chat', 'livechat', '', '{}') RETURNING id, uuid`).Scan(&inboxID, &inboxUUID); err != nil {
		t.Fatal(err)
	}
	chat, err := livechat.New(nil /** store **/, nil /** userStore **/, livechat.Opts{ID: inboxID, Lo: &lo})
	if err != nil {
		t.Fatal(err)
	}
	inboxes.Register(chat)
	rd := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	t.Cleanup(func() { rd.Close() })
	app := &App{user: users, inbox: inboxes, redis: rd, lo: &lo}

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := &fasthttp.Server{Handler: func(ctx *fasthttp.RequestCtx) {
		_ = handleWidgetWS(&fastglue.Request{RequestCtx: ctx, Context: app})
	}}
	go server.Serve(listener)
	t.Cleanup(func() { server.Shutdown() })

	read := func(conn *websocket.Conn) (string, error) {
		conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		var msg WidgetMessage
		err := conn.ReadJSON(&msg)
		return msg.Type, err
	}
	join := func(token string) *websocket.Conn {
		t.Helper()
		conn, _, err := websocket.DefaultDialer.Dial("ws://"+listener.Addr().String()+"/widget/ws", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		if err := conn.WriteJSON(WidgetMessage{Type: WidgetMsgTypeJoin, Token: token, Data: json.RawMessage(`{"inbox_id":"` + inboxUUID + `"}`)}); err != nil {
			t.Fatal(err)
		}
		if got, err := read(conn); err != nil || got != WidgetMsgTypeJoined {
			t.Fatalf("join = %q, %v", got, err)
		}
		return conn
	}
	chatToken := func() string {
		t.Helper()
		token, err := generateSessionToken(app, contact, inboxID, "" /** externalUserID **/, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		return token
	}

	portalToken, err := createPortalSession(app, contact, "customer@example.test", portalViaCode)
	if err != nil {
		t.Fatal(err)
	}
	portalChatToken := chatToken()
	if err := rd.HSet(t.Context(), widgetSessionPrefix+portalChatToken, widgetSessionPortalField, portalToken).Err(); err != nil {
		t.Fatal(err)
	}
	portalChat, separateChat := join(portalChatToken), join(chatToken())

	chat.BroadcastMessageToClients("" /** conversationUUID **/, contact, "before logout")
	for name, conn := range map[string]*websocket.Conn{"portal": portalChat, "separate": separateChat} {
		if got, err := read(conn); err != nil || got != "new_message" {
			t.Fatalf("%s chat before logout = %q, %v", name, got, err)
		}
	}

	if err := deletePortalSession(app, portalToken); err != nil {
		t.Fatal(err)
	}
	chat.BroadcastMessageToClients("" /** conversationUUID **/, contact, "after logout")
	if got, err := read(separateChat); err != nil || got != "new_message" {
		t.Fatalf("portal logout stopped a separate chat login: %q, %v", got, err)
	}
	got, err := read(portalChat)
	if err == nil {
		t.Fatalf("open portal chat received %q after logout", got)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		t.Fatal("open portal chat stayed connected after logout")
	}
}
