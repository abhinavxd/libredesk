package conversation

import (
	"encoding/json"
	"fmt"

	"github.com/abhinavxd/libredesk/internal/conversation/models"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/abhinavxd/libredesk/internal/stringutil"
)

// makeRecipients computes the recipients for a given conversation ID using the last message in the conversation.
func (m *Manager) makeRecipients(conversationID int, contactEmail, inboxEmail, inboxReplyTo string) (to, cc, bcc []string, err error) {
	lastMessage, err := m.getLatestMessage(conversationID, []string{models.MessageIncoming, models.MessageOutgoing}, []string{models.MessageStatusReceived, models.MessageStatusSent}, true)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("fetching message for makeRecipients: %w", err)
	}

	var meta struct {
		From []string `json:"from"`
		To   []string `json:"to"`
		CC   []string `json:"cc"`
		BCC  []string `json:"bcc"`
	}
	if err = json.Unmarshal(lastMessage.Meta, &meta); err != nil {
		return nil, nil, nil, err
	}

	isIncoming := lastMessage.Type == models.MessageIncoming
	to, cc, bcc = stringutil.ComputeRecipients(
		meta.From, meta.To, meta.CC, meta.BCC, contactEmail, inboxEmail, inboxReplyTo, isIncoming,
	)
	return
}

// automatedReplyRecipients computes the recipients for an automated reply such as a CSAT survey
// or an automation rule reply. When the inbox is set to carry CC recipients on automated replies,
// the To and CC of the last message in the conversation are carried forward; otherwise the reply
// goes to the contact only.
func (m *Manager) automatedReplyRecipients(conv models.Conversation, inb imodels.Inbox) (to, cc, bcc []string, err error) {
	if conv.Contact.Email.String != "" {
		to = []string{conv.Contact.Email.String}
	}
	if !inb.CCOnAutomatedReplies {
		return
	}
	return m.makeRecipients(conv.ID, conv.Contact.Email.String, conv.InboxMail, conv.InboxReplyTo)
}
