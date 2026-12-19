package conversation

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/inbox"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/abhinavxd/libredesk/internal/stringutil"
)

// automatedEmailCC carries the latest public email's recipients when the inbox has opted in.
func (m *Manager) automatedEmailCC(conv models.Conversation, inb imodels.Inbox) ([]string, error) {
	var cfg imodels.Config
	if err := json.Unmarshal(inb.Config, &cfg); err != nil {
		return nil, fmt.Errorf("decoding email inbox config: %w", err)
	}
	if cfg.CCOnAutomatedReplies == nil || !*cfg.CCOnAutomatedReplies {
		return nil, nil
	}

	var meta json.RawMessage
	if err := m.q.GetAutomatedReplyRecipientMeta.Get(&meta, conv.ID); errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	} else if err != nil {
		return nil, fmt.Errorf("fetching latest email recipients: %w", err)
	}

	exclude := []string{conv.Contact.Email.String, inb.From, cfg.ReplyTo}
	for _, alias := range inb.Aliases {
		exclude = append(exclude, alias.Email)
	}
	return carryEmailCC(meta, exclude)
}

// carryEmailCC collects To and CC addresses in order, excluding the contact, inbox addresses, and duplicates.
func carryEmailCC(meta json.RawMessage, exclude []string) ([]string, error) {
	var recipients struct {
		To []string `json:"to"`
		CC []string `json:"cc"`
	}
	if err := json.Unmarshal(meta, &recipients); err != nil {
		return nil, fmt.Errorf("decoding latest email recipients: %w", err)
	}

	seen := make(map[string]struct{}, len(exclude))
	for _, address := range exclude {
		if normalized, err := inbox.NormalizeEmailAddress(address); err == nil {
			seen[stringutil.RemoveConvPlusAddress(normalized)] = struct{}{}
		}
	}

	var cc []string
	for _, addresses := range [][]string{recipients.To, recipients.CC} {
		for _, address := range addresses {
			normalized, err := inbox.NormalizeEmailAddress(address)
			if err != nil {
				continue
			}
			key := stringutil.RemoveConvPlusAddress(normalized)
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			cc = append(cc, normalized)
		}
	}
	return cc, nil
}
