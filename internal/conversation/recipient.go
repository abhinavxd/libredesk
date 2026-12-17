package conversation

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/abhinavxd/libredesk/internal/conversation/models"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/abhinavxd/libredesk/internal/stringutil"
)

// makeRecipients computes the recipients for a given conversation ID using the last message in the
// conversation. inboxAddresses holds the inbox's own addresses (primary, Reply-To, and any aliases)
// which are excluded from the carried recipients. A conversation with no outgoing or incoming
// message yet yields contact-only recipients.
func (m *Manager) makeRecipients(conversationID int, contactEmail string, inboxAddresses ...string) (to, cc, bcc []string, err error) {
	lastMessage, err := m.getLatestMessage(conversationID, []string{models.MessageIncoming, models.MessageOutgoing}, []string{models.MessageStatusReceived, models.MessageStatusSent}, true)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, nil, nil
		}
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
		meta.From, meta.To, meta.CC, meta.BCC, contactEmail, inboxAddresses[0], inboxAddresses[1], isIncoming,
	)
	if len(inboxAddresses) > 2 {
		// Inbox aliases must not receive copies of the inbox's automated replies either.
		to = stringutil.DedupAndExcludePlusVariants(to, inboxAddresses[2:]...)
		cc = stringutil.DedupAndExcludePlusVariants(cc, inboxAddresses[2:]...)
	}
	if len(to) == 0 && contactEmail != "" {
		// The alias exclusions can leave the reply without a usable To while the
		// contact still sits in CC; move the contact back to To so the automated
		// reply or CSAT survey has a primary recipient.
		if entry, rest, ok := stringutil.ExtractAddress(cc, contactEmail); ok {
			to, cc = []string{entry}, rest
		}
	}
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
	inboxAddresses := []string{conv.InboxMail, conv.InboxReplyTo}
	for _, alias := range inb.Aliases {
		if alias.Email != "" {
			inboxAddresses = append(inboxAddresses, alias.Email)
		}
	}
	return m.makeRecipients(conv.ID, conv.Contact.Email.String, inboxAddresses...)
}
