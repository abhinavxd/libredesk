package conversation

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/inbox"
	"github.com/abhinavxd/libredesk/internal/inbox/channel/livechat"
	mmodels "github.com/abhinavxd/libredesk/internal/media/models"
	"github.com/abhinavxd/libredesk/internal/testutil"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/abhinavxd/libredesk/internal/ws"
	"github.com/stretchr/testify/require"
	"github.com/zerodha/logf"
)

type unreadInboxStore struct {
	inboxStore
	inbox inbox.Inbox
}

func (s unreadInboxStore) Get(int) (inbox.Inbox, error) { return s.inbox, nil }

type unreadUserStore struct {
	userStore
	inbox.UserStore
	agentID int
}

func (s unreadUserStore) GetSystemUser() (umodels.User, error) {
	return umodels.User{ID: s.agentID}, nil
}

func (s unreadUserStore) GetAgent(int, string) (umodels.User, error) {
	return umodels.User{ID: s.agentID}, nil
}

type unreadMediaStore struct {
	mediaStore
	media []mmodels.Media
}

func (s unreadMediaStore) GetByModel(int, string) ([]mmodels.Media, error) { return s.media, nil }
func (unreadMediaStore) GetBlob(string) ([]byte, error)                    { return []byte("x"), nil }
func (unreadMediaStore) GetURL(string, string, string) string              { return "" }
func (unreadMediaStore) GetThumbnailURL(string) string                     { return "" }

func TestContactMessageUnreadWebhook(t *testing.T) {
	db := testutil.NewDB(t, "contact_message_unread")
	lo := logf.New(logf.Opts{})

	var contactID, agentID, inboxID int
	require.NoError(t, db.Get(&contactID, `INSERT INTO users (type, first_name, last_name, external_user_id) VALUES ('contact', 'Customer', '', 'user-42') RETURNING id`))
	require.NoError(t, db.Get(&agentID, `INSERT INTO users (type, first_name, last_name) VALUES ('agent', 'Agent', '') RETURNING id`))
	require.NoError(t, db.Get(&inboxID, `INSERT INTO inboxes (name, channel) VALUES ('Chat', 'livechat') RETURNING id`))

	for _, tc := range []struct {
		name      string
		connected bool
		content   string
		meta      string
		media     []mmodels.Media
		wantText  string
	}{
		{name: "offline customer", content: "Your order has shipped", meta: `{}`, wantText: "Your order has shipped"},
		{name: "connected customer", connected: true, content: "Hello", meta: `{}`},
		{name: "survey link stays out of the text", content: "https://example.com/csat/secret", meta: `{"is_csat": true}`, wantText: "Please rate your experience with us"},
		{name: "image without text", meta: `{}`, media: []mmodels.Media{{ContentType: "image/png"}}, wantText: "Image"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			users := unreadUserStore{agentID: agentID}
			chat, err := livechat.New(nil /** store **/, users, livechat.Opts{ID: inboxID, Lo: &lo})
			require.NoError(t, err)
			if tc.connected {
				_, err := chat.AddClient(strconv.Itoa(contactID), func() {})
				require.NoError(t, err)
			}
			webhooks := &webhookRecorder{}
			m := &Manager{
				lo: &lo, i18n: testutil.NewI18n(t), db: db, webhookStore: webhooks, userStore: users,
				inboxStore: unreadInboxStore{inbox: chat}, mediaStore: unreadMediaStore{media: tc.media},
				wsHub: ws.NewHub(&lo, nil /** userStore **/),
			}
			require.NoError(t, dbutil.ScanSQLFile("queries.sql", &m.q, db, efs))

			var conv models.Conversation
			require.NoError(t, db.Get(&conv, `INSERT INTO conversations (contact_id, inbox_id, status_id, subject, last_interaction_at, contact_last_seen_at)
				VALUES ($1, $2, (SELECT id FROM conversation_statuses LIMIT 1), 'Chat', NOW(), NOW() - INTERVAL '1 hour') RETURNING id, uuid`, contactID, inboxID))
			// An earlier unread reply, and a private note that must not be counted.
			db.MustExec(`INSERT INTO conversation_messages (conversation_id, type, status, sender_id, sender_type, content, text_content, private)
				VALUES ($1, 'outgoing', 'sent', $2, 'agent', 'Hi', 'Hi', false), ($1, 'outgoing', 'sent', $2, 'agent', 'Note', 'Note', true)`, conv.ID, agentID)
			db.MustExec(`INSERT INTO conversation_messages (conversation_id, type, status, sender_id, sender_type, content_type, content, text_content, meta)
				VALUES ($1, 'outgoing', 'pending', $2, 'agent', 'text', $3, $3, $4)`, conv.ID, agentID, tc.content, tc.meta)
			var pending []models.Message
			require.NoError(t, m.q.GetOutgoingPendingMessages.Select(&pending, "{}"))
			require.Len(t, pending, 1)

			m.sendOutgoingMessage(pending[0])

			var got []sentWebhook
			for _, s := range webhooks.take() {
				if s.event == "contact.message_unread" {
					got = append(got, s)
				}
			}
			if tc.connected {
				require.Empty(t, got)
				return
			}
			require.Len(t, got, 1)
			body, err := json.Marshal(got[0].data)
			require.NoError(t, err)
			want, err := json.Marshal(map[string]any{
				"contact_id":        contactID,
				"external_user_id":  "user-42",
				"conversation_uuid": conv.UUID,
				"message_uuid":      pending[0].UUID,
				"text":              tc.wantText,
				"unread_count":      2,
				"push_data": map[string]string{
					"libredesk_event":        "contact.message_unread",
					"libredesk_conversation": conv.UUID,
					"libredesk_message":      pending[0].UUID,
				},
			})
			require.NoError(t, err)
			require.JSONEq(t, string(want), string(body))
		})
	}
}
