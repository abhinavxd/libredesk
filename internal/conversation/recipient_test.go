package conversation

import (
	"encoding/json"
	"strconv"
	"testing"

	amodels "github.com/abhinavxd/libredesk/internal/automation/models"
	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/csat"
	"github.com/abhinavxd/libredesk/internal/dbutil"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/abhinavxd/libredesk/internal/template"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
	"github.com/volatiletech/null/v9"
)

func TestAutomatedEmailRecipients(t *testing.T) {
	db := testutil.NewDB(t, "automated_email_cc")
	m := &Manager{}
	require.NoError(t, dbutil.ScanSQLFile("queries.sql", &m.q, db, efs))

	conv := models.Conversation{}
	conv.Contact.Email = null.StringFrom("customer@example.com")
	var inboxID int
	require.NoError(t, db.Get(&inboxID, `INSERT INTO inboxes (name, channel) VALUES ('Support', 'email') RETURNING id`))
	require.NoError(t, db.Get(&conv.ContactID, `INSERT INTO users (type, first_name, last_name)
		VALUES ('contact', 'Customer', '') RETURNING id`))
	require.NoError(t, db.Get(&conv.ID, `INSERT INTO conversations (contact_id, inbox_id, status_id)
		VALUES ($1, $2, (SELECT id FROM conversation_statuses LIMIT 1)) RETURNING id`, conv.ContactID, inboxID))
	inb := imodels.Inbox{
		From:    "Support <support@example.com>",
		Aliases: imodels.EmailAliases{{Email: "help@example.com"}},
		Config:  json.RawMessage(`{"reply_to":"reply@example.com","cc_on_automated_replies":true}`),
	}

	to, cc, err := m.automatedEmailRecipients(conv, inb)
	require.NoError(t, err)
	require.Equal(t, []string{"customer@example.com"}, to)
	require.Empty(t, cc)

	_, err = db.Exec(`INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, private, meta)
		VALUES
		($1, $2, 'contact', 'incoming', 'received', false, '{"cc":["older@example.com"]}'),
		($1, $2, 'agent', 'outgoing', 'sent', false, '{
			"to": ["customer@example.com", "lead@example.com", "support@example.com"],
			"cc": ["LEAD@example.com", "other@example.com", "help+conv-13216cf7-6626-4b0d-a938-46ce65a20701@example.com", "reply@example.com", "invalid", ""],
			"bcc": ["hidden@example.com"]
		}'),
		($1, $2, 'agent', 'outgoing', 'pending', false, '{"cc":["pending@example.com"]}'),
		($1, $2, 'agent', 'outgoing', 'failed', false, '{"cc":["failed@example.com"]}'),
		($1, $2, 'agent', 'outgoing', 'sent', true, '{"cc":["private@example.com"]}')`, conv.ID, conv.ContactID)
	require.NoError(t, err)

	to, cc, err = m.automatedEmailRecipients(conv, inb)
	require.NoError(t, err)
	require.Equal(t, []string{"customer@example.com", "lead@example.com"}, to)
	require.Equal(t, []string{"other@example.com"}, cc)

	_, err = db.Exec(`INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, private, meta)
		VALUES ($1, $2, 'contact', 'incoming', 'received', false, '{
			"from": ["customer@example.com"],
			"to": ["support@example.com", "lead@example.com"],
			"cc": ["other@example.com"]
		}')`, conv.ID, conv.ContactID)
	require.NoError(t, err)
	to, cc, err = m.automatedEmailRecipients(conv, inb)
	require.NoError(t, err)
	require.Equal(t, []string{"customer@example.com"}, to)
	require.Equal(t, []string{"other@example.com", "lead@example.com"}, cc)
	longCC := make([]string, maxAutomatedRecipients)
	for i := range longCC {
		longCC[i] = "cc" + strconv.Itoa(i) + "@example.com"
	}
	meta, err := json.Marshal(map[string]any{"from": []string{"customer@example.com"}, "to": []string{"support@example.com"}, "cc": longCC})
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, private, meta)
		VALUES ($1, $2, 'contact', 'incoming', 'received', false, $3)`, conv.ID, conv.ContactID, string(meta))
	require.NoError(t, err)
	to, cc, err = m.automatedEmailRecipients(conv, inb)
	require.NoError(t, err)
	require.Equal(t, []string{"customer@example.com"}, to)
	require.Empty(t, cc)

	for _, config := range []string{`{}`, `{"cc_on_automated_replies":false}`} {
		inb.Config = json.RawMessage(config)
		to, cc, err = m.automatedEmailRecipients(conv, inb)
		require.NoError(t, err)
		require.Equal(t, []string{"customer@example.com"}, to)
		require.Empty(t, cc)
	}
}

func TestAutomatedEmailDeliveryRecipients(t *testing.T) {
	for _, enabled := range []bool{false, true} {
		t.Run("cc="+strconv.FormatBool(enabled), func(t *testing.T) {
			m, conv, actor := automationActionFixture(t, "automated_email_delivery")
			m.settingsStore = stubSettingsStore{}
			var err error
			m.csatStore, err = csat.New(csat.Opts{DB: m.db, Lo: m.lo, I18n: m.i18n})
			require.NoError(t, err)
			m.template, err = template.New(m.lo, m.db, nil /** webTpls **/, nil /** tpls **/, nil /** funcMap **/, m.i18n, "UTC")
			require.NoError(t, err)
			m.db.MustExec(`UPDATE inboxes SET channel = 'email', enabled = true, "from" = 'support@example.com',
				config = jsonb_build_object('cc_on_automated_replies', $1::boolean) WHERE id = $2`, enabled, conv.InboxID)
			m.db.MustExec(`UPDATE users SET email = 'customer@example.com' WHERE id = $1`, conv.ContactID)
			conv, err = m.GetConversation(conv.ID, "" /** uuid **/, "" /** refNum **/)
			require.NoError(t, err)
			m.db.MustExec(`INSERT INTO conversation_messages (conversation_id, sender_id, sender_type, type, status, meta)
				VALUES ($1, $2, 'contact', 'incoming', 'received', '{
					"from":["forwarder@example.com"], "contact_address":"customer@example.com",
					"to":["support@example.com","lead@example.com"],
					"cc":["team@example.com"], "bcc":["hidden@example.com"]
				}')`, conv.ID, conv.ContactID)

			for _, action := range []amodels.RuleAction{
				{Type: amodels.ActionReply, Value: []string{"Thanks for your message"}},
				{Type: amodels.ActionSendCSAT},
			} {
				require.NoError(t, m.ApplyAction(action, conv, actor))
				var msg models.Message
				require.NoError(t, m.q.GetOutgoingPendingMessages.Get(&msg, pq.Array([]int{}) /** processingConversationIDs **/))
				require.True(t, msg.IsAutomated())
				require.Equal(t, action.Type == amodels.ActionSendCSAT, msg.HasCSAT())
				require.Equal(t, pq.StringArray{"customer@example.com"}, msg.To)
				require.Empty(t, msg.BCC)
				if enabled {
					require.ElementsMatch(t, []string{"lead@example.com", "team@example.com"}, msg.CC)
				} else {
					require.Empty(t, msg.CC)
				}
				m.db.MustExec(`UPDATE conversation_messages SET status = 'sent' WHERE id = $1`, msg.ID)
			}
		})
	}
}
