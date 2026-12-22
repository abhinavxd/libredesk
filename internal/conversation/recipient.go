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

// A sender controls the To and Cc of their own email, so automated replies carry at most this many addresses.
const maxAutomatedRecipients = 10

// automatedEmailRecipients restores the latest public email's reply recipients when the inbox opts in.
func (m *Manager) automatedEmailRecipients(conv models.Conversation, inb imodels.Inbox) (to, cc []string, err error) {
	contact := conv.Contact.Email.String
	if contact != "" {
		to = []string{contact}
	}
	var cfg imodels.Config
	if err := json.Unmarshal(inb.Config, &cfg); err != nil {
		return nil, nil, fmt.Errorf("decoding email inbox config: %w", err)
	}
	if !cfg.CCOnAutomatedReplies {
		return to, nil, nil
	}

	var message models.Message
	if err := m.q.GetAutomatedReplyMessage.Get(&message, conv.ID); errors.Is(err, sql.ErrNoRows) {
		return to, nil, nil
	} else if err != nil {
		return nil, nil, fmt.Errorf("fetching latest email recipients: %w", err)
	}

	var meta struct {
		ContactAddress string   `json:"contact_address"`
		From           []string `json:"from"`
		To             []string `json:"to"`
		CC             []string `json:"cc"`
	}
	if err := json.Unmarshal(message.Meta, &meta); err != nil {
		return nil, nil, fmt.Errorf("decoding latest email recipients: %w", err)
	}

	inboxAddresses := []string{inb.From, cfg.ReplyTo}
	for _, alias := range inb.Aliases {
		inboxAddresses = append(inboxAddresses, alias.Email)
	}
	incoming := message.Type == models.MessageIncoming
	if incoming && meta.ContactAddress != "" {
		meta.From = []string{meta.ContactAddress}
	}
	allTo, allCC := stringutil.ComputeRecipients(meta.From, meta.To, meta.CC, contact, incoming, inboxAddresses...)
	// A longer list falls back to the contact alone.
	if len(allTo)+len(allCC) > maxAutomatedRecipients {
		return to, nil, nil
	}
	return allTo, allCC, nil
}
