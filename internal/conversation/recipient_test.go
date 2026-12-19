package conversation

import (
	"encoding/json"
	"testing"

	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/dbutil"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/abhinavxd/libredesk/internal/testutil"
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
	for _, config := range []string{`{}`, `{"cc_on_automated_replies":false}`} {
		inb.Config = json.RawMessage(config)
		to, cc, err = m.automatedEmailRecipients(conv, inb)
		require.NoError(t, err)
		require.Equal(t, []string{"customer@example.com"}, to)
		require.Empty(t, cc)
	}
}
