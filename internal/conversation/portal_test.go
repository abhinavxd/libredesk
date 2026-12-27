package conversation

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/attachment"
	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/csat"
	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/envelope"
	mmodels "github.com/abhinavxd/libredesk/internal/media/models"
	"github.com/abhinavxd/libredesk/internal/template"
	"github.com/abhinavxd/libredesk/internal/testutil"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/abhinavxd/libredesk/internal/ws"
	"github.com/jmoiron/sqlx"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

type portalPoolProbeMedia struct {
	mediaStore
	db      *sqlx.DB
	uploads int
}

// UploadAndInsert checks that attachment SQL can obtain the only pooled connection before failing the upload.
func (m *portalPoolProbeMedia) UploadAndInsert(string, string, string, null.String, null.Int, io.ReadSeeker, int, null.String, []byte, bool) (mmodels.Media, error) {
	m.uploads++
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var result int
	if err := m.db.GetContext(ctx, &result, `SELECT 1`); err != nil {
		return mmodels.Media{}, fmt.Errorf("attachment SQL could not obtain a connection: %w", err)
	}
	return mmodels.Media{}, fmt.Errorf("forced upload failure after obtaining a connection")
}

func TestPortalReplyCCPreservesRecipientChanges(t *testing.T) {
	m := newPortalTestManager(t)
	var inboxID, contactID, conversationID, otherID int
	if err := m.db.Get(&inboxID, `INSERT INTO inboxes (name, channel) VALUES ('Support', 'email') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := m.db.Get(&contactID, `INSERT INTO users (type, first_name, last_name, email) VALUES ('contact', 'Customer', '', 'customer@example.test') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []*int{&conversationID, &otherID} {
		if err := m.db.Get(id, `INSERT INTO conversations (contact_id, inbox_id, status_id) VALUES ($1, $2, (SELECT id FROM conversation_statuses WHERE name = 'Open')) RETURNING id`, contactID, inboxID); err != nil {
			t.Fatal(err)
		}
	}
	insert := func(kind, meta string) {
		t.Helper()
		sender, status := "contact", "received"
		if kind == "outgoing" {
			sender, status = "agent", "sent"
		}
		m.db.MustExec(`INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, content_type, content, meta)
			VALUES ($1, $2, $3, $4, $5, 'text', 'Reply', $6::jsonb)`, conversationID, contactID, sender, kind, status, meta)
	}
	check := func(want []string) {
		t.Helper()
		got, err := m.GetPortalReplyCC(conversationID)
		if err != nil || !slices.Equal(got, want) {
			t.Fatalf("portal reply CC = %v, %v, want %v", got, err, want)
		}
	}
	insert("incoming", `{"cc":["original@example.test"]}`)
	insert("incoming", `{}`)
	m.db.MustExec(`INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, content_type, content, private, meta)
		VALUES ($1, $2, 'agent', 'outgoing', 'sent', 'text', 'Private note', true, '{"cc":["private@example.test"]}')`, conversationID, contactID)
	insert("outgoing", `{"cc":["automated@example.test"],"is_automated":true}`)
	m.db.MustExec(`INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, content_type, content, meta)
		VALUES ($1, $2, 'contact', 'incoming', 'received', 'text', 'Other ticket', '{"cc":["other@example.test"]}')`, otherID, contactID)
	check([]string{"original@example.test"})

	insert("outgoing", `{"to":["customer@example.test"],"cc":["updated@example.test"]}`)
	insert("incoming", `{}`)
	check([]string{"updated@example.test"})

	insert("outgoing", `{"to":["customer@example.test"]}`)
	insert("incoming", `{}`)
	check(nil)
	insert("incoming", `{"from":["customer@example.test"],"cc":null}`)
	check(nil)

	m.db.MustExec(`INSERT INTO inbox_email_addresses (inbox_id, email, kind) VALUES ($1, 'support@example.test', 'primary')`, inboxID)
	insert("incoming", `{"from":["customer@example.test"],"to":["support+conv-13216cf7-6626-4b0d-a938-46ce65a20701@example.test","partner@example.test"],"cc":[]}`)
	check([]string{"partner@example.test"})
	insert("incoming", `{"from":["colleague@example.test"],"to":["support@example.test"],"cc":["Customer@example.test","partner@example.test"]}`)
	insert("incoming", `{}`)
	check([]string{"partner@example.test", "colleague@example.test"})
	insert("incoming", `{"from":["webform@example.test"],"contact_address":"customer@example.test","to":["support@example.test"],"cc":["partner@example.test"]}`)
	check([]string{"partner@example.test"})
}

func TestGetContactPortalConversations(t *testing.T) {
	m := newPortalTestManager(t)

	var inboxID, contactID, otherContactID int
	m.db.QueryRow(`INSERT INTO inboxes (name, channel) VALUES ('Support', 'email') RETURNING id`).Scan(&inboxID)
	m.db.QueryRow(`INSERT INTO users (type, first_name, email) VALUES ('contact', 'A', 'a@example.com') RETURNING id`).Scan(&contactID)
	m.db.QueryRow(`INSERT INTO users (type, first_name, email) VALUES ('contact', 'B', 'b@example.com') RETURNING id`).Scan(&otherContactID)

	// Default seeded statuses: Open (open), Snoozed (waiting), Resolved (resolved), Closed (resolved).
	statusID := func(name string) int {
		var id int
		m.db.QueryRow(`SELECT id FROM conversation_statuses WHERE name = $1`, name).Scan(&id)
		return id
	}

	now := time.Now()
	insert := func(contact, status int, subject string, lastInteractionAt time.Time, lastSender string) {
		var sender any
		if lastSender != "" {
			sender = lastSender
		}
		if _, err := m.db.Exec(`
			INSERT INTO conversations (contact_id, inbox_id, status_id, subject, last_interaction, last_interaction_at, last_interaction_sender)
			VALUES ($1, $2, $3, $4, 'hi', $5, $6)`,
			contact, inboxID, status, subject, lastInteractionAt, sender); err != nil {
			t.Fatalf("inserting conversation: %v", err)
		}
	}

	insert(contactID, statusID("Open"), "open ticket", now.Add(-1*time.Hour), "contact")
	insert(contactID, statusID("Snoozed"), "snoozed ticket", now.Add(-2*time.Hour), "agent")
	insert(contactID, statusID("Resolved"), "resolved ticket", now.Add(-3*time.Hour), "agent")
	insert(contactID, statusID("Closed"), "closed ticket", now.Add(-4*time.Hour), "agent")
	insert(otherContactID, statusID("Open"), "other contact ticket", now, "contact")

	m.db.MustExec(`UPDATE conversations SET last_message = 'private note', last_message_sender = 'agent', last_message_at = $1 WHERE contact_id = $2`, now, contactID)

	// All conversations of the contact, newest activity first, never another contact's.
	all, total, err := m.GetContactPortalConversations(contactID, "", "" /** search **/, 1, 10)
	if err != nil {
		t.Fatalf("fetching all: %v", err)
	}
	if total != 4 || len(all) != 4 {
		t.Fatalf("want 4 conversations, got total=%d len=%d", total, len(all))
	}
	if all[0].Subject.String != "open ticket" || all[3].Subject.String != "closed ticket" {
		t.Errorf("wrong order: first=%q last=%q", all[0].Subject.String, all[3].Subject.String)
	}
	if all[0].LastInteractionSender.String != "contact" || all[0].LastInteractionAt.Time.Sub(now.Add(-time.Hour)).Abs() > time.Microsecond {
		t.Errorf("private note changed the public interaction: %+v", all[0])
	}

	for _, c := range all {
		if c.Subject.String == "other contact ticket" {
			t.Fatal("leaked another contact's conversation")
		}
	}

	// Open filter excludes both resolved-category statuses.
	open, total, err := m.GetContactPortalConversations(contactID, "open", "" /** search **/, 1, 10)
	if err != nil {
		t.Fatalf("fetching open: %v", err)
	}
	if total != 2 || len(open) != 2 {
		t.Fatalf("want 2 open conversations, got total=%d len=%d", total, len(open))
	}

	// Resolved filter covers Resolved and Closed.
	resolved, total, err := m.GetContactPortalConversations(contactID, "resolved", "" /** search **/, 1, 10)
	if err != nil {
		t.Fatalf("fetching resolved: %v", err)
	}
	if total != 2 || len(resolved) != 2 {
		t.Fatalf("want 2 resolved conversations, got total=%d len=%d", total, len(resolved))
	}
	for _, c := range resolved {
		if c.StatusCategory != "resolved" {
			t.Errorf("resolved filter returned category %q", c.StatusCategory)
		}
	}

	// Pagination: page size 3 splits 4 rows into 3 + 1, total stays 4.
	page1, total, err := m.GetContactPortalConversations(contactID, "", "" /** search **/, 1, 3)
	if err != nil {
		t.Fatalf("fetching page 1: %v", err)
	}
	if total != 4 || len(page1) != 3 {
		t.Fatalf("page 1: want total=4 len=3, got total=%d len=%d", total, len(page1))
	}
	page2, total, err := m.GetContactPortalConversations(contactID, "", "" /** search **/, 2, 3)
	if err != nil {
		t.Fatalf("fetching page 2: %v", err)
	}
	if total != 4 || len(page2) != 1 {
		t.Fatalf("page 2: want total=4 len=1, got total=%d len=%d", total, len(page2))
	}

	// A contact with no conversations gets an empty page, not an error.
	none, total, err := m.GetContactPortalConversations(999999, "", "" /** search **/, 1, 10)
	if err != nil {
		t.Fatalf("fetching for unknown contact: %v", err)
	}
	if total != 0 || len(none) != 0 {
		t.Fatalf("want empty result, got total=%d len=%d", total, len(none))
	}
}

func TestPortalConversationSearch(t *testing.T) {
	m := newPortalTestManager(t)
	var inboxID, contactID, otherContactID int
	if err := m.db.Get(&inboxID, `INSERT INTO inboxes (name, channel) VALUES ('Support', 'email') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []*int{&contactID, &otherContactID} {
		if err := m.db.Get(id, `INSERT INTO users (type, first_name) VALUES ('contact', 'Customer') RETURNING id`); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		contact         int
		number, subject string
		status          string
	}{
		{contactID, "9001", "Refund for order", "Open"},
		{contactID, "9002", "Refund at 50%", "Resolved"},
		{contactID, "9003", "Login_issue", "Open"},
		{otherContactID, "9004", "Refund of someone else", "Open"},
	} {
		m.db.MustExec(`INSERT INTO conversations (contact_id, inbox_id, status_id, reference_number, subject)
			VALUES ($1, $2, (SELECT id FROM conversation_statuses WHERE name = $3), $4, $5)`, c.contact, inboxID, c.status, c.number, c.subject)
	}
	m.db.MustExec(`INSERT INTO conversations (contact_id, inbox_id, status_id, reference_number)
		VALUES ($1, $2, (SELECT id FROM conversation_statuses WHERE name = 'Open'), '9005')`, contactID, inboxID)

	for _, tc := range []struct {
		name, status, search string
		want                 []string
	}{
		{"empty search", "", "", []string{"9005", "9003", "9002", "9001"}},
		{"subject in any case", "", "REFUND", []string{"9002", "9001"}},
		{"with a status filter", "resolved", "refund", []string{"9002"}},
		{"ticket number", "", "9003", []string{"9003"}},
		{"part of a ticket number", "", "900", []string{"9005", "9003", "9002", "9001"}},
		{"ticket without a subject", "", "9005", []string{"9005"}},
		{"percent sign is literal", "", "%", []string{"9002"}},
		{"underscore is literal", "", "_", []string{"9003"}},
		{"another contact's ticket", "", "9004", nil},
		{"no match", "", "invoice", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rows, total, err := m.GetContactPortalConversations(contactID, tc.status, tc.search, 1, 10)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, row := range rows {
				got = append(got, row.ReferenceNumber)
			}
			if total != len(tc.want) || !slices.Equal(got, tc.want) {
				t.Fatalf("search %q returned %v (total %d), want %v", tc.search, got, total, tc.want)
			}
		})
	}
}

func TestContactResolvesOwnTicket(t *testing.T) {
	for _, byContact := range []bool{true, false} {
		t.Run(fmt.Sprintf("contact=%v", byContact), func(t *testing.T) {
			m, conv, _ := automationActionFixture(t, "portal_resolve")
			m.settingsStore, m.slaStore = stubSettingsStore{}, webhookSLAStore{}
			var err error
			if m.csatStore, err = csat.New(csat.Opts{DB: m.db, Lo: m.lo, I18n: m.i18n}); err != nil {
				t.Fatal(err)
			}
			if m.template, err = template.New(m.lo, m.db, nil /** webTpls **/, nil /** tpls **/, nil /** funcMap **/, m.i18n, "UTC"); err != nil {
				t.Fatal(err)
			}
			m.db.MustExec(`UPDATE inboxes SET channel = 'email', enabled = true, csat_enabled = true, "from" = 'support@example.com' WHERE id = $1`, conv.InboxID)
			m.db.MustExec(`UPDATE users SET email = 'customer@example.com', first_name = 'Customer', last_name = '' WHERE id = $1`, conv.ContactID)
			system, err := m.userStore.GetSystemUser()
			if err != nil {
				t.Fatal(err)
			}
			actor := umodels.User{FirstName: "Agent", Type: umodels.UserTypeAgent}
			if err := m.db.Get(&actor.ID, `INSERT INTO users (type, first_name, last_name, email) VALUES ('agent', 'Agent', '', 'agent@example.com') RETURNING id`); err != nil {
				t.Fatal(err)
			}

			wantSender := actor.ID
			if byContact {
				if actor, err = m.userStore.Get(conv.ContactID, "", []string{umodels.UserTypeContact}); err != nil {
					t.Fatal(err)
				}
				wantSender = system.ID
			}
			for range 2 {
				if err := m.UpdateConversationStatus(conv.UUID, 0 /** statusID **/, models.StatusResolved, "" /** snoozeDur **/, actor); err != nil {
					t.Fatal(err)
				}
			}

			after, err := m.GetConversation(conv.ID, "" /** uuid **/, "" /** refNum **/)
			if err != nil {
				t.Fatal(err)
			}
			if after.Status.String != models.StatusResolved || !after.ResolvedAt.Valid {
				t.Fatalf("ticket not resolved: status=%q resolved_at=%v", after.Status.String, after.ResolvedAt)
			}
			var surveySenders []int
			if err := m.db.Select(&surveySenders, `SELECT sender_id FROM conversation_messages WHERE conversation_id = $1 AND meta->>'is_csat' = 'true'`, conv.ID); err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(surveySenders, []int{wantSender}) {
				t.Fatalf("survey senders=%v, want one from %d", surveySenders, wantSender)
			}
			var activitySenders []string
			if err := m.db.Select(&activitySenders, `SELECT sender_type || ' ' || sender_id FROM conversation_messages WHERE conversation_id = $1 AND meta->>'activity_type' = $2`, conv.ID, models.ActivityStatusChange); err != nil {
				t.Fatal(err)
			}
			if want := fmt.Sprintf("%s %d", actor.Type, actor.ID); !slices.Equal(activitySenders, []string{want}) {
				t.Fatalf("status change recorded by %v, want one by %q", activitySenders, want)
			}
		})
	}
}

func TestPortalUnreadReadPosition(t *testing.T) {
	m := newPortalTestManager(t)
	m.wsHub = ws.NewHub(m.lo, nil /** userStore **/)
	var inboxID, contactID, otherContactID, conversationID int
	var conversationUUID string
	if err := m.db.Get(&inboxID, `INSERT INTO inboxes (name, channel) VALUES ('Support', 'email') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	for _, id := range []*int{&contactID, &otherContactID} {
		if err := m.db.Get(id, `INSERT INTO users (type, first_name) VALUES ('contact', 'Customer') RETURNING id`); err != nil {
			t.Fatal(err)
		}
	}
	baseline := time.Date(2026, time.January, 1, 10, 0, 0, 0, time.UTC)
	if err := m.db.QueryRow(`INSERT INTO conversations (contact_id, inbox_id, status_id, created_at, contact_last_seen_at)
		VALUES ($1, $2, (SELECT id FROM conversation_statuses WHERE name='Open'), $3, NULL) RETURNING id, uuid`, contactID, inboxID, baseline).Scan(&conversationID, &conversationUUID); err != nil {
		t.Fatal(err)
	}
	insert := func(kind string, private bool, at time.Time) {
		t.Helper()
		sender := "agent"
		if kind == "incoming" {
			sender = "contact"
		}
		m.db.MustExec(`INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, private, created_at, content_type, content)
			VALUES ($1, $2, $3, $4, 'sent', $5, $6, 'text', 'Reply')`, conversationID, contactID, sender, kind, private, at)
	}
	check := func(want int) {
		t.Helper()
		rows, total, err := m.GetContactPortalConversations(contactID, "", "" /** search **/, 1, 10)
		if err != nil || total != 1 || len(rows) != 1 {
			t.Fatalf("portal list: rows=%d total=%d err=%v", len(rows), total, err)
		}
		if got := rows[0].UnreadMessageCount; got != want {
			t.Fatalf("unread replies=%d, want %d", got, want)
		}
	}
	insert("outgoing", false /** private **/, baseline.Add(-time.Minute))
	insert("incoming", false /** private **/, baseline.Add(time.Minute))
	insert("outgoing", false /** private **/, baseline.Add(2*time.Minute))
	insert("outgoing", true /** private **/, baseline.Add(3*time.Minute))
	insert("activity", false /** private **/, baseline.Add(4*time.Minute))
	latestShown := baseline.Add(5 * time.Minute)
	insert("outgoing", false /** private **/, latestShown)
	m.db.MustExec(`INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, private, created_at, content_type, content, meta)
        VALUES ($1, $2, 'agent', 'outgoing', 'sent', false, $3, 'text', 'Email copy', '{"continuity_email":true}')`, conversationID, contactID, baseline.Add(7*time.Minute))
	check(2)

	if rows, total, err := m.GetContactPortalConversations(otherContactID, "", "" /** search **/, 1, 10); err != nil || total != 0 || len(rows) != 0 {
		t.Fatalf("another contact saw tickets: total=%d err=%v", total, err)
	}
	arrivedLater := baseline.Add(6 * time.Minute)
	insert("outgoing", false /** private **/, arrivedLater)
	if err := m.MarkPortalConversationRead(conversationUUID, contactID, latestShown); err != nil {
		t.Fatal(err)
	}
	check(1)

	for _, tc := range []struct {
		name    string
		contact int
		at      time.Time
	}{
		{"duplicate view", contactID, latestShown},
		{"older view", contactID, baseline.Add(time.Minute)},
		{"zero timestamp", contactID, time.Time{}},
		{"other contact", otherContactID, arrivedLater},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := m.MarkPortalConversationRead(conversationUUID, tc.contact, tc.at); err != nil {
				t.Fatal(err)
			}
			check(1)
		})
	}
	if err := m.MarkPortalConversationRead(conversationUUID, contactID, arrivedLater); err != nil {
		t.Fatal(err)
	}
	check(0)
}

func newPortalTestManager(t *testing.T) *Manager {
	t.Helper()
	db := testutil.NewDB(t, "portal")
	var q queries
	if err := dbutil.ScanSQLFile("queries.sql", &q, db, efs); err != nil {
		t.Fatalf("preparing queries: %v", err)
	}
	lo := logf.New(logf.Opts{})
	return &Manager{q: q, lo: &lo, i18n: testutil.NewI18n(t), db: db}
}

func TestPortalTicketRollsBackWhenFirstMessageFails(t *testing.T) {
	m := newPortalTestManager(t)
	var contact, inbox int
	if err := m.db.Get(&contact, `INSERT INTO users (type,first_name,last_name) VALUES ('contact','Customer','') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := m.db.Get(&inbox, `INSERT INTO inboxes (name,channel) VALUES ('Support','email') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	m.db.MustExec(`CREATE FUNCTION fail_portal_message() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'forced message failure'; END $$;
 CREATE TRIGGER fail_portal_message BEFORE INSERT ON conversation_messages FOR EACH ROW EXECUTE FUNCTION fail_portal_message();`)
	msg := models.Message{SenderID: contact, InboxID: inbox, Type: models.MessageIncoming, SenderType: models.SenderTypeContact, Status: models.MessageStatusReceived, ContentType: models.ContentTypeText, Content: "Ticket body"}
	if _, err := m.CreatePortalTicket(msg, "Subject", nil /** meta **/, nil /** attrs **/, 0 /** max_conversations **/, 0 /** rate_window **/); err == nil {
		t.Fatal("message storage failure was hidden")
	}
	var tickets, messages int
	if err := m.db.Get(&tickets, `SELECT COUNT(*) FROM conversations`); err != nil {
		t.Fatal(err)
	}
	if err := m.db.Get(&messages, `SELECT COUNT(*) FROM conversation_messages`); err != nil {
		t.Fatal(err)
	}
	if tickets != 0 || messages != 0 {
		t.Fatalf("failed creation left %d tickets and %d messages", tickets, messages)
	}
}

func TestPortalConversationCapSerializesWithWidgetCreation(t *testing.T) {
	m := newPortalTestManager(t)
	var contact, inbox int
	if err := m.db.Get(&contact, `INSERT INTO users (type,first_name,last_name) VALUES ('contact','Customer','') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := m.db.Get(&inbox, `INSERT INTO inboxes (name,channel) VALUES ('Support','email') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	m.db.MustExec(`INSERT INTO conversations (contact_id,inbox_id,status_id) SELECT $1,$2,(SELECT id FROM conversation_statuses WHERE name='Open') FROM generate_series(1,49)`, contact, inbox)
	tx, err := m.db.Beginx()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	var pid int
	if err := tx.Get(&pid, `SELECT pg_backend_pid()`); err != nil {
		t.Fatal(err)
	}
	if err := m.lockCappedConversationContact(tx, contact, 50 /** max_conversations **/); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.insertConversation(tx.Stmtx(m.q.InsertConversation), contact, inbox, "" /** last_message **/, time.Now() /** last_message_at **/, "Portal", false /** append_ref_num_to_subject **/, nil /** meta **/, nil /** custom_attributes **/, 50 /** max_conversations **/, 24*time.Hour /** rate_limit_window **/); err != nil {
		t.Fatal(err)
	}
	second := make(chan error, 1)
	go func() {
		_, _, err := m.CreateConversation(contact, inbox, "" /** last_message **/, time.Now() /** last_message_at **/, "Widget", false /** append_ref_num_to_subject **/, nil /** meta **/, nil /** custom_attributes **/, 50 /** max_conversations **/, 24*time.Hour /** rate_limit_window **/)
		second <- err
	}()
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		var blocked bool
		if err := m.db.Get(&blocked, `SELECT EXISTS(SELECT 1 FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid)))`, pid); err != nil {
			t.Fatal(err)
		}
		if blocked {
			break
		}
		select {
		case err := <-second:
			t.Fatalf("concurrent creation did not wait: %v", err)
		case <-timer.C:
			t.Fatal("second creation did not reach the contact lock")
		case <-tick.C:
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-second:
		if e, ok := errors.AsType[envelope.Error](err); !ok || e.ErrorType != envelope.RateLimitError {
			t.Fatalf("second creation error: %v", err)
		}
	case <-timer.C:
		t.Fatal("second creation did not finish")
	}
	var count int
	if err := m.db.Get(&count, `SELECT COUNT(*) FROM conversations WHERE contact_id=$1`, contact); err != nil {
		t.Fatal(err)
	}
	if count != 50 {
		t.Fatalf("concurrent capped requests created %d tickets", count)
	}
}

func TestPortalAttachmentsCheckCapBeforeUsingThePool(t *testing.T) {
	m := newPortalTestManager(t)
	m.db.SetMaxOpenConns(1)
	var contact, inbox int
	if err := m.db.Get(&contact, `INSERT INTO users (type,first_name,last_name) VALUES ('contact','Customer','') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := m.db.Get(&inbox, `INSERT INTO inboxes (name,channel) VALUES ('Support','email') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	probe := &portalPoolProbeMedia{db: m.db}
	m.mediaStore = probe
	msg := models.Message{SenderID: contact, InboxID: inbox, Attachments: attachment.Attachments{{Name: "receipt.txt", ContentType: "text/plain", Content: []byte("receipt"), Size: 7}}}
	m.db.MustExec(`INSERT INTO conversations (contact_id,inbox_id,status_id) VALUES ($1,$2,(SELECT id FROM conversation_statuses WHERE name='Open'))`, contact, inbox)
	if _, err := m.CreatePortalTicket(msg, "Capped", nil /** meta **/, nil /** attrs **/, 1 /** max_conversations **/, 24*time.Hour /** rate_window **/); err == nil {
		t.Fatal("exhausted cap accepted a ticket")
	}
	if probe.uploads != 0 {
		t.Fatal("exhausted cap uploaded an attachment")
	}
	_, err := m.CreatePortalTicket(msg, "Allowed", nil /** meta **/, nil /** attrs **/, 2 /** max_conversations **/, 24*time.Hour /** rate_window **/)
	if err == nil || !strings.Contains(err.Error(), "forced upload failure after obtaining a connection") {
		t.Fatalf("attachment did not obtain the only connection: %v", err)
	}
	if probe.uploads != 1 {
		t.Fatalf("upload attempts: %d", probe.uploads)
	}
}
