package conversation

import (
	"errors"
	htmltemplate "html/template"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	authzmodels "github.com/abhinavxd/libredesk/internal/authz/models"
	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/dbutil"
	notifier "github.com/abhinavxd/libredesk/internal/notification"
	nchannels "github.com/abhinavxd/libredesk/internal/notification/channels"
	nmodels "github.com/abhinavxd/libredesk/internal/notification/models"
	tmodels "github.com/abhinavxd/libredesk/internal/team/models"
	"github.com/abhinavxd/libredesk/internal/template"
	"github.com/abhinavxd/libredesk/internal/testutil"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/jmoiron/sqlx"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

type replyUserStore struct {
	userStore
	agent umodels.User
	err   error
}

type replyPreferences struct {
	recipients []int
	channels   []nmodels.NotificationChannel
	err        error
	mu         sync.Mutex
}

type countingPush struct {
	count int
}

type automationEmailRecorder struct {
	deliveries []nchannels.Delivery
}

func (p *countingPush) Send(int, nmodels.PushPayload, nmodels.NotificationReference) bool {
	p.count++
	return true
}

func (s replyUserStore) Get(int, string, []string) (umodels.User, error) {
	return umodels.User{FirstName: "Contact"}, nil
}

func (s replyUserStore) GetAgentCachedOrLoad(int) (umodels.User, error) { return s.agent, s.err }

func (p *replyPreferences) EnabledChannels(ids []int, _ nmodels.NotificationType) (map[int][]nmodels.NotificationChannel, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.recipients = append(p.recipients, ids...)
	if p.err != nil {
		return nil, p.err
	}
	enabled := make(map[int][]nmodels.NotificationChannel)
	if len(p.channels) > 0 {
		for _, id := range ids {
			enabled[id] = slices.Clone(p.channels)
		}
	}
	return enabled, nil
}

func (p *automationEmailRecorder) Channel() nmodels.NotificationChannel {
	return nmodels.NotificationChannelEmail
}

func (p *automationEmailRecorder) Send(delivery nchannels.Delivery) nchannels.Result {
	p.deliveries = append(p.deliveries, delivery)
	return nchannels.Result{Sent: delivery.Recipient.Email != nil}
}

func TestAutomationNotifyUsesSystemLayout(t *testing.T) {
	body, err := os.ReadFile("../../static/email-templates/base.html")
	if err != nil {
		t.Fatal(err)
	}
	funcs := htmltemplate.FuncMap{
		"RootURL":   func() string { return "https://support.example.com" },
		"SiteName":  func() string { return "Support" },
		"LogoURL":   func() string { return "" },
		"BrandFont": func() string { return "Geist" },
		"L":         func() any { return testutil.NewI18n(t) },
	}
	layout := htmltemplate.Must(htmltemplate.New("base").Funcs(funcs).Parse(string(body)))
	templates := &template.Manager{}
	if err := templates.Reload(nil /** webTpls **/, layout, funcs); err != nil {
		t.Fatal(err)
	}
	agent := umodels.User{ID: 42, FirstName: "Agent", Email: null.StringFrom("agent@example.com"), Enabled: true}
	conv := models.Conversation{ID: 7, UUID: "conversation-a", ReferenceNumber: "C-7"}
	subject := "Conversation needs review"
	for _, message := range []string{
		"Review this conversation.\nKeep the customer informed.",
		`Keep <script>alert("test")</script> and {{ .Author.FullName }} as message text.`,
	} {
		t.Run(message, func(t *testing.T) {
			lo := logf.New(logf.Opts{})
			recorder := &automationEmailRecorder{}
			m := &Manager{
				lo:        &lo,
				userStore: replyUserStore{agent: agent},
				template:  templates,
				dispatcher: notifier.NewDispatcher(notifier.DispatcherOpts{
					Pipeline: nchannels.NewPipeline(recorder),
					Prefs:    &replyPreferences{channels: []nmodels.NotificationChannel{nmodels.NotificationChannelEmail}},
				}),
			}
			if err := m.notifyAutomation(subject, message, []string{"user:42"}, conv); err != nil {
				t.Fatal(err)
			}
			if len(recorder.deliveries) != 1 {
				t.Fatalf("email deliveries = %d, want 1", len(recorder.deliveries))
			}
			delivery := recorder.deliveries[0]
			email := delivery.Recipient.Email
			if email == nil || email.Subject != subject || email.Recipient != agent.Email.String || delivery.Recipient.UserID != agent.ID {
				t.Fatalf("automation email changed subject or recipient: %+v", delivery)
			}
			for _, want := range []string{
				htmltemplate.HTMLEscapeString(message),
				"<!doctype html>",
				"</html>",
				"support.example.com/images/logo.png",
				"Powered by",
				"support.example.com/inboxes/all/conversation/conversation-a",
			} {
				if !strings.Contains(email.Content, want) {
					t.Errorf("automation email missing %q", want)
				}
			}
			if strings.Contains(email.Content, "Best regards") || strings.Contains(email.Content, "<script>") {
				t.Fatal("automation email added a signature or interpreted message HTML")
			}
		})
	}
}

func TestNotifyNewReplyChecksParticipantAccess(t *testing.T) {
	db := testutil.NewDB(t, "reply_access")
	var agentID, inboxID int
	if err := db.Get(&agentID, `INSERT INTO users (type, email, first_name, last_name) VALUES ('agent', 'participant@example.com', 'Agent', '') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&inboxID, `INSERT INTO inboxes (name, channel) VALUES ('Test', 'email') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	var conv models.Conversation
	if err := db.Get(&conv, `INSERT INTO conversations (contact_id, inbox_id, status_id) VALUES ($1, $2, (SELECT id FROM conversation_statuses LIMIT 1)) RETURNING id, uuid`, agentID, inboxID); err != nil {
		t.Fatal(err)
	}
	db.MustExec(`INSERT INTO conversation_participants (conversation_id, user_id) VALUES ($1, $2)`, conv.ID, agentID)
	db.MustExec(`INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status) VALUES ($1, $2, 'agent', 'outgoing', 'sent')`, conv.ID, agentID)
	var q struct {
		Participants *sqlx.Stmt `query:"get-conversation-participant-agents"`
	}
	if err := dbutil.ScanSQLFile("queries.sql", &q, db, efs); err != nil {
		t.Fatal(err)
	}
	lo := logf.New(logf.Opts{})
	for _, tt := range []struct {
		name        string
		permissions []string
		enabled     bool
		err         error
		want        bool
	}{
		{"former assignee", []string{authzmodels.PermConversationsRead, authzmodels.PermConversationsReadAssigned}, true, nil, false},
		{"read all", []string{authzmodels.PermConversationsRead, authzmodels.PermConversationsReadAll}, true, nil, true},
		{"missing base permission", []string{authzmodels.PermConversationsReadAll}, true, nil, false},
		{"disabled", []string{authzmodels.PermConversationsRead, authzmodels.PermConversationsReadAll}, false, nil, false},
		{"load failed", nil, true, errors.New("unavailable"), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := &Manager{
				lo: &lo,
				userStore: replyUserStore{
					agent: umodels.User{ID: agentID, Enabled: tt.enabled, Permissions: tt.permissions},
					err:   tt.err,
				},
			}
			m.q.GetConversationParticipantAgents = q.Participants
			conv.AssignedUserID = null.IntFrom(agentID + 1)
			recipients := m.replyNotificationParticipants(conv, agentID+1)
			if got := slices.ContainsFunc(recipients, func(recipient umodels.User) bool { return recipient.ID == agentID }); got != tt.want {
				t.Fatalf("participant eligible = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestNotifyNewReplyChecksAssigneeAccess(t *testing.T) {
	lo := logf.New(logf.Opts{})
	for _, tt := range []struct {
		name        string
		enabled     bool
		permissions []string
		want        bool
	}{
		{"assigned access", true, []string{authzmodels.PermConversationsRead, authzmodels.PermConversationsReadAssigned}, true},
		{"disabled", false, []string{authzmodels.PermConversationsRead, authzmodels.PermConversationsReadAssigned}, false},
		{"missing base permission", true, []string{authzmodels.PermConversationsReadAssigned}, false},
		{"missing assignment access", true, []string{authzmodels.PermConversationsRead}, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m := &Manager{lo: &lo, userStore: replyUserStore{agent: umodels.User{ID: 42, Enabled: tt.enabled, Permissions: tt.permissions}}}
			recipients := m.replyNotificationAssignee(models.Conversation{AssignedUserID: null.IntFrom(42)}, 7, nmodels.NotificationTypeNewReply)
			if got := slices.ContainsFunc(recipients, func(recipient umodels.User) bool { return recipient.ID == 42 }); got != tt.want {
				t.Fatalf("assignee eligible = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestReplyParticipantsRequireAgentMessage(t *testing.T) {
	db := testutil.NewDB(t, "reply_participant_messages")
	var agentID, inboxID int
	if err := db.Get(&agentID, `INSERT INTO users (type, email, first_name, last_name) VALUES ('agent', 'participant@example.com', 'Agent', '') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&inboxID, `INSERT INTO inboxes (name, channel) VALUES ('Test', 'email') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	var q struct {
		Participants    *sqlx.Stmt `query:"get-conversation-participant-agents"`
		AllParticipants *sqlx.Stmt `query:"get-conversation-participants"`
	}
	if err := dbutil.ScanSQLFile("queries.sql", &q, db, efs); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name               string
		message            string
		senderType         string
		private            bool
		other              bool
		missingParticipant bool
		count              int
		want               int
	}{
		{name: "no messages"},
		{name: "tag activity", message: models.MessageActivity, senderType: models.SenderTypeAgent, private: true, count: 2},
		{name: "contact reply", message: models.MessageIncoming, senderType: models.SenderTypeContact, count: 1},
		{name: "reply elsewhere", message: models.MessageOutgoing, senderType: models.SenderTypeAgent, other: true, count: 1},
		{name: "agent reply", message: models.MessageOutgoing, senderType: models.SenderTypeAgent, count: 1, want: 1},
		{name: "reply without participant", message: models.MessageOutgoing, senderType: models.SenderTypeAgent, missingParticipant: true, count: 1},
		{name: "internal note", message: models.MessageOutgoing, senderType: models.SenderTypeAgent, private: true, count: 1},
		{name: "repeated replies", message: models.MessageOutgoing, senderType: models.SenderTypeAgent, count: 3, want: 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var conv models.Conversation
			if err := db.Get(&conv, `INSERT INTO conversations (contact_id, inbox_id, status_id) VALUES ($1, $2, (SELECT id FROM conversation_statuses LIMIT 1)) RETURNING id, uuid`, agentID, inboxID); err != nil {
				t.Fatal(err)
			}
			if !tt.missingParticipant {
				db.MustExec(`INSERT INTO conversation_participants (conversation_id, user_id) VALUES ($1, $2)`, conv.ID, agentID)
			}
			messageConversationID := conv.ID
			if tt.other {
				if err := db.Get(&messageConversationID, `INSERT INTO conversations (contact_id, inbox_id, status_id) VALUES ($1, $2, (SELECT id FROM conversation_statuses LIMIT 1)) RETURNING id`, agentID, inboxID); err != nil {
					t.Fatal(err)
				}
			}
			for range tt.count {
				db.MustExec(`INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, private) VALUES ($1, $2, $3, $4, 'sent', $5)`, messageConversationID, agentID, tt.senderType, tt.message, tt.private)
			}
			var participants []umodels.User
			if err := q.Participants.Select(&participants, conv.UUID); err != nil {
				t.Fatal(err)
			}
			if len(participants) != tt.want {
				t.Fatalf("participants = %d, want %d", len(participants), tt.want)
			}
			var allParticipants []models.ConversationParticipant
			if err := q.AllParticipants.Select(&allParticipants, conv.UUID); err != nil {
				t.Fatal(err)
			}
			wantVisible := 1
			if tt.missingParticipant {
				wantVisible = 0
			}
			if len(allParticipants) != wantVisible {
				t.Fatalf("visible participants = %d, want %d", len(allParticipants), wantVisible)
			}
		})
	}
}

func TestReplyNotificationsAlertForEveryMessage(t *testing.T) {
	db := testutil.NewDB(t, "reply_notification_history")
	var userID, inboxID int
	if err := db.Get(&userID, `INSERT INTO users (type, email, first_name, last_name) VALUES ('agent', 'history@example.com', 'Agent', '') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&inboxID, `INSERT INTO inboxes (name, channel) VALUES ('Test', 'email') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	var conv models.Conversation
	if err := db.Get(&conv, `INSERT INTO conversations (contact_id, inbox_id, status_id) VALUES ($1, $2, (SELECT id FROM conversation_statuses LIMIT 1)) RETURNING id, uuid`, userID, inboxID); err != nil {
		t.Fatal(err)
	}
	var messageID int
	if err := db.Get(&messageID, `INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, content, text_content, created_at) VALUES ($1, $2, 'contact', 'incoming', 'received', 'Old reply', 'Old reply', $3) RETURNING id`, conv.ID, userID, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}

	var q struct {
		Participants *sqlx.Stmt `query:"get-conversation-participant-agents"`
	}
	if err := dbutil.ScanSQLFile("queries.sql", &q, db, efs); err != nil {
		t.Fatal(err)
	}
	lo := logf.New(logf.Opts{})
	i18n := testutil.NewI18n(t)
	inApp, err := notifier.NewUserNotificationManager(notifier.UserNotificationOpts{DB: db, Lo: &lo, I18n: i18n})
	if err != nil {
		t.Fatal(err)
	}
	emailQueue, err := notifier.NewEmailQueue(notifier.EmailQueueOpts{DB: db, Lo: &lo})
	if err != nil {
		t.Fatal(err)
	}
	layout := htmltemplate.Must(htmltemplate.New("base").Parse(`{{ define "header" }}<html><body>{{ end }}{{ define "footer" }}</body></html>{{ end }}`))
	templates, err := template.New(&lo, db, nil, layout, htmltemplate.FuncMap{"RootURL": func() string { return "http://localhost" }, "SiteName": func() string { return "" }, "L": func() any { return i18n }}, i18n)
	if err != nil {
		t.Fatal(err)
	}
	conv.AssignedUserID = null.IntFrom(userID)

	newManager := func(channels ...nmodels.NotificationChannel) *Manager {
		db.MustExec(`DELETE FROM notification_email_queue`)
		db.MustExec(`DELETE FROM user_notifications`)
		m := &Manager{lo: &lo, i18n: i18n, template: templates,
			userStore: replyUserStore{agent: umodels.User{ID: userID, Email: null.StringFrom("history@example.com"), Enabled: true, Permissions: []string{authzmodels.PermConversationsRead, authzmodels.PermConversationsReadAssigned}}},
			dispatcher: notifier.NewDispatcher(notifier.DispatcherOpts{
				Pipeline: nchannels.NewPipeline(nchannels.NewInApp(inApp, nil, &lo), nchannels.NewEmail(emailQueue)),
				Prefs:    &replyPreferences{channels: channels},
			}),
		}
		m.q.GetConversationParticipantAgents = q.Participants
		return m
	}
	notifications := func() int {
		var count int
		db.Get(&count, `SELECT count(*) FROM user_notifications`)
		return count
	}
	message := models.Message{ID: messageID, SenderID: userID + 1, CreatedAt: time.Now().UTC().Truncate(time.Microsecond)}

	t.Run("each reply creates an in-app alert", func(t *testing.T) {
		m := newManager(nmodels.NotificationChannelInApp)

		m.NotifyNewReply(conv, message, false)
		if notifications() != 1 {
			t.Fatalf("notifications after first reply = %d, want 1", notifications())
		}

		next := message
		next.CreatedAt = message.CreatedAt.Add(time.Second)
		m.NotifyNewReply(conv, next, false)
		if notifications() != 2 {
			t.Fatalf("notifications after second reply = %d, want 2", notifications())
		}

		m.NotifyNewReply(conv, next, true)
		if notifications() != 3 {
			t.Fatalf("notifications after reopened reply = %d, want 3", notifications())
		}
	})

	t.Run("reply notifications remove quoted text", func(t *testing.T) {
		m := newManager(nmodels.NotificationChannelInApp, nmodels.NotificationChannelEmail)
		replyConversation := conv
		replyConversation.Subject = null.StringFrom("Conversation subject")
		reply := message
		reply.ContentType = models.ContentTypeHTML
		reply.Content = `<div>Live chat reply</div><div class="gmail_quote gmail_quote_container"><blockquote>Earlier message</blockquote></div>`
		reply.TextContent = "Live chat reply\nEarlier message"
		m.NotifyNewReply(replyConversation, reply, false)

		var body string
		db.Get(&body, `SELECT body FROM user_notifications LIMIT 1`)
		if body != "Live chat reply" {
			t.Fatalf("notification body = %q, want fresh reply", body)
		}

		var emailContent string
		db.Get(&emailContent, `SELECT content FROM notification_email_queue LIMIT 1`)
		if !strings.Contains(emailContent, "Live chat reply") || strings.Contains(emailContent, "Earlier message") {
			t.Fatalf("queued email contains quoted history: %q", emailContent)
		}
	})

	t.Run("assignment body falls back to last message", func(t *testing.T) {
		m := newManager(nmodels.NotificationChannelInApp)
		assigned := conv
		assigned.LastMessage = null.StringFrom("Live chat opening message")
		if err := m.NotifyAssignment([]int{userID}, assigned); err != nil {
			t.Fatal(err)
		}

		var body string
		db.Get(&body, `SELECT body FROM user_notifications LIMIT 1`)
		if body != assigned.LastMessage.String {
			t.Fatalf("notification body = %q, want %q", body, assigned.LastMessage.String)
		}
	})

	t.Run("assignment survives a broken email template", func(t *testing.T) {
		var originalBody string
		if err := db.Get(&originalBody, `SELECT body FROM templates WHERE name = $1`, template.TmplConversationAssigned); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			db.MustExec(`UPDATE templates SET body = $1 WHERE name = $2`, originalBody, template.TmplConversationAssigned)
		})
		db.MustExec(`UPDATE templates SET body = $1 WHERE name = $2`, "{{", template.TmplConversationAssigned)
		m := newManager(nmodels.NotificationChannelInApp, nmodels.NotificationChannelEmail, nmodels.NotificationChannelPush)
		push := &countingPush{}
		m.dispatcher = notifier.NewDispatcher(notifier.DispatcherOpts{
			Pipeline: nchannels.NewPipeline(nchannels.NewInApp(inApp, nil /** wsHub **/, &lo), nchannels.NewEmail(emailQueue), nchannels.NewPush(push)),
			Prefs:    &replyPreferences{channels: []nmodels.NotificationChannel{nmodels.NotificationChannelInApp, nmodels.NotificationChannelEmail, nmodels.NotificationChannelPush}},
		})
		if err := m.NotifyAssignment([]int{userID}, conv); err != nil {
			t.Fatal(err)
		}
		if notifications() != 1 || push.count != 1 {
			t.Fatalf("assignment alerts: in-app=%d push=%d, want 1 each", notifications(), push.count)
		}
		var queued int
		if err := db.Get(&queued, `SELECT COUNT(*) FROM notification_email_queue`); err != nil {
			t.Fatal(err)
		}
		if queued != 0 {
			t.Fatalf("queued broken emails = %d, want 0", queued)
		}
	})

	t.Run("replies arriving together alert individually", func(t *testing.T) {
		m := newManager(nmodels.NotificationChannelInApp)
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() { m.NotifyNewReply(conv, message, false) })
		}
		wg.Wait()

		if notifications() != 8 {
			t.Fatalf("notifications from concurrent replies = %d, want 8", notifications())
		}
	})

	t.Run("push alerts for every reply", func(t *testing.T) {
		m := newManager(nmodels.NotificationChannelPush)
		push := &countingPush{}
		m.dispatcher = notifier.NewDispatcher(notifier.DispatcherOpts{
			Pipeline: nchannels.NewPipeline(nchannels.NewInApp(inApp, nil, &lo), nchannels.NewEmail(emailQueue), nchannels.NewPush(push)),
			Prefs:    &replyPreferences{channels: []nmodels.NotificationChannel{nmodels.NotificationChannelPush}},
		})
		m.NotifyNewReply(conv, message, false)
		m.NotifyNewReply(conv, message, false)
		if push.count != 2 {
			t.Fatalf("push notifications = %d, want 2", push.count)
		}
	})

	t.Run("agent with no channel enabled is not notified", func(t *testing.T) {
		m := newManager()
		m.NotifyNewReply(conv, message, false)
		if notifications() != 0 {
			t.Fatalf("notifications = %d, want 0", notifications())
		}
	})

	t.Run("preference failure sends nothing", func(t *testing.T) {
		m := newManager()
		m.dispatcher = notifier.NewDispatcher(notifier.DispatcherOpts{Prefs: &replyPreferences{err: errors.New("lookup failed")}})
		m.NotifyNewReply(conv, message, false)
		if notifications() != 0 {
			t.Fatalf("notifications = %d, want 0", notifications())
		}
	})

	t.Run("email replies are clubbed in the queue", func(t *testing.T) {
		m := newManager(nmodels.NotificationChannelEmail)
		m.NotifyNewReply(conv, message, false)
		next := message
		next.CreatedAt = message.CreatedAt.Add(time.Minute)
		m.NotifyNewReply(conv, next, false)

		var queued int
		db.Get(&queued, `SELECT count(*) FROM notification_email_queue`)
		if queued != 1 {
			t.Fatalf("queued emails = %d, want 1", queued)
		}
	})
}

func TestMarkAsUnreadKeepsReplyNotificationsRead(t *testing.T) {
	db := testutil.NewDB(t, "reply_mark_unread")
	var userID, inboxID int
	if err := db.Get(&userID, `INSERT INTO users (type, email, first_name, last_name) VALUES ('agent', 'unread@example.com', 'Agent', '') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if err := db.Get(&inboxID, `INSERT INTO inboxes (name, channel) VALUES ('Test', 'email') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	var conv models.Conversation
	if err := db.Get(&conv, `INSERT INTO conversations (contact_id, inbox_id, status_id) VALUES ($1, $2, (SELECT id FROM conversation_statuses LIMIT 1)) RETURNING id, uuid`, userID, inboxID); err != nil {
		t.Fatal(err)
	}
	type message struct {
		ID   int    `db:"id"`
		UUID string `db:"uuid"`
	}
	var messages []message
	for i := range 2 {
		var msg message
		if err := db.Get(&msg, `INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, created_at) VALUES ($1, $2, 'contact', 'incoming', 'received', $3) RETURNING id, uuid`, conv.ID, userID, time.Now().Add(time.Duration(i-2)*time.Minute)); err != nil {
			t.Fatal(err)
		}
		messages = append(messages, msg)
	}
	var q struct {
		UpsertUserLastSeen     *sqlx.Stmt `query:"upsert-user-last-seen"`
		MarkConversationUnread *sqlx.Stmt `query:"mark-conversation-unread"`
	}
	if err := dbutil.ScanSQLFile("queries.sql", &q, db, efs); err != nil {
		t.Fatal(err)
	}
	lo := logf.New(logf.Opts{})
	i18n := testutil.NewI18n(t)
	inApp, err := notifier.NewUserNotificationManager(notifier.UserNotificationOpts{DB: db, Lo: &lo, I18n: i18n})
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{lo: &lo, i18n: i18n}
	m.q.UpsertUserLastSeen = q.UpsertUserLastSeen
	m.q.MarkConversationUnread = q.MarkConversationUnread
	for _, msg := range messages {
		if _, err := inApp.Create(userID, nmodels.NotificationTypeNewReply, "Reply", null.String{}, null.IntFrom(conv.ID), null.IntFrom(msg.ID), null.Int{}, nil); err != nil {
			t.Fatal(err)
		}
	}
	unread := func(want int) {
		t.Helper()
		stats, err := inApp.GetStats(userID)
		if err != nil || stats.UnreadCount != want {
			t.Fatalf("stats=%+v err=%v want unread=%d", stats, err, want)
		}
	}

	unread(2)
	latest, err := m.UpdateUserLastSeen(conv.UUID, userID, messages[1].UUID)
	if err != nil {
		t.Fatal(err)
	}
	unread(0)
	older, err := m.UpdateUserLastSeen(conv.UUID, userID, messages[0].UUID)
	if err != nil || !older.LastSeenAt.Equal(latest.LastSeenAt) || older.ReadVersion <= latest.ReadVersion {
		t.Fatalf("older message moved last seen back: %v err=%v", older, err)
	}
	if _, err := m.UpdateUserLastSeen(conv.UUID, userID, "not-a-uuid"); err == nil {
		t.Fatal("invalid message uuid accepted")
	}
	markedUnread, err := m.MarkAsUnread(conv.UUID, userID)
	if err != nil {
		t.Fatal(err)
	}
	if !markedUnread.LastSeenAt.Before(latest.LastSeenAt) || markedUnread.ReadVersion <= older.ReadVersion {
		t.Fatalf("mark unread did not return a newer state: %+v", markedUnread)
	}
	unread(0)
	if now, err := m.UpdateUserLastSeen(conv.UUID, userID, "" /** messageUUID **/); err != nil || !now.LastSeenAt.After(latest.LastSeenAt) || now.ReadVersion <= markedUnread.ReadVersion {
		t.Fatalf("empty message uuid did not mark read up to now: %v err=%v", now, err)
	}
}

type agentMapStore struct {
	userStore
	agents map[int]umodels.User
}

func (s agentMapStore) GetAgentCachedOrLoad(id int) (umodels.User, error) {
	agent, ok := s.agents[id]
	if !ok {
		return umodels.User{}, errors.New("not found")
	}
	return agent, nil
}

func TestReplyNotificationUnassignedRecipients(t *testing.T) {
	db := testutil.NewDB(t, "reply_unassigned_recipients")
	newUser := func(userType, email string, enabled bool) int {
		t.Helper()
		var id int
		if err := db.Get(&id, `INSERT INTO users (type, email, first_name, last_name, enabled) VALUES ($1, $2, 'User', '', $3) RETURNING id`, userType, email, enabled); err != nil {
			t.Fatal(err)
		}
		return id
	}
	member := newUser("agent", "member@example.com", true)
	other := newUser("agent", "other@example.com", true)
	sender := newUser("agent", "sender@example.com", true)
	participant := newUser("agent", "participant@example.com", true)
	limited := newUser("agent", "limited@example.com", true)
	newUser("agent", "disabled@example.com", false)
	newUser("ai_assistant", "bot@example.com", true)
	var teamID int
	if err := db.Get(&teamID, `INSERT INTO teams (name, conversation_assignment_type, timezone) VALUES ('Support', 'Manual', 'UTC') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	db.MustExec(`INSERT INTO team_members (team_id, user_id) VALUES ($1, $2), ($1, $3)`, teamID, member, limited)

	var q struct {
		Agents *sqlx.Stmt `query:"get-unassigned-notification-agent-ids"`
	}
	if err := dbutil.ScanSQLFile("queries.sql", &q, db, efs); err != nil {
		t.Fatal(err)
	}
	readAll := []string{authzmodels.PermConversationsRead, authzmodels.PermConversationsReadAll}
	agents := map[int]umodels.User{
		member:      {ID: member, Enabled: true, Permissions: readAll, Teams: tmodels.TeamsCompact{{ID: teamID}}},
		other:       {ID: other, Enabled: true, Permissions: readAll},
		sender:      {ID: sender, Enabled: true, Permissions: readAll},
		participant: {ID: participant, Enabled: true, Permissions: readAll},
		limited:     {ID: limited, Enabled: true, Permissions: []string{authzmodels.PermConversationsRead, authzmodels.PermConversationsReadAssigned}, Teams: tmodels.TeamsCompact{{ID: teamID}}},
	}
	lo := logf.New(logf.Opts{})
	m := &Manager{lo: &lo, userStore: agentMapStore{agents: agents}}
	m.q.GetUnassignedNotificationAgentIDs = q.Agents
	ids := func(users []umodels.User) []int {
		out := make([]int, len(users))
		for i, u := range users {
			out[i] = u.ID
		}
		return out
	}
	participants := []umodels.User{{ID: participant}}

	got := ids(m.replyNotificationUnassigned(models.Conversation{}, sender, participants))
	if want := []int{member, other}; !slices.Equal(got, want) {
		t.Fatalf("no team: recipients = %v, want %v", got, want)
	}
	got = ids(m.replyNotificationUnassigned(models.Conversation{AssignedTeamID: null.IntFrom(teamID)}, sender, nil))
	if want := []int{member}; !slices.Equal(got, want) {
		t.Fatalf("team: recipients = %v, want %v", got, want)
	}
	if got := m.replyNotificationUnassigned(models.Conversation{AssignedUserID: null.IntFrom(member)}, sender, nil); len(got) != 0 {
		t.Fatalf("assigned conversation notified %v", ids(got))
	}
}
