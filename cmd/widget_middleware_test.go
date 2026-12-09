package main

import (
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/inbox"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/abhinavxd/libredesk/internal/user"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/zerodha/fastglue"
	"github.com/zerodha/logf"
)

func TestWidgetAuthMergesVerifiedContactVisitorHistory(t *testing.T) {
	db := testutil.NewDB(t, "widget_portal_handoff")
	lo := logf.New(logf.Opts{})
	lcl := testutil.NewI18n(t)
	inboxes, err := inbox.New(&lo, db, lcl, "01234567890123456789012345678901")
	if err != nil {
		t.Fatal(err)
	}
	users, err := user.New(lcl, user.Opts{DB: db, Lo: &lo})
	if err != nil {
		t.Fatal(err)
	}
	mr := miniredis.RunT(t)
	rd := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { rd.Close() })
	app := &App{inbox: inboxes, user: users, redis: rd, lo: &lo, i18n: lcl}
	var inboxID int
	var inboxUUID string
	if err := db.QueryRow(`INSERT INTO inboxes (name, channel, "from") VALUES ('Portal chat', 'livechat', '') RETURNING id, uuid`).Scan(&inboxID, &inboxUUID); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name            string
		externalID      string
		bearerIsVisitor bool
		wantMerge       bool
	}{
		{name: "portal email contact", wantMerge: true},
		{name: "JWT contact", externalID: "external-contact", wantMerge: true},
		{name: "anonymous bearer", bearerIsVisitor: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var contactID, visitorID, conversationID int
			contactType := "contact"
			if tc.bearerIsVisitor {
				contactType = "visitor"
			}
			if err := db.Get(&contactID, `INSERT INTO users (type, first_name, last_name) VALUES ($1, 'Signed in', '') RETURNING id`, contactType); err != nil {
				t.Fatal(err)
			}
			if err := db.Get(&visitorID, `INSERT INTO users (type, first_name, last_name) VALUES ('visitor', 'Anonymous', '') RETURNING id`); err != nil {
				t.Fatal(err)
			}
			if err := db.Get(&conversationID, `INSERT INTO conversations (contact_id, inbox_id, status_id) VALUES ($1, $2, (SELECT id FROM conversation_statuses WHERE name = 'Open')) RETURNING id`, visitorID, inboxID); err != nil {
				t.Fatal(err)
			}
			bearer, err := generateSessionToken(app, contactID, inboxID, tc.bearerIsVisitor, tc.externalID, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			visitorToken, err := generateSessionToken(app, visitorID, inboxID, true /** isVisitor **/, "" /** externalUserID **/, time.Hour)
			if err != nil {
				t.Fatal(err)
			}
			check := func() *fastglue.Request {
				r := request("http://localhost/api/v1/widget/chat/conversations", "" /** ifNoneMatch **/)
				r.Context = app
				r.RequestCtx.Request.Header.Set(hdrWidgetInboxID, inboxUUID)
				r.RequestCtx.Request.Header.Set("Authorization", "Bearer "+bearer)
				r.RequestCtx.Request.Header.Set(hdrWidgetVisitorToken, visitorToken)
				called := false
				if err := widgetAuth(func(r *fastglue.Request) error {
					called = true
					return r.SendEnvelope(true)
				})(r); err != nil {
					t.Fatal(err)
				}
				if !called {
					t.Fatalf("authenticated handler did not run: %s", r.RequestCtx.Response.Body())
				}
				return r
			}
			r := check()
			if got := string(r.RequestCtx.Response.Header.Peek(hdrClearVisitorToken)) == "true"; got != tc.wantMerge {
				t.Fatalf("visitor cookie cleared = %v, want %v", got, tc.wantMerge)
			}
			wantOwner := visitorID
			if tc.wantMerge {
				wantOwner = contactID
			}
			var owner int
			if err := db.Get(&owner, `SELECT contact_id FROM conversations WHERE id = $1`, conversationID); err != nil || owner != wantOwner {
				t.Fatalf("conversation owner = %d, want %d: %v", owner, wantOwner, err)
			}
			if tc.wantMerge {
				if rd.Exists(t.Context(), widgetSessionPrefix+visitorToken).Val() != 0 {
					t.Fatal("claimed visitor token remains usable")
				}
			}
		})
	}
}
