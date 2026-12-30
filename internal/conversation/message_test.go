package conversation

import (
	"encoding/json"
	"errors"
	"fmt"
	htmltemplate "html/template"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/envelope"
	hcmodels "github.com/abhinavxd/libredesk/internal/helpcenter/models"
	"github.com/abhinavxd/libredesk/internal/inbox"
	"github.com/abhinavxd/libredesk/internal/sla"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	"github.com/abhinavxd/libredesk/internal/template"
	tmodels "github.com/abhinavxd/libredesk/internal/template/models"
	"github.com/abhinavxd/libredesk/internal/testutil"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/abhinavxd/libredesk/internal/whatsapp"
	"github.com/abhinavxd/libredesk/internal/ws"
	wsmodels "github.com/abhinavxd/libredesk/internal/ws/models"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

const testUUID = "d0355103-455f-4c7d-b9c7-86e9254fe119"
const testUUID2 = "edb7be78-ef7d-4fe9-888b-22494f0ce076"

type fromTestInbox struct {
	inbox.EmailInbox
	from    string
	primary string
}

type blockingContactStore struct {
	userStore
	started atomic.Bool
	entered chan struct{}
	resume  chan struct{}
	err     error
}

func (s *blockingContactStore) ResolveContact(*umodels.User, umodels.ContactPolicy) error {
	if s.started.CompareAndSwap(false, true) {
		close(s.entered)
		<-s.resume
	}
	return s.err
}

func (f fromTestInbox) FromAddress() string      { return f.from }
func (f fromTestInbox) PrimaryAddress() string   { return f.primary }
func (f fromTestInbox) FromNameTemplate() string { return "" }

type citationArticleStore struct {
	references []hcmodels.ArticleReference
	err        error
	lookups    *int
}

type replySLAStore struct {
	slaStore
	deadline time.Time
	err      error
}

type citationSettingsStore struct {
	settingsStore
	rootURL string
	lookups *int
}

func (s replySLAStore) CreateNextResponseSLAEvent(int, int, int, int) (time.Time, error) {
	return s.deadline, s.err
}

func (s citationArticleStore) GetArticleReferences(ids []int) ([]hcmodels.ArticleReference, error) {
	if s.lookups != nil {
		(*s.lookups)++
	}
	return s.references, s.err
}

func (s citationSettingsStore) GetAppRootURL() (string, error) {
	if s.lookups != nil {
		(*s.lookups)++
	}
	return s.rootURL, nil
}

func TestProcessIncomingMessageSkipsConcurrentDuplicates(t *testing.T) {
	db := testutil.NewDB(t, "incoming_duplicates")
	contacts := &blockingContactStore{
		entered: make(chan struct{}),
		resume:  make(chan struct{}),
		err:     errors.New("contact lookup failed"),
	}
	lo := logf.New(logf.Opts{})
	m := &Manager{userStore: contacts, lo: &lo}
	require.NoError(t, dbutil.ScanSQLFile("queries.sql", &m.q, db, efs))

	// Hold the first delivery between the duplicate check and the insert.
	in := models.IncomingMessage{SourceID: null.StringFrom("report@example.com")}
	done := make(chan error, 1)
	go func() {
		_, err := m.ProcessIncomingMessage(in)
		done <- err
	}()
	select {
	case <-contacts.entered:
	case err := <-done:
		t.Fatalf("first delivery stopped before contact lookup: %v", err)
	}
	_, duplicateErr := m.ProcessIncomingMessage(in)
	_, otherErr := m.ProcessIncomingMessage(models.IncomingMessage{SourceID: null.StringFrom("other@example.com")})
	close(contacts.resume)
	require.ErrorIs(t, <-done, contacts.err)
	require.NoError(t, duplicateErr)
	require.ErrorIs(t, otherErr, contacts.err)

	// A failed delivery must not prevent the next mailbox scan from retrying.
	_, err := m.ProcessIncomingMessage(in)
	require.ErrorIs(t, err, contacts.err)
}

func TestBuildTemplateDataLoadsConversationDetails(t *testing.T) {
	db := testutil.NewDB(t, "template_conversation_data")
	lo := logf.New(logf.Opts{})
	m := &Manager{db: db, lo: &lo, i18n: testutil.NewI18n(t), template: &template.Manager{}}
	if err := m.template.Reload(nil /** webTpls **/, nil /** tpls **/, nil /** funcMap **/, "Asia/Kolkata"); err != nil {
		t.Fatal(err)
	}
	if err := dbutil.ScanSQLFile("queries.sql", &m.q, db, efs); err != nil {
		t.Fatal(err)
	}
	var contactID, agentID, inboxID, teamID, policyID, appliedID int
	for _, row := range []struct {
		id    *int
		query string
	}{
		{&contactID, `INSERT INTO users (type, email, first_name, last_name, phone_number, phone_number_country_code, country, external_user_id, custom_attributes)
			VALUES ('contact', 'template-customer@example.com', 'Customer', '', '9876543210', '+91', 'IN', 'customer-10', '{"language":"ja","enabled":false}') RETURNING id`},
		{&agentID, `INSERT INTO users (type, email, first_name, last_name) VALUES ('agent', 'template-agent@example.com', 'Agent', 'B') RETURNING id`},
		{&inboxID, `INSERT INTO inboxes (name, channel, "from") VALUES ('Support', 'email', 'support@example.com') RETURNING id`},
		{&teamID, `INSERT INTO teams (name, conversation_assignment_type) VALUES ('Billing', 'Manual') RETURNING id`},
		{&policyID, `INSERT INTO sla_policies (name, first_response_time, resolution_time) VALUES ('Standard', '1h', '8h') RETURNING id`},
	} {
		if err := db.Get(row.id, row.query); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2026, time.December, 7, 5, 0, 0, 0, time.UTC)
	var conversation models.Conversation
	if err := db.Get(&conversation, `INSERT INTO conversations (contact_id, inbox_id, assigned_user_id, assigned_team_id, status_id, sla_policy_id, next_sla_deadline_at, custom_attributes)
		VALUES ($1, $2, $3, $4, (SELECT id FROM conversation_statuses WHERE name = 'Open'), $5, $6, '{"client_type":"premium","order":123}') RETURNING id, uuid`,
		contactID, inboxID, agentID, teamID, policyID, at); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&appliedID, `INSERT INTO applied_slas (conversation_id, sla_policy_id, first_response_deadline_at, resolution_deadline_at)
		VALUES ($1, $2, $3, $3) RETURNING id`, conversation.ID, policyID, at); err != nil {
		t.Fatal(err)
	}
	db.MustExec(`INSERT INTO sla_events (applied_sla_id, sla_policy_id, type, deadline_at) VALUES ($1, $2, 'next_response', $3)`, appliedID, policyID, at)
	m.userStore = replyUserStore{agent: umodels.User{ID: agentID, FirstName: "Agent", LastName: "B", Email: null.StringFrom("template-agent@example.com")}}
	loaded, err := m.GetConversation(conversation.ID, "" /** uuid **/, "" /** refNum **/)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(loaded)
	if err != nil || strings.Contains(string(payload), "template-agent@example.com") {
		t.Fatalf("assignee email should stay out of the conversation payload: %v", err)
	}
	data, err := m.BuildTemplateData(conversation.UUID, agentID)
	if err != nil {
		t.Fatal(err)
	}
	body := `{{ .Conversation.Status }}|{{ .Conversation.CustomAttributes.client_type }}|{{ .Conversation.CustomAttributes.order }}|{{ .Contact.CustomAttributes.language }}|{{ .Contact.CustomAttributes.enabled }}|{{ .Contact.PhoneNumber }}|{{ .Contact.ExternalUserID }}|{{ .Conversation.Assignee.Email }}|{{ .Conversation.AssignedTeam.Name }}|{{ .Conversation.SLAPolicyName }}|{{ .Conversation.NextSLADeadlineAt }}|{{ .Conversation.FirstResponseDueAt }}|{{ .Conversation.ResolutionDueAt }}|{{ .Conversation.NextResponseDueAt }}`
	want := "Open|premium|123|ja|false|9876543210|customer-10|template-agent@example.com|Billing|Standard|" + strings.Repeat("07 Dec 2026, 10:30 AM IST|", 3) + "07 Dec 2026, 10:30 AM IST"
	if got := m.template.RenderString(data, body); got != want {
		t.Fatalf("loaded template data rendered %q, want %q", got, want)
	}
	next := at.Add(time.Hour)
	db.MustExec(`UPDATE sla_events SET met_at = NOW(), created_at = NOW() - INTERVAL '1 hour' WHERE applied_sla_id = $1`, appliedID)
	db.MustExec(`INSERT INTO sla_events (applied_sla_id, sla_policy_id, type, deadline_at) VALUES ($1, $2, 'next_response', $3)`, appliedID, policyID, next)
	db.MustExec(`UPDATE conversations SET next_sla_deadline_at = $1 WHERE id = $2`, next, conversation.ID)
	m.wsHub = ws.NewHub(&lo, nil /** userStore **/)
	for _, store := range []replySLAStore{{deadline: next}, {err: sla.ErrUnmetSLAEventAlreadyExists}} {
		m.slaStore = store
		updated := m.startNextResponseCycle(loaded)
		if !updated.NextResponseDueAt.Time.Equal(next) || !updated.NextSLADeadlineAt.Time.Equal(next) {
			t.Fatalf("reply deadlines = %v, %v, want %v", updated.NextResponseDueAt, updated.NextSLADeadlineAt, next)
		}
	}
	db.MustExec(`UPDATE conversations SET assigned_user_id = NULL, assigned_team_id = NULL WHERE id = $1`, conversation.ID)
	data, err = m.BuildTemplateData(conversation.UUID, agentID)
	if err != nil {
		t.Fatal(err)
	}
	if got := m.template.RenderString(data, `{{ .Conversation.Assignee.FullName }}|{{ .Conversation.Assignee.Email }}|{{ .Conversation.AssignedTeam.Name }}`); got != "||" {
		t.Fatalf("unassigned template data rendered %q", got)
	}
	db.MustExec(`UPDATE users SET first_name = 'Customer & <One>', email = 'customer&alias@example.com' WHERE id = $1`, contactID)
	var messageID int
	if err := db.Get(&messageID, `INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, content, text_content, content_type, created_at)
		VALUES ($1, $2, 'contact', 'incoming', 'received', $3, $3, 'text', $4) RETURNING id`, conversation.ID, contactID, "First <text>\nSecond", at); err != nil {
		t.Fatal(err)
	}
	history := m.previousMessagesData(conversation.ID, messageID+1)
	if len(history) != 1 || history[0].SenderName != "Customer & <One>" || history[0].SenderEmail != "customer&alias@example.com" || history[0].Content != htmltemplate.HTML("First &lt;text&gt;<br>Second") {
		t.Fatalf("incorrect history escaping: %+v", history)
	}
	data["PreviousMessages"] = history
	data["Later"] = template.Time{Time: at.Add(time.Hour)}
	if got := m.template.RenderString(data, `{{ range .PreviousMessages }}{{ .CreatedAt.Before $.Later }}|{{ $.Later.Sub .CreatedAt }}|{{ .CreatedAt.Equal .CreatedAt.UTC }}{{ end }}`); got != "true|1h0m0s|true" {
		t.Fatalf("incorrect history comparison: %q", got)
	}
	if got := m.template.RenderString(data, `{{ range .PreviousMessages }}{{ .CreatedAt }}|{{ .CreatedAt.Format "15:04" }}{{ end }}`); got != "07 Dec 2026, 10:30 AM IST|10:30" {
		t.Fatalf("incorrect history timestamp: %q", got)
	}
}

func TestReplyStatusIdentifiesPendingMessage(t *testing.T) {
	db := testutil.NewDB(t, "reply_status")
	lo := logf.New(logf.Opts{})
	m := &Manager{lo: &lo, i18n: testutil.NewI18n(t), wsHub: ws.NewHub(&lo, nil /** userStore **/), webhookStore: whatsAppReplyWebhook{}}
	if err := dbutil.ScanSQLFile("queries.sql", &m.q, db, efs); err != nil {
		t.Fatal(err)
	}
	convID, _, senderID := seedOutgoingOrderTest(t, db)
	if _, err := db.Exec(`UPDATE users SET last_name = '' WHERE id = $1`, senderID); err != nil {
		t.Fatal(err)
	}
	id := insertPendingMessage(t, db, convID, senderID, "Reply")
	if _, err := db.Exec(`UPDATE conversation_messages SET meta = '{"echo_id":"pending-1"}', source_id = 'wamid.1' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	var reply models.Message
	if err := m.q.GetOutgoingPendingMessages.Get(&reply, pq.Array([]int{})); err != nil {
		t.Fatal(err)
	}
	client := &ws.Client{Send: make(chan wsmodels.WSMessage, 2)}
	m.wsHub.SubscribeOpenConv(client, reply.ConversationUUID)
	<-client.Send // The viewer list.
	if err := m.UpdateMessageStatus(&reply, models.MessageStatusSent); err != nil {
		t.Fatal(err)
	}
	if _, err := m.ApplyWhatsAppMessageStatus(whatsapp.ParsedStatus{
		MessageID: reply.SourceID.String, Status: WhatsAppStatusFailed, Timestamp: time.Now(), UserMsg: "Rejected",
	}); err != nil {
		t.Fatal(err)
	}
	for _, status := range []string{models.MessageStatusSent, models.MessageStatusFailed} {
		select {
		case update := <-client.Send:
			var event struct {
				Type string         `json:"type"`
				Data map[string]any `json:"data"`
			}
			if err := json.Unmarshal(update.Data, &event); err != nil {
				t.Fatal(err)
			}
			data := event.Data
			if event.Type != wsmodels.MessageTypeMessageUpdate || data["status"] != status || data["echo_id"] != "pending-1" ||
				data["uuid"] != reply.UUID || data["id"] != float64(id) || data["created_at"] != reply.CreatedAt.Format(time.RFC3339Nano) {
				t.Fatalf("wrong %s update: %s", status, update.Data)
			}
		default:
			t.Fatalf("missing %s update", status)
		}
	}
}

func TestCheckNewerTeammateReply(t *testing.T) {
	db := testutil.NewDB(t, "newer_teammate_reply")
	lo := logf.New(logf.Opts{})
	m := &Manager{lo: &lo, i18n: testutil.NewI18n(t)}
	require.NoError(t, dbutil.ScanSQLFile("queries.sql", &m.q, db, efs))
	convID, _, teammateID := seedOutgoingOrderTest(t, db)
	var agentID int
	require.NoError(t, db.Get(&agentID, `INSERT INTO users (type, email, first_name, last_name) VALUES ('agent', 'writer@example.com', 'Writer', '') RETURNING id`))

	add := func(senderID int, change string) string {
		t.Helper()
		id := insertPendingMessage(t, db, convID, senderID, "Refund sent")
		if change != "" {
			_, err := db.Exec(`UPDATE conversation_messages SET `+change+` WHERE id = $1`, id)
			require.NoError(t, err)
		}
		var messageUUID string
		require.NoError(t, db.Get(&messageUUID, `SELECT uuid FROM conversation_messages WHERE id = $1`, id))
		return messageUUID
	}

	add(teammateID, "")
	lastSeen := add(agentID, "")
	add(agentID, "")
	add(teammateID, "private = true")
	add(teammateID, "status = 'failed'")
	add(teammateID, `meta = '{"is_automated": true}'`)
	require.NoError(t, m.CheckNewerTeammateReply(convID, agentID, lastSeen))

	newer := add(teammateID, "")
	var conflict envelope.Error
	require.ErrorAs(t, m.CheckNewerTeammateReply(convID, agentID, lastSeen), &conflict)
	require.Equal(t, envelope.ConflictError, conflict.ErrorType)
	require.Equal(t, newer, conflict.Data.(models.TeammateReply).UUID)
	require.NoError(t, m.CheckNewerTeammateReply(convID, agentID, newer))
}

func TestAIConversationMessagesFilterBeforePagination(t *testing.T) {
	db := testutil.NewDB(t, "ai_message_history")
	lo := logf.New(logf.Opts{})
	m := &Manager{db: db, lo: &lo, i18n: testutil.NewI18n(t)}
	if err := dbutil.ScanSQLFile("queries.sql", &m.q, db, efs); err != nil {
		t.Fatal(err)
	}
	var contactID, inboxID int
	if err := db.Get(&contactID, `INSERT INTO users (type, first_name, last_name) VALUES ('contact', 'Customer', '') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&inboxID, `INSERT INTO inboxes (name, channel) VALUES ('Support', 'livechat') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name    string
		replies int
		surveys int
		limit   int
	}{
		{name: "complete page with a survey", replies: 14, surveys: 1, limit: 15},
		{name: "newer surveys fill a page", replies: 1, surveys: 20, limit: 15},
		{name: "older replies omitted", replies: 16, surveys: 3, limit: 15},
		{name: "single message limit", replies: 2, surveys: 20, limit: 1},
		{name: "surveys only", surveys: 20, limit: 15},
		{name: "empty", limit: 15},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var conv models.Conversation
			if err := db.QueryRow(`INSERT INTO conversations (contact_id, inbox_id, status_id)
				VALUES ($1, $2, (SELECT id FROM conversation_statuses LIMIT 1)) RETURNING id, uuid`, contactID, inboxID).Scan(&conv.ID, &conv.UUID); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`INSERT INTO conversation_messages (conversation_id, type, status, sender_id, sender_type, content, text_content, content_type, created_at)
				SELECT $1, 'incoming', 'received', $2, 'contact', 'reply ' || n, 'reply ' || n, 'text', '2026-11-01 10:00:00Z'::timestamptz
				FROM generate_series(1, $3::int) AS n`, conv.ID, contactID, tc.replies); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`INSERT INTO conversation_messages (conversation_id, type, status, sender_id, sender_type, content, text_content, content_type, meta, created_at)
				SELECT $1, 'outgoing', 'sent', $2, 'agent', 'rate us', 'rate us', 'text', '{"is_csat":true}'::jsonb, '2026-11-02 10:00:00Z'::timestamptz
				FROM generate_series(1, $3::int)`, conv.ID, contactID, tc.surveys); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`INSERT INTO conversation_messages (conversation_id, type, status, sender_id, sender_type, content, text_content, content_type, private)
				VALUES ($1, 'outgoing', 'sent', $2, 'agent', 'private note', 'private note', 'text', true)`, conv.ID, contactID); err != nil {
				t.Fatal(err)
			}
			messages, _, err := m.GetAIConversationMessages(conv.UUID, 1 /** page **/, tc.limit)
			if err != nil {
				t.Fatal(err)
			}
			if len(messages) != min(tc.replies, tc.limit) {
				t.Fatalf("eligible replies missing: got %d, want %d", len(messages), min(tc.replies, tc.limit))
			}
			for i, msg := range messages {
				if msg.Total != tc.replies || msg.Private || msg.HasCSAT() || msg.TextContent != fmt.Sprintf("reply %d", tc.replies-i) {
					t.Fatalf("incorrect AI history: %#v", messages)
				}
			}
			if got := strings.Contains(models.Transcript(messages, tc.limit, time.UTC), "Earlier messages are omitted"); got != (tc.replies > tc.limit) {
				t.Fatalf("incorrect history notice for %d replies and %d surveys", tc.replies, tc.surveys)
			}
			private := false
			all, _, err := m.GetConversationMessages(conv.UUID, 1 /** page **/, tc.limit, &private, []string{models.MessageIncoming, models.MessageOutgoing})
			if err != nil || len(all) != min(tc.replies+tc.surveys, tc.limit) {
				t.Fatalf("generic history changed: %#v, error %v", all, err)
			}
			if len(all) > 0 && all[0].Total != tc.replies+tc.surveys {
				t.Fatalf("generic total lost surveys: %#v", all)
			}
		})
	}
}

func TestImgSrcUploadsPattern(t *testing.T) {
	tests := []struct {
		name      string
		body      string
		wantCount int
		wantUUIDs []string
	}{
		// Happy paths.
		{
			name:      "relative_url",
			body:      `<img src="/uploads/` + testUUID + `">`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
		{
			name:      "absolute_url",
			body:      `<img src="https://libredesk.example.com/uploads/` + testUUID + `">`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
		{
			name:      "absolute_url_with_port",
			body:      `<img src="http://localhost:9000/uploads/` + testUUID + `">`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
		{
			name:      "with_query_string",
			body:      `<img src="/uploads/` + testUUID + `?sig=abc&exp=123">`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
		{
			name:      "with_html_entity_query",
			body:      `<img src="/uploads/` + testUUID + `?sig=abc&amp;exp=123">`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
		{
			name:      "single_quotes",
			body:      `<img src='/uploads/` + testUUID + `'>`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
		{
			name:      "attrs_before_src",
			body:      `<img class="inline-image" alt="x" data-foo="y" src="/uploads/` + testUUID + `">`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
		{
			name:      "attrs_after_src",
			body:      `<img src="/uploads/` + testUUID + `" class="x" alt="y">`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
		{
			name:      "xhtml_self_closing",
			body:      `<img src="/uploads/` + testUUID + `" />`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
		{
			name:      "uppercase_img_tag",
			body:      `<IMG SRC="/uploads/` + testUUID + `">`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
		{
			name:      "multiline_tag",
			body:      "<img\n  alt=\"x\"\n  src=\"/uploads/" + testUUID + "\"\n>",
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
		{
			name: "multiple_in_body",
			body: `hello <img src="/uploads/` + testUUID + `"> world ` +
				`<img src="/uploads/` + testUUID2 + `">`,
			wantCount: 2,
			wantUUIDs: []string{testUUID, testUUID2},
		},

		{
			name:      "uppercase_hex_uuid_matches",
			body:      `<img src="/uploads/D0355103-455F-4C7D-B9C7-86E9254FE119">`,
			wantCount: 1,
			wantUUIDs: []string{"D0355103-455F-4C7D-B9C7-86E9254FE119"},
		},
		// `\b` boundary lets data-src match; harmless, no real src to render.
		{
			name:      "quirk_data_src_attribute_matches",
			body:      `<img alt="x" data-src="/uploads/` + testUUID + `">`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
		// Not context-aware: comments are matched too.
		{
			name:      "quirk_inside_html_comment_matches",
			body:      `<!-- <img src="/uploads/` + testUUID + `"> -->`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},

		// Non-matches.
		{
			name:      "anchor_href_no_match",
			body:      `<a href="/uploads/` + testUUID + `">link</a>`,
			wantCount: 0,
		},
		{
			name:      "picture_source_no_match",
			body:      `<picture><source srcset="/uploads/` + testUUID + `"></picture>`,
			wantCount: 0,
		},
		{
			name:      "malformed_uuid_no_match",
			body:      `<img src="/uploads/not-a-uuid">`,
			wantCount: 0,
		},
		{
			name:      "uploads_filename_no_uuid_no_match",
			body:      `<img src="/uploads/photo.png">`,
			wantCount: 0,
		},
		{
			name:      "uuid_too_short_no_match",
			body:      `<img src="/uploads/abcdef01-2345-6789-abcd-ef0123">`,
			wantCount: 0,
		},
		{
			name:      "empty_src_no_match",
			body:      `<img src="">`,
			wantCount: 0,
		},

		{
			name:      "trailing_path_segment_still_matches",
			body:      `<img src="/uploads/` + testUUID + `/extra">`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
		{
			name:      "s3_path_style_public_url",
			body:      `<img src="https://s3.ap-south-1.amazonaws.com/bucket-name/` + testUUID + `">`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
		{
			name:      "s3_virtual_hosted_url",
			body:      `<img src="https://bucket-name.s3.ap-south-1.amazonaws.com/` + testUUID + `">`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
		{
			name:      "s3_presigned_url_full",
			body:      `<img class="inline-image" src="https://s3.ap-south-1.amazonaws.com/bucket-name/` + testUUID + `?X-Amz-Algorithm=AWS4-HMAC-SHA256&X-Amz-Credential=ABC%2F20260514%2Fap-south-1%2Fs3%2Faws4_request&X-Amz-Date=20260514T161618Z&X-Amz-Expires=300&X-Amz-SignedHeaders=host&X-Amz-Signature=deadbeef">`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
		{
			name:      "s3_presigned_url_html_entities",
			body:      `<img src="https://s3.ap-south-1.amazonaws.com/bucket/` + testUUID + `?X-Amz-Algorithm=AWS4-HMAC-SHA256&amp;X-Amz-Signature=deadbeef&amp;X-Amz-Expires=300">`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
		{
			name:      "s3_nested_bucket_path",
			body:      `<img src="https://s3.ap-south-1.amazonaws.com/bucket/childpath1/childpath2/` + testUUID + `">`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
		{
			name:      "s3_nested_bucket_path_presigned",
			body:      `<img src="https://s3.ap-south-1.amazonaws.com/bucket/2026/05/14/` + testUUID + `?X-Amz-Signature=abc">`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
		{
			name:      "s3_compatible_endpoint",
			body:      `<img src="https://minio.example.com:9000/bucket/` + testUUID + `?X-Amz-Signature=abc">`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
		{
			name: "multiple_s3_presigned_urls",
			body: `<img src="https://s3.amazonaws.com/b/` + testUUID + `?X-Amz-Signature=a">` +
				`<img src="https://s3.amazonaws.com/b/` + testUUID2 + `?X-Amz-Signature=b">`,
			wantCount: 2,
			wantUUIDs: []string{testUUID, testUUID2},
		},
		{
			name:      "cdn_proxied_url",
			body:      `<img src="https://cdn.example.com/media/` + testUUID + `/photo.png">`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
		{
			name:      "uuid_in_query_param",
			body:      `<img src="https://example.com/render?id=` + testUUID + `">`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
		{
			name:      "cid_form_skipped",
			body:      `<img src="cid:ldsk-` + testUUID + `">`,
			wantCount: 0,
		},
		{
			name: "s3_presigned_realistic_long_url",
			body: `<img class="inline-image" style="max-width: 100%; height: auto;" src="https://s3.ap-south-1.amazonaws.com/example-bucket/` + testUUID +
				`?X-Amz-Algorithm=AWS4-HMAC-SHA256&amp;X-Amz-Credential=ASIAEXAMPLE%2F20260514%2Fap-south-1%2Fs3%2Faws4_request` +
				`&amp;X-Amz-Date=20260514T161618Z&amp;X-Amz-Expires=300` +
				`&amp;X-Amz-Security-Token=IQoJb3JpZ2luX2VjEJj%2F%2F%2F%2F%2F%2F%2F%2F%2F%2FwEaCmFwLXNvdXRoLTEiSDBGAiEA21MRBCy0mE3AzOx9` +
				`&amp;X-Amz-SignedHeaders=host&amp;response-content-disposition=inline%3B%20filename%3D%22image.png%22` +
				`&amp;X-Amz-Signature=1ba1c7feb9ba2dd3c7df72e3054dd9bb32aaced52adc48d672f926c4b95e3115">`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
		{
			name:      "fs_store_signed_url",
			body:      `<img src="https://libredesk.example.com/uploads/` + testUUID + `?sig=deadbeefcafe&exp=1768435200">`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
		{
			name:      "fs_store_signed_url_html_entity",
			body:      `<img src="https://libredesk.example.com/uploads/` + testUUID + `?sig=deadbeefcafe&amp;exp=1768435200">`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
		{
			name:      "fs_store_custom_port",
			body:      `<img src="http://localhost:9000/uploads/` + testUUID + `?sig=abc&exp=1">`,
			wantCount: 1,
			wantUUIDs: []string{testUUID},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractInlineImageUUIDs(tt.body)
			if len(got) != tt.wantCount {
				t.Fatalf("got %d uuids, want %d (got=%v)", len(got), tt.wantCount, got)
			}
			for i, want := range tt.wantUUIDs {
				if !strings.EqualFold(got[i], want) {
					t.Errorf("uuid %d = %q, want %q", i, got[i], want)
				}
			}
		})
	}
}

func TestImgSrcUploadsPattern_Adversarial(t *testing.T) {
	tests := []struct {
		name      string
		body      string
		wantCount int
	}{
		{
			name:      "image_element_should_not_match",
			body:      `<image src="/uploads/` + testUUID + `">`,
			wantCount: 0,
		},
		{
			name:      "imgblah_tag_should_not_match",
			body:      `<imgblah src="/uploads/` + testUUID + `">`,
			wantCount: 0,
		},
		{
			name:      "src_keyword_inside_alt_value_should_not_match",
			body:      `<img alt="see src=/uploads/foo" data-foo="bar">`,
			wantCount: 0,
		},
		{
			name:      "input_element_should_not_match",
			body:      `<input src="/uploads/` + testUUID + `">`,
			wantCount: 0,
		},
		{
			name:      "multiline_img_src_should_match",
			body:      "<img\n\tsrc=\"/uploads/" + testUUID + "\"\n>",
			wantCount: 1,
		},
		{
			name:      "extra_trailing_attributes_should_match",
			body:      `<img src="/uploads/` + testUUID + `" width="100" height="50" loading="lazy">`,
			wantCount: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractInlineImageUUIDs(tt.body)
			if len(got) != tt.wantCount {
				t.Errorf("got %d uuids, want %d\nbody: %s\nuuids: %v",
					len(got), tt.wantCount, tt.body, got)
			}
		})
	}
}

func TestExtractInlineImageUUIDs(t *testing.T) {
	tests := []struct {
		name string
		body string
		want []string
	}{
		{
			name: "empty_body",
			body: "",
			want: []string{},
		},
		{
			name: "no_images",
			body: "Just some text, no images here.",
			want: []string{},
		},
		{
			name: "single_image",
			body: `<img src="/uploads/` + testUUID + `">`,
			want: []string{testUUID},
		},
		{
			name: "two_distinct_images",
			body: `<img src="/uploads/` + testUUID + `"><img src="/uploads/` + testUUID2 + `">`,
			want: []string{testUUID, testUUID2},
		},
		{
			name: "duplicate_uuid_deduped",
			body: `<img src="/uploads/` + testUUID + `"><img src="/uploads/` + testUUID + `?v=2">`,
			want: []string{testUUID},
		},
		{
			name: "ignores_cid_form",
			body: `<img src="cid:ldsk-` + testUUID + `">`,
			want: []string{},
		},
		{
			name: "mixed_cid_and_s3_extracts_only_s3",
			body: `<img src="cid:ldsk-` + testUUID + `">` +
				`<img src="https://s3.amazonaws.com/b/` + testUUID2 + `?X-Amz-Signature=x">`,
			want: []string{testUUID2},
		},
		{
			name: "s3_presigned_url_extracts_uuid",
			body: `<img class="inline-image" src="https://s3.ap-south-1.amazonaws.com/example-bucket/` + testUUID + `?X-Amz-Algorithm=AWS4-HMAC-SHA256&amp;X-Amz-Signature=abc">`,
			want: []string{testUUID},
		},
		{
			name: "nested_bucket_path_extracts_uuid",
			body: `<img src="https://s3.amazonaws.com/bucket/2026/05/14/` + testUUID + `">`,
			want: []string{testUUID},
		},
		{
			name: "dedupes_across_s3_and_relative",
			body: `<img src="/uploads/` + testUUID + `">` +
				`<img src="https://s3.amazonaws.com/b/` + testUUID + `?X-Amz-Signature=x">`,
			want: []string{testUUID},
		},
		{
			name: "footer_image_ignored_inline_extracted",
			body: `<header><img src="https://static.example.com/brand/logo.png" alt="brand" /></header>` +
				`<p>Hello</p>` +
				`<img class="inline-image" src="https://s3.amazonaws.com/example-bucket/` + testUUID + `?X-Amz-Signature=abc">`,
			want: []string{testUUID},
		},
		{
			name: "fs_store_signed_url_extracts",
			body: `<img src="https://libredesk.example.com/uploads/` + testUUID + `?sig=deadbeef&amp;exp=1768435200">`,
			want: []string{testUUID},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractInlineImageUUIDs(tt.body)
			if len(got) != len(tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("index %d: got %q, want %q", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestExtractInlineContentIDs(t *testing.T) {
	tests := []struct {
		name string
		body string
		want []string
	}{
		{
			name: "empty_body",
			body: "",
			want: []string{},
		},
		{
			name: "ignores_non_cid_src",
			body: `<img src="/uploads/` + testUUID + `">`,
			want: []string{},
		},
		{
			name: "single_cid_extracted",
			body: `<img src="cid:ldsk-` + testUUID + `">`,
			want: []string{"ldsk-" + testUUID},
		},
		{
			name: "mixed_cid_and_url_returns_only_cids",
			body: `<img src="/uploads/` + testUUID + `"><img src="cid:ldsk-` + testUUID2 + `">`,
			want: []string{"ldsk-" + testUUID2},
		},
		{
			name: "single_quotes_around_src",
			body: `<img src='cid:ldsk-` + testUUID + `'>`,
			want: []string{"ldsk-" + testUUID},
		},
		{
			name: "empty_cid_skipped",
			body: `<img src="cid:">`,
			want: []string{},
		},
		{
			name: "multi_with_dedup_and_order",
			body: `<img src="cid:ldsk-` + testUUID2 + `"><img src="cid:ldsk-` + testUUID + `"><img src="cid:ldsk-` + testUUID2 + `">`,
			want: []string{"ldsk-" + testUUID2, "ldsk-" + testUUID},
		},
		{
			name: "src_after_other_attributes",
			body: `<img class="inline" alt="x" src="cid:ldsk-` + testUUID + `">`,
			want: []string{"ldsk-" + testUUID},
		},
		{
			name: "uppercase_cid_prefix_not_matched",
			body: `<img src="CID:ldsk-` + testUUID + `">`,
			want: []string{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := extractInlineContentIDs(tt.body)
			if len(got) != len(tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
			for i := range got {
				if got[i] != tt.want[i] {
					t.Errorf("index %d: got %q, want %q", i, got[i], tt.want[i])
				}
			}
		})
	}
}

func TestRewriteInlineImagesToCID(t *testing.T) {
	tests := []struct {
		name string
		body string
		want string
	}{
		{
			name: "empty_body",
			body: "",
			want: "",
		},
		{
			name: "no_change_when_no_uploads",
			body: `<p>hello world</p>`,
			want: `<p>hello world</p>`,
		},
		{
			name: "single_relative",
			body: `<img src="/uploads/` + testUUID + `">`,
			want: `<img src="cid:ldsk-` + testUUID + `">`,
		},
		{
			name: "absolute_url_with_query",
			body: `<img src="https://host.example.com/uploads/` + testUUID + `?sig=abc&exp=1">`,
			want: `<img src="cid:ldsk-` + testUUID + `">`,
		},
		{
			name: "s3_presigned_url_rewritten_to_cid",
			body: `<img class="inline-image" src="https://s3.ap-south-1.amazonaws.com/bucket/` + testUUID + `?X-Amz-Signature=abc">`,
			want: `<img class="inline-image" src="cid:ldsk-` + testUUID + `">`,
		},
		{
			name: "s3_presigned_url_with_html_entities_rewritten",
			body: `<img src="https://s3.ap-south-1.amazonaws.com/bucket/` + testUUID + `?X-Amz-Algorithm=AWS4-HMAC-SHA256&amp;X-Amz-Signature=abc&amp;X-Amz-Expires=300">`,
			want: `<img src="cid:ldsk-` + testUUID + `">`,
		},
		{
			name: "s3_nested_path_rewritten",
			body: `<img src="https://s3.amazonaws.com/bucket/childpath1/childpath2/` + testUUID + `?X-Amz-Signature=abc">`,
			want: `<img src="cid:ldsk-` + testUUID + `">`,
		},
		{
			name: "s3_virtual_hosted_rewritten",
			body: `<img src="https://bucket-name.s3.ap-south-1.amazonaws.com/` + testUUID + `?X-Amz-Signature=abc">`,
			want: `<img src="cid:ldsk-` + testUUID + `">`,
		},
		{
			name: "multiple_s3_urls_rewritten",
			body: `<img src="https://s3.amazonaws.com/b/` + testUUID + `?X-Amz-Signature=a">` +
				`<img src="https://s3.amazonaws.com/b/` + testUUID2 + `?X-Amz-Signature=b">`,
			want: `<img src="cid:ldsk-` + testUUID + `">` +
				`<img src="cid:ldsk-` + testUUID2 + `">`,
		},
		{
			name: "mixed_cid_and_s3_leaves_cid_alone",
			body: `<img src="cid:ldsk-` + testUUID + `">` +
				`<img src="https://s3.amazonaws.com/b/` + testUUID2 + `?X-Amz-Signature=x">`,
			want: `<img src="cid:ldsk-` + testUUID + `">` +
				`<img src="cid:ldsk-` + testUUID2 + `">`,
		},
		{
			name: "preserves_other_attributes",
			body: `<img class="inline-image" alt="hi" src="/uploads/` + testUUID + `">`,
			want: `<img class="inline-image" alt="hi" src="cid:ldsk-` + testUUID + `">`,
		},
		{
			name: "preserves_single_quotes",
			body: `<img src='/uploads/` + testUUID + `'>`,
			want: `<img src='cid:ldsk-` + testUUID + `'>`,
		},
		{
			name: "rewrites_multiple",
			body: `<img src="/uploads/` + testUUID + `"><img src="/uploads/` + testUUID2 + `">`,
			want: `<img src="cid:ldsk-` + testUUID + `"><img src="cid:ldsk-` + testUUID2 + `">`,
		},
		{
			name: "leaves_cid_form_alone",
			body: `<img src="cid:ldsk-` + testUUID + `">`,
			want: `<img src="cid:ldsk-` + testUUID + `">`,
		},
		{
			name: "leaves_non_uploads_alone",
			body: `<a href="/uploads/` + testUUID + `">link</a>`,
			want: `<a href="/uploads/` + testUUID + `">link</a>`,
		},
		{
			name: "is_idempotent",
			body: `<img src="cid:ldsk-` + testUUID + `">`,
			want: `<img src="cid:ldsk-` + testUUID + `">`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := rewriteInlineImagesToCID(tt.body)
			if got != tt.want {
				t.Errorf("\n got: %s\nwant: %s", got, tt.want)
			}
		})
	}

	// Round-trip: extract from URL form, rewrite, then extract again should
	// produce zero URL-form matches (only cid-form references remain).
	t.Run("round_trip_url_to_cid", func(t *testing.T) {
		body := `<img src="/uploads/` + testUUID + `">`
		rewritten := rewriteInlineImagesToCID(body)
		if strings.Contains(rewritten, "/uploads/") {
			t.Errorf("rewritten body still contains /uploads/: %s", rewritten)
		}
		leftover := extractInlineImageUUIDs(rewritten)
		if len(leftover) != 0 {
			t.Errorf("expected 0 URL-form UUIDs after rewrite, got %v", leftover)
		}
	})

	t.Run("round_trip_s3_presigned_to_cid", func(t *testing.T) {
		body := `<img class="inline-image" src="https://s3.ap-south-1.amazonaws.com/bucket/` + testUUID + `?X-Amz-Algorithm=AWS4-HMAC-SHA256&amp;X-Amz-Signature=abc&amp;X-Amz-Expires=300">`
		rewritten := rewriteInlineImagesToCID(body)
		if strings.Contains(rewritten, "amazonaws.com") {
			t.Errorf("rewritten body still contains presigned URL: %s", rewritten)
		}
		if strings.Contains(rewritten, "X-Amz-Signature") {
			t.Errorf("rewritten body still contains X-Amz-Signature: %s", rewritten)
		}
		leftover := extractInlineImageUUIDs(rewritten)
		if len(leftover) != 0 {
			t.Errorf("expected 0 URL-form UUIDs after rewrite, got %v", leftover)
		}
	})
}

func TestEmailFromAddress(t *testing.T) {
	tests := []struct {
		name   string
		from   string
		sender string
		want   string
	}{
		{"primary keeps inbox from", "Acme Support <support@acme.com>", "support@acme.com", "Acme Support <support@acme.com>"},
		{"alias takes inbox name", "Acme Support <support@acme.com>", "billing@acme.com", `"Acme Support" <billing@acme.com>`},
		{"alias without inbox name", "support@acme.com", "billing@acme.com", "billing@acme.com"},
	}
	m := &Manager{}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			inb := fromTestInbox{from: tt.from, primary: "support@acme.com"}
			if got := m.emailFromAddress(inb, models.Message{SenderType: models.SenderTypeContact}, tt.sender); got != tt.want {
				t.Errorf("emailFromAddress() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestMessageArticleIDs(t *testing.T) {
	tests := []struct {
		meta string
		want []int
	}{
		{`{"ai_assistant_id":1,"ai_article_ids":[12,12,0,-1,34]}`, []int{12, 34}},
		{`{"ai_assistant_id":1,"ai_article_ids":[]}`, []int{}},
		{`{"ai_article_ids":[12]}`, nil},
		{`{"ai_assistant_id":0,"ai_article_ids":[12]}`, nil},
		{`{"ai_assistant_id":1,"ai_article_ids":["12"]}`, nil},
		{`not-json`, nil},
	}
	for _, tt := range tests {
		if got := messageArticleIDs(json.RawMessage(tt.meta)); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("messageArticleIDs(%s) = %v, want %v", tt.meta, got, tt.want)
		}
	}
}

func TestRenderArticleReferences(t *testing.T) {
	lo := logf.New(logf.Opts{})
	m := Manager{
		articleReferenceStore: citationArticleStore{references: []hcmodels.ArticleReference{
			{ID: 12, Title: `Refunds <script> & "policy"`, HelpCenterSlug: "support", Locale: "en", Slug: "refunds"},
			{ID: 34, Title: "Delivery", HelpCenterSlug: "support", Locale: "fr", Slug: "delivery", CustomDomain: "https://help.example.com"},
		}},
		settingsStore: citationSettingsStore{rootURL: "https://desk.example.com/"},
		i18n:          testutil.NewI18n(t),
		lo:            &lo,
	}
	meta := json.RawMessage(`{"ai_assistant_id":1,"ai_article_ids":[12,34]}`)
	message := models.Message{Content: "<p>Answer.</p>", Meta: meta}
	m.RenderArticleReferences(&message)
	for _, part := range []string{"(1)", "(2)", "https://desk.example.com/hc/support/en/articles/refunds", "https://help.example.com/fr/articles/delivery", "Refunds &lt;script&gt; &amp; &#34;policy&#34;"} {
		if !strings.Contains(message.Content, part) {
			t.Errorf("rendered references missing %q: %s", part, message.Content)
		}
	}
	if strings.Contains(message.Content, "<script>") {
		t.Fatal("article title inserted unescaped HTML")
	}
	plain := stringutil.HTML2TextMarkdownLinks(message.Content)
	for _, url := range []string{"https://desk.example.com/hc/support/en/articles/refunds", "https://help.example.com/fr/articles/delivery"} {
		if !strings.Contains(plain, url) {
			t.Errorf("plain text email is missing %s", url)
		}
	}
	if string(meta) != string(message.Meta) || strings.Contains(string(message.Meta), "https://") {
		t.Fatal("message metadata changed or persisted an absolute URL")
	}
	m.settingsStore = citationSettingsStore{rootURL: "https://new.example.com"}
	message.Content = "<p>Answer.</p>"
	m.RenderArticleReferences(&message)
	if strings.Contains(message.Content, "https://desk.example.com") || !strings.Contains(message.Content, "https://new.example.com/hc/support/en/articles/refunds") {
		t.Fatal("references did not follow the current root URL")
	}
	for _, store := range []citationArticleStore{{}, {err: errors.New("lookup failed")}} {
		m.articleReferenceStore = store
		message.Content = "<p>Answer.</p>"
		m.RenderArticleReferences(&message)
		if message.Content != "<p>Answer.</p>" {
			t.Fatal("unavailable references changed the answer")
		}
	}
}

func TestInlineArticleReferences(t *testing.T) {
	references := []hcmodels.ArticleReference{
		{ID: 12, Title: "JWT {{name}}", URL: "https://help.example.com/jwt"},
		{ID: 34, Title: "Logout", URL: "https://help.example.com/logout"},
	}
	content := "<p>Use JWT.<!--ld-cite:12--> Log out.<!--ld-cite:34--> JWT again.<!--ld-cite:12--></p>"
	rendered := chatArticleReferencesHTML(content, references)
	for _, part := range []string{
		"Use JWT.<sup>",
		"Log out.<sup>",
		"JWT again.</p>",
		`title="JWT {{name}}"`,
		">(2)</a></sup>",
	} {
		if !strings.Contains(rendered, part) {
			t.Errorf("inline references missing %q: %s", part, rendered)
		}
	}
	if strings.Count(rendered, ">(1)</a></sup>") != 1 || strings.Contains(rendered, "ld-cite:") || strings.Contains(rendered, "<ul>") {
		t.Fatalf("unexpected inline references: %s", rendered)
	}
	if got := chatArticleReferencesHTML(content, nil /* references */); got != "<p>Use JWT. Log out. JWT again.</p>" {
		t.Fatalf("unavailable references changed the answer: %s", got)
	}
	if got := chatArticleReferencesHTML("<p>Answer.<!--ld-cite:999--></p>", references[:1]); strings.Contains(got, "ld-cite:") || !strings.Contains(got, "</p><p><sup>") {
		t.Fatalf("missing placement did not produce a numbered footer: %s", got)
	}
	for _, tt := range []struct {
		name    string
		content string
		count   int
	}{
		{"separate paragraphs", "<p>JWT.<!--ld-cite:12--> More JWT.<!--ld-cite:12--></p><p>JWT again.<!--ld-cite:12--></p>", 2},
		{"separate list items", "<ul><li>JWT.<!--ld-cite:12--> More JWT.<!--ld-cite:12--></li><li>JWT again.<!--ld-cite:12--></li></ul>", 2},
		{"inline formatting", "<p><strong>JWT.<!--ld-cite:12--></strong> More JWT.<!--ld-cite:12--></p>", 1},
		{"line breaks", "<p>JWT.<!--ld-cite:12--><br>More JWT.<!--ld-cite:12--></p>", 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := chatArticleReferencesHTML(tt.content, references[:1])
			if strings.Count(got, ">(1)</a></sup>") != tt.count || strings.Contains(got, "ld-cite:") {
				t.Fatalf("unexpected paragraph citations: %s", got)
			}
		})
	}
	lo := logf.New(logf.Opts{})
	m := Manager{
		articleReferenceStore: citationArticleStore{references: []hcmodels.ArticleReference{
			{ID: 12, Title: "JWT", HelpCenterSlug: "support", Locale: "en", Slug: "jwt"},
		}},
		settingsStore: citationSettingsStore{rootURL: "https://desk.example.com"},
		lo:            &lo,
	}
	message := models.Message{Content: content, Meta: json.RawMessage(`{"ai_assistant_id":1,"ai_article_ids":[12,34]}`)}
	data := map[string]any{}
	mailContent := m.emailTemplateContent(&message, data)
	if strings.Contains(mailContent, "ld-cite:") || strings.Contains(mailContent, "<sup>") {
		t.Fatalf("email retained widget markers: %s", mailContent)
	}
	if !strings.Contains(mailContent, ">(1)</a>") {
		t.Fatal("email lost its numbered references")
	}
}

func TestArticleReferencePublicURL(t *testing.T) {
	reference := hcmodels.ArticleReference{HelpCenterSlug: "support", Locale: "en", Slug: "refund policy"}
	for _, tt := range []struct{ root, custom, want string }{
		{"https://desk.example.com/", "", "https://desk.example.com/hc/support/en/articles/refund%20policy"},
		{"https://desk.example.com", "https://help.example.com/path", "https://help.example.com/en/articles/refund%20policy"},
		{"", "https://help.example.com", "https://help.example.com/en/articles/refund%20policy"},
		{"", "", ""},
		{"javascript:alert(1)", "", ""},
	} {
		reference.CustomDomain = tt.custom
		if got := reference.PublicURL(tt.root); got != tt.want {
			t.Errorf("PublicURL(%q, %q) = %q, want %q", tt.root, tt.custom, got, tt.want)
		}
	}
}

func TestContinuityEmailSubject(t *testing.T) {
	m := &Manager{subjectRefFormat: "#{ref}"}
	for _, tt := range []struct {
		name, text, saved, want string
	}{
		{"multiline", " Hello\n\n\tthere\r\nfriend ", "", "Hello there friend - #127"},
		{"normalize before truncation", "Hello\n" + strings.Repeat(" \t", 100) + "there", "", "Hello there - #127"},
		{"truncate normalized text", "Hello\n\t" + strings.Repeat("a", 100), "", "Hello " + strings.Repeat("a", 94) + "... - #127"},
		{"Unicode boundary", "\n" + strings.Repeat("界", 33) + "🙂", "", strings.Repeat("界", 33) + "... - #127"},
		{"exact limit", strings.Repeat("a", 100), "", strings.Repeat("a", 100) + " - #127"},
		{"empty", "", "", "#127"},
		{"blank", "\n\r\t ", "", "#127"},
		{"saved subject", "Different\nreply", "Original - #127", "Original - #127"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			conv := models.ContinuityConversation{ReferenceNumber: "127", ContinuityEmailSubject: null.StringFrom(tt.saved)}
			got := m.buildContinuityEmailSubject(conv, tt.text)
			if got != tt.want {
				t.Fatalf("subject = %q, want %q", got, tt.want)
			}
			if !utf8.ValidString(got) {
				t.Fatalf("subject contains invalid Unicode: %q", got)
			}
		})
	}
}

func TestContinuityEmailArticleReferences(t *testing.T) {
	lo := logf.New(logf.Opts{})
	m := Manager{
		articleReferenceStore: citationArticleStore{references: []hcmodels.ArticleReference{
			{ID: 12, Title: "Refund {{name}}", HelpCenterSlug: "support", Locale: "en", Slug: "refunds"},
		}},
		settingsStore: citationSettingsStore{rootURL: "https://desk.example.com"},
		i18n:          testutil.NewI18n(t),
		lo:            &lo,
	}
	messages := []models.ContinuityUnreadMessage{
		{Message: models.Message{Content: "<p>AI answer.</p>", Meta: json.RawMessage(`{"ai_assistant_id":1,"ai_article_ids":[12,12,0,-1]}`)}},
		{Message: models.Message{Content: "<p>Human answer. {{name}} {{ .Author.FirstName }} {{</p>"}},
	}
	stored := m.buildContinuityEmailContent(messages, "" /* websiteURL */)
	rendered, _ := m.renderContinuityEmailContent(messages, "" /* websiteURL */)
	wantURL := "https://desk.example.com/hc/support/en/articles/refunds"
	if strings.Count(rendered, wantURL) != 1 || !strings.Contains(rendered, `target="_blank"`) {
		t.Fatalf("offline email is missing article links: %s", rendered)
	}
	if !strings.Contains(rendered, ">(1)</a>") || strings.Contains(rendered, "Refund {{name}}") || strings.Contains(rendered, "Article references") {
		t.Fatalf("offline email should contain numbered links: %s", rendered)
	}
	message := models.Message{Content: rendered, Meta: json.RawMessage(`{"continuity_email":true}`)}
	data := map[string]any{"Author": map[string]any{"FirstName": "Agent"}}
	if m.emailTemplateContent(&message, data) != rendered || data["IsContinuityEmail"] != true {
		t.Fatal("offline email changed literal message content or lost its template flag")
	}
	if strings.Index(rendered, wantURL) > strings.Index(rendered, "Human answer.") {
		t.Fatal("article reference is attached to the wrong reply")
	}
	if !strings.Contains(stringutil.HTML2TextMarkdownLinks(rendered), wantURL) {
		t.Fatal("plain text offline email is missing the article URL")
	}
	if stored != m.buildContinuityEmailContent(messages, "" /* websiteURL */) || strings.Contains(stored, wantURL) {
		t.Fatal("rendering persisted an article URL in the saved email")
	}
	if again, _ := m.renderContinuityEmailContent(messages, "" /* websiteURL */); again != rendered {
		t.Fatal("rendering the offline email twice duplicated article references")
	}
	for _, store := range []citationArticleStore{{}, {err: errors.New("lookup failed")}} {
		m.articleReferenceStore = store
		if got, _ := m.renderContinuityEmailContent(messages, "" /* websiteURL */); got != stored {
			t.Fatal("unavailable references changed the offline email")
		}
	}
}

func TestOutgoingEmailRendering(t *testing.T) {
	db := testutil.NewDB(t, "outgoing_email_rendering")
	lo := logf.New(logf.Opts{})
	lang := testutil.NewI18n(t)
	templates, err := template.New(&lo, db, nil /** webTpls **/, nil /** tpls **/, nil /** funcMap **/, lang, "UTC")
	if err != nil {
		t.Fatal(err)
	}
	agent := umodels.User{FirstName: "Alex"}
	if err := db.Get(&agent.ID, `INSERT INTO users (type, first_name, email) VALUES ('agent', $1, 'alex@example.com') RETURNING id`, agent.FirstName); err != nil {
		t.Fatal(err)
	}
	m := &Manager{lo: &lo, i18n: lang, template: templates, userStore: replyUserStore{agent: agent}}
	if err := dbutil.ScanSQLFile("queries.sql", &m.q, db, efs); err != nil {
		t.Fatal(err)
	}
	var conv models.Conversation
	if err := db.Get(&conv, `
		WITH contact AS (
			INSERT INTO users (type, first_name, last_name, email)
			VALUES ('contact', '<i>Sam</i>', 'A & B', 'sam@example.com') RETURNING id
		), mailbox AS (
			INSERT INTO inboxes (channel, name, "from") VALUES ('email', 'Support', 'help@example.com') RETURNING id
		)
		INSERT INTO conversations (contact_id, inbox_id, status_id, subject)
		SELECT contact.id, mailbox.id, (SELECT id FROM conversation_statuses LIMIT 1), 'A & <b>B</b> {{ .Author.FirstName }}'
		FROM contact, mailbox
		RETURNING id, uuid, contact_id`); err != nil {
		t.Fatal(err)
	}
	db.MustExec(`INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, content_type, text_content, private, meta)
		VALUES ($1, $2, 'contact', 'incoming', 'received', 'text', $3, false, '{}'),
		       ($1, $2, 'contact', 'incoming', 'received', 'text', '   ', false, '{}'),
		       ($1, $4, 'agent', 'outgoing', 'sent', 'text', 'Earlier & public', false, '{"to":["sam@example.com"]}'),
		       ($1, $4, 'agent', 'outgoing', 'sent', 'text', 'Private note', true, '{"to":["sam@example.com"]}')`,
		conv.ID, conv.ContactID, "One & two\n<em>Three</em>\n\nOn Tue wrote:\n> Old reply", agent.ID)

	const editor = `<p>Hello <strong>{{ .Contact.FirstName }}</strong></p><p>Regarding {{ .Conversation.Subject }}</p>`
	const wantReply = `<p>Hello <strong>&lt;i&gt;Sam&lt;/i&gt;</strong></p><p>Regarding A &amp; &lt;b&gt;B&lt;/b&gt; {{ .Author.FirstName }}</p>`
	reply := m.RenderStaffTemplate(conv.UUID, agent.ID, editor)
	if reply != wantReply {
		t.Fatalf("editor reply = %q, want %q", reply, wantReply)
	}
	msg := models.Message{
		ID:             insertPendingMessage(t, db, conv.ID, agent.ID, reply),
		ConversationID: conv.ID, ConversationUUID: conv.UUID, SenderID: agent.ID, Content: reply,
	}
	render := func(t *testing.T, message models.Message, want string) {
		t.Helper()
		if err := m.RenderMessageInTemplate(inbox.ChannelEmail, &message); err != nil {
			t.Fatal(err)
		}
		if message.Content != want {
			t.Fatalf("outgoing email = %q, want %q", message.Content, want)
		}
	}
	t.Run("without a default layout", func(t *testing.T) {
		render(t, msg, wantReply)
	})

	const layout = `<header>{{ .Recipient.FullName }}</header>{{ template "content" . }}` +
		`{{ range .PreviousMessages }}<blockquote>{{ .SenderName }} ({{ .SenderEmail }})<br>{{ .Content }}</blockquote>{{ end }}` +
		`<footer>{{ .Author.FirstName }}</footer>`
	if _, err := templates.Create(tmodels.Template{Name: "With history", Type: template.TypeEmailOutgoing, Body: layout, IsDefault: true}); err != nil {
		t.Fatal(err)
	}
	const header = `<header>&lt;i&gt;Sam&lt;/i&gt; A &amp; B</header>`
	const history = `<blockquote>Alex (alex@example.com)<br>Earlier &amp; public</blockquote>` +
		`<blockquote>&lt;i&gt;Sam&lt;/i&gt; A &amp; B (sam@example.com)<br>One &amp; two<br>&lt;em&gt;Three&lt;/em&gt;</blockquote>`
	const footer = `<footer>Alex</footer>`
	t.Run("include public history without quoted replies", func(t *testing.T) {
		render(t, msg, header+wantReply+history+footer)
	})
	t.Run("omit history for continuity emails", func(t *testing.T) {
		continuity := msg
		continuity.Meta = json.RawMessage(`{"continuity_email":true}`)
		continuity.MessageReceiverID = conv.ContactID
		continuity.To = []string{"sam@example.com"}
		render(t, continuity, header+wantReply+footer)
		continuity.MessageReceiverID = agent.ID
		if err := m.RenderMessageInTemplate(inbox.ChannelEmail, &continuity); err == nil {
			t.Fatal("rendered continuity email for a different contact")
		}
		continuity.MessageReceiverID = conv.ContactID
		continuity.To = []string{"old@example.com"}
		if err := m.RenderMessageInTemplate(inbox.ChannelEmail, &continuity); err == nil {
			t.Fatal("rendered continuity email for an outdated address")
		}
	})
	t.Run("missing conversation preserves the draft and stops email delivery", func(t *testing.T) {
		missing := msg
		missing.ConversationUUID = testUUID
		if got := m.RenderStaffTemplate(missing.ConversationUUID, agent.ID, editor); got != editor {
			t.Fatalf("draft changed to %q", got)
		}
		if err := m.RenderMessageInTemplate(inbox.ChannelEmail, &missing); err == nil || missing.Content != reply {
			t.Fatalf("missing conversation returned %q, %v", missing.Content, err)
		}
	})
	t.Run("missing sender", func(t *testing.T) {
		unavailable := errors.New("sender unavailable")
		withoutSender := &Manager{q: m.q, lo: &lo, i18n: lang, userStore: replyUserStore{err: unavailable}}
		if _, err := withoutSender.BuildTemplateData(conv.UUID, agent.ID); !errors.Is(err, unavailable) {
			t.Fatalf("expected sender error, got %v", err)
		}
	})
	t.Run("layout without a visible reply stops delivery", func(t *testing.T) {
		const hidden = `{{ if .IsContinuityEmail }}{{ template "content" . }}{{ end }}`
		db.MustExec(`UPDATE templates SET body = $1 WHERE is_default`, hidden)
		t.Cleanup(func() { db.MustExec(`UPDATE templates SET body = $1 WHERE is_default`, layout) })
		hiddenReply := msg
		if err := m.RenderMessageInTemplate(inbox.ChannelEmail, &hiddenReply); err == nil || hiddenReply.Content != "" {
			t.Fatalf("hidden reply returned %q, %v", hiddenReply.Content, err)
		}
	})
	t.Run("missing history still sends the reply", func(t *testing.T) {
		if err := m.q.GetPreviousMessages.Close(); err != nil {
			t.Fatal(err)
		}
		render(t, msg, header+wantReply+footer)
	})
}

func TestMessageRenderingOutsideEmail(t *testing.T) {
	lo := logf.New(logf.Opts{})
	m := &Manager{lo: &lo}
	for _, channel := range []string{inbox.ChannelLiveChat, inbox.ChannelWhatsApp} {
		t.Run(channel, func(t *testing.T) {
			const reply = "Thanks for your message"
			msg := models.Message{Content: reply}
			if err := m.RenderMessageInTemplate(channel, &msg); err != nil || msg.Content != reply {
				t.Fatalf("chat reply = %q, %v", msg.Content, err)
			}
		})
	}
	if err := m.RenderMessageInTemplate("unknown", &models.Message{}); err == nil {
		t.Fatal("accepted unknown inbox channel")
	}
}

func TestEmailTemplateArticleReferences(t *testing.T) {
	lo := logf.New(logf.Opts{})
	for _, title := range []string{"Refund {{name}}", "Refund {{ .Author.FirstName }}", "Refund {{", `<script> & "refunds"`} {
		t.Run(title, func(t *testing.T) {
			m := Manager{
				articleReferenceStore: citationArticleStore{references: []hcmodels.ArticleReference{
					{ID: 12, Title: title, HelpCenterSlug: "support", Locale: "en", Slug: "refunds"},
					{ID: 34, Title: "Delivery", HelpCenterSlug: "support", Locale: "fr", Slug: "delivery", CustomDomain: "https://help.example.com"},
				}},
				settingsStore: citationSettingsStore{rootURL: "https://desk.example.com"},
				lo:            &lo,
			}
			message := models.Message{
				Content: "<p>Hello {{ .Author.FirstName }}.</p>",
				Meta:    json.RawMessage(`{"ai_assistant_id":1,"ai_article_ids":[12,34]}`),
			}
			data := map[string]any{"Author": map[string]any{"FirstName": "Agent"}}
			content := m.emailTemplateContent(&message, data)
			want := `<p>Hello {{ .Author.FirstName }}.</p><p><a href="https://desk.example.com/hc/support/en/articles/refunds" target="_blank" rel="noopener noreferrer">(1)</a> <a href="https://help.example.com/fr/articles/delivery" target="_blank" rel="noopener noreferrer">(2)</a></p>`
			if content != want || data["IsContinuityEmail"] != false {
				t.Fatalf("unexpected email content: %s", content)
			}
			plain := stringutil.HTML2TextMarkdownLinks(content)
			for _, part := range []string{"(1)", "(2)", "https://desk.example.com/hc/support/en/articles/refunds", "https://help.example.com/fr/articles/delivery"} {
				if !strings.Contains(plain, part) {
					t.Errorf("plain text email is missing %q: %s", part, plain)
				}
			}
			if again := m.emailTemplateContent(&message, data); again != content {
				t.Fatal("preparing the email twice duplicated article references")
			}
			for _, store := range []citationArticleStore{{}, {err: errors.New("lookup failed")}} {
				m.articleReferenceStore = store
				if got := m.emailTemplateContent(&message, data); got != message.Content {
					t.Fatal("unavailable references changed the email content")
				}
			}
		})
	}
}

func TestArticleReferenceBatchLookups(t *testing.T) {
	renderers := []struct {
		name   string
		render func(*Manager, []models.Message) string
	}{
		{"messages", func(m *Manager, messages []models.Message) string {
			m.RenderMessagesArticleReferences(messages)
			var output strings.Builder
			for _, message := range messages {
				output.WriteString(message.Content)
			}
			return output.String()
		}},
		{"transcript", func(m *Manager, messages []models.Message) string {
			return string(m.BuildTranscript(models.Conversation{}, messages, time.Time{} /* downloadedAt */))
		}},
		{"offline email", func(m *Manager, messages []models.Message) string {
			unread := make([]models.ContinuityUnreadMessage, len(messages))
			for i, message := range messages {
				unread[i].Message = message
			}
			content, _ := m.renderContinuityEmailContent(unread, "" /* websiteURL */)
			return content
		}},
	}
	for _, renderer := range renderers {
		t.Run(renderer.name, func(t *testing.T) {
			lo := logf.New(logf.Opts{})
			articleLookups, settingsLookups := 0, 0
			m := Manager{
				articleReferenceStore: citationArticleStore{
					references: []hcmodels.ArticleReference{
						{ID: 12, Title: "Refund policy", HelpCenterSlug: "support", Locale: "en", Slug: "refunds"},
						{ID: 34, Title: "Delivery", HelpCenterSlug: "support", Locale: "en", Slug: "delivery"},
					},
					lookups: &articleLookups,
				},
				settingsStore: citationSettingsStore{rootURL: "https://desk.example.com", lookups: &settingsLookups},
				i18n:          testutil.NewI18n(t),
				lo:            &lo,
			}
			messages := make([]models.Message, 151)
			for i := range 150 {
				messages[i] = models.Message{
					Content: "<p>AI answer.</p>",
					Meta:    json.RawMessage(`{"ai_assistant_id":1,"ai_article_ids":[34,12,34,0,-1,999]}`),
				}
			}
			messages[150].Content = "<p>Human answer.</p>"
			output := renderer.render(&m, messages)
			if articleLookups != 1 || settingsLookups != 1 {
				t.Fatalf("150 replies made %d article lookups and %d settings lookups", articleLookups, settingsLookups)
			}
			for _, slug := range []string{"delivery", "refunds"} {
				if count := strings.Count(output, "https://desk.example.com/hc/support/en/articles/"+slug); count != 150 {
					t.Errorf("article %s appeared %d times, want 150", slug, count)
				}
			}
			if strings.Index(output, "/articles/delivery") > strings.Index(output, "/articles/refunds") {
				t.Fatal("batch lookup changed citation order")
			}
			if strings.Contains(messages[150].Content, "href=") {
				t.Fatal("uncited reply gained article links")
			}
			articleLookups, settingsLookups = 0, 0
			renderer.render(&m, []models.Message{{Content: "<p>Human answer.</p>"}})
			renderer.render(&m, nil /* messages */)
			if articleLookups != 0 || settingsLookups != 0 {
				t.Fatal("uncited or empty batches performed reference lookups")
			}
		})
	}
}

type headerUpgradeUserStore struct {
	userStore
	upgrades int
}

func (s *headerUpgradeUserStore) Get(int, string, []string) (umodels.User, error) {
	return umodels.User{}, envelope.NewError(envelope.NotFoundError, "no contact", nil)
}

func (s *headerUpgradeUserStore) UpgradeVisitorToContact(int, string) (bool, error) {
	s.upgrades++
	return true, nil
}

func TestOriginalSenderHeaderDoesNotUpgradeVisitor(t *testing.T) {
	db := testutil.NewDB(t, "original_sender_header_upgrade")
	lo := logf.New(logf.Opts{})
	var visitorID, inboxID int
	if err := db.Get(&visitorID, `INSERT INTO users (type, email, first_name, last_name) VALUES ('visitor', 'visitor@example.com', 'Visitor', '') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&inboxID, `INSERT INTO inboxes (name, channel) VALUES ('Chat', 'livechat') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	var conv models.Conversation
	if err := db.Get(&conv, `INSERT INTO conversations (contact_id, inbox_id, status_id)
		VALUES ($1, $2, (SELECT id FROM conversation_statuses LIMIT 1)) RETURNING id, uuid`, visitorID, inboxID); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name        string
		email       string
		fromHeader  bool
		wantSender  int
		wantUpgrade int
	}{
		{name: "visitor's address in From", email: "Visitor@example.com", wantSender: visitorID, wantUpgrade: 1},
		{name: "visitor's address in configured header", email: "visitor@example.com", fromHeader: true, wantSender: visitorID},
		{name: "other address", email: "other@example.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			users := &headerUpgradeUserStore{}
			lang := testutil.NewI18n(t)
			inboxes, err := inbox.New(&lo, db, lang, "0123456789abcdef0123456789abcdef" /** encryptionKey **/)
			if err != nil {
				t.Fatal(err)
			}
			m := &Manager{lo: &lo, i18n: lang, userStore: users, inboxStore: inboxes, wsHub: ws.NewHub(&lo, nil /** userStore **/)}
			if err := dbutil.ScanSQLFile("queries.sql", &m.q, db, efs); err != nil {
				t.Fatal(err)
			}
			in := &models.IncomingMessage{
				Contact:                     models.IncomingContact{Email: null.StringFrom(tc.email)},
				ContactFromHeader:           tc.fromHeader,
				ConversationUUIDFromReplyTo: conv.UUID,
			}
			sender, conversationID, _, err := m.resolveByPlusAddress(in)
			if err != nil {
				t.Fatal(err)
			}
			if sender != tc.wantSender || users.upgrades != tc.wantUpgrade {
				t.Fatalf("sender = %d, upgrades = %d, want %d, %d", sender, users.upgrades, tc.wantSender, tc.wantUpgrade)
			}
			if conversationID != conv.ID {
				t.Fatalf("conversation = %d, want %d: the mail should still thread", conversationID, conv.ID)
			}
		})
	}
}

func TestReplaceContentIDs(t *testing.T) {
	const uuid = "9a4f0a03-7b36-4e05-aacd-4eb04947a79d"
	stored := map[string]string{"1": uuid + "_1", "10": uuid + "_10", "ldsk-x": "ldsk-x", "id": uuid + "_cid:1"}
	got := replaceContentIDs(`<img src="cid:1"><img src="cid:10"><img src="cid:ldsk-x"><img src="cid:id">`, stored)
	want := fmt.Sprintf(`<img src="cid:%[1]s_1"><img src="cid:%[1]s_10"><img src="cid:ldsk-x"><img src="cid:%[1]s_cid:1">`, uuid)
	if got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	const plain = `<p>No attachments, cid:1</p>`
	if got := replaceContentIDs(plain, map[string]string{}); got != plain {
		t.Fatalf("got %s, want %s", got, plain)
	}
}
