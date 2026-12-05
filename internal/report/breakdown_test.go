package report

import (
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/report/models"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/zerodha/logf"
)

func TestBreakdown(t *testing.T) {
	db := testutil.NewDB(t, "report_breakdown")
	lo := logf.New(logf.Opts{})
	m, err := New(Opts{DB: db, Lo: &lo, I18n: testutil.NewI18n(t)})
	if err != nil {
		t.Fatal(err)
	}
	get := func(query string, args ...any) int64 {
		t.Helper()
		var id int64
		if err := db.Get(&id, query, args...); err != nil {
			t.Fatal(err)
		}
		return id
	}
	contact := get(`INSERT INTO users (type, first_name, last_name) VALUES ('contact', 'Cliente', '') RETURNING id`)
	ana := get(`INSERT INTO users (type, first_name, last_name, email) VALUES ('agent', 'Ana', 'Ruiz', 'ana.breakdown@example.com') RETURNING id`)
	team := get(`INSERT INTO teams (name, conversation_assignment_type) VALUES ('Ventas', 'Manual') RETURNING id`)
	inbox := get(`INSERT INTO inboxes (name, channel) VALUES ('Soporte', 'livechat') RETURNING id`)
	tagA := get(`INSERT INTO tags (name) VALUES ('factura') RETURNING id`)
	tagB := get(`INSERT INTO tags (name) VALUES ('envio') RETURNING id`)
	openStatus := get(`SELECT id FROM conversation_statuses WHERE category = 'open' LIMIT 1`)
	resolvedStatus := get(`SELECT id FROM conversation_statuses WHERE category = 'resolved' LIMIT 1`)

	now := time.Now()
	conv := func(agent, team any, status int64, created time.Time, firstReply, resolved any) int64 {
		t.Helper()
		return get(`INSERT INTO conversations (contact_id, inbox_id, assigned_user_id, assigned_team_id, status_id, created_at, first_reply_at, resolved_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`, contact, inbox, agent, team, status, created, firstReply, resolved)
	}
	// Ana: one resolved after 2 hours with a first reply after 10 minutes, one still open.
	c1 := conv(ana, team, resolvedStatus, now.Add(-3*time.Hour), now.Add(-3*time.Hour+10*time.Minute), now.Add(-time.Hour))
	c2 := conv(ana, nil, openStatus, now.Add(-30*time.Minute), nil, nil)
	// Unassigned, open.
	conv(nil, nil, openStatus, now.Add(-time.Hour), nil, nil)
	// Resolved long ago: outside the range, and not open.
	conv(ana, team, resolvedStatus, now.AddDate(0, 0, -60), nil, now.AddDate(0, 0, -59))

	if _, err := db.Exec(`INSERT INTO conversation_tags (conversation_id, tag_id) VALUES ($1, $2), ($1, $3), ($4, $2)`, c1, tagA, tagB, c2); err != nil {
		t.Fatal(err)
	}
	msg := func(c int64, typ, status string, private bool) {
		t.Helper()
		if _, err := db.Exec(`INSERT INTO conversation_messages (type, status, private, conversation_id, content, sender_id, sender_type)
			VALUES ($1, $2, $3, $4, 'hola', $5, $6)`, typ, status, private, c, ana, map[string]string{"incoming": "contact", "outgoing": "agent"}[typ]); err != nil {
			t.Fatal(err)
		}
	}
	msg(c1, "outgoing", "sent", false)
	msg(c1, "outgoing", "sent", false)
	msg(c1, "outgoing", "sent", true)    // Private notes are not replies.
	msg(c2, "outgoing", "failed", false) // Nor are failed sends.
	msg(c2, "outgoing", "sent", false)
	if _, err := db.Exec(`INSERT INTO csat_responses (conversation_id, rating) VALUES ($1, 4), ($2, 0)`, c1, c2); err != nil {
		t.Fatal(err)
	}

	byID := func(groupBy string) map[int64]models.BreakdownRow {
		t.Helper()
		rows, err := m.GetBreakdown(groupBy, 7, "UTC")
		if err != nil {
			t.Fatal(err)
		}
		out := map[int64]models.BreakdownRow{}
		for _, r := range rows {
			out[r.ID] = r
		}
		return out
	}

	agents := byID(GroupByAgent)
	a := agents[ana]
	if a.Name != "Ana Ruiz" || a.Conversations != 2 || a.Resolved != 1 || a.Open != 1 || a.Replies != 3 {
		t.Fatalf("agent row: %+v", a)
	}
	if a.AvgFirstResponseSeconds != 600 || a.AvgResolutionSeconds != 7200 {
		t.Fatalf("agent times: %+v", a)
	}
	if a.CSATAverage != 4 || a.CSATResponses != 1 {
		t.Fatalf("agent csat: %+v", a)
	}
	if u := agents[0]; u.Conversations != 1 || u.Open != 1 {
		t.Fatalf("unassigned row: %+v", u)
	}

	teams := byID(GroupByTeam)
	if r := teams[team]; r.Name != "Ventas" || r.Conversations != 1 || r.Resolved != 1 || r.Replies != 2 {
		t.Fatalf("team row: %+v", r)
	}
	if r := teams[0]; r.Conversations != 2 || r.Open != 2 || r.Replies != 1 {
		t.Fatalf("no team row: %+v", r)
	}

	inboxes := byID(GroupByInbox)
	if r := inboxes[inbox]; r.Conversations != 3 || r.Resolved != 1 || r.Open != 2 || r.Replies != 3 {
		t.Fatalf("inbox row: %+v", r)
	}
	if _, ok := inboxes[0]; ok {
		t.Fatal("inboxes have no unassigned row")
	}

	tags := byID(GroupByTag)
	if r := tags[tagA]; r.Conversations != 2 || r.Replies != 3 || r.CSATResponses != 1 {
		t.Fatalf("tag factura: %+v", r)
	}
	if r := tags[tagB]; r.Conversations != 1 || r.Replies != 2 || r.Open != 0 {
		t.Fatalf("tag envio: %+v", r)
	}

	if _, err := m.GetBreakdown("contact", 7, "UTC"); err == nil {
		t.Fatal("unknown grouping should be rejected")
	}
}
