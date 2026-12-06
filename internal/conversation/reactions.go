package conversation

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/abhinavxd/libredesk/internal/envelope"
)

// maxReactionRunes bounds a reaction to one emoji, which may be several code points (skin tone, ZWJ sequences, flags).
const maxReactionRunes = 10

// ReactionTarget is the message a reaction is put on.
type ReactionTarget struct {
	ID               int    `db:"id"`
	UUID             string `db:"uuid"`
	Type             string `db:"type"`
	Private          bool   `db:"private"`
	SourceID         string `db:"source_id"`
	SenderID         int    `db:"sender_id"`
	ConversationUUID string `db:"conversation_uuid"`
	InboxID          int    `db:"inbox_id"`
	ContactID        int    `db:"contact_id"`
}

// ValidReaction reports whether s is a single emoji, or empty to remove a reaction.
func ValidReaction(s string) bool {
	if s == "" {
		return true
	}
	if !utf8.ValidString(s) || len(s) > 32 || utf8.RuneCountInString(s) > maxReactionRunes {
		return false
	}
	for _, r := range s {
		if r < 0x80 && r != '#' && r != '*' && !unicode.IsDigit(r) {
			return false
		}
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return false
		}
	}
	// Keycap emoji start with a digit, # or *, and need the combining keycap.
	if r, _ := utf8.DecodeRuneInString(s); r < 0x80 && !strings.ContainsRune(s, '⃣') {
		return false
	}
	return true
}

// GetReactionTarget returns a message of a conversation that can carry a reaction.
func (m *Manager) GetReactionTarget(conversationUUID, messageUUID string) (ReactionTarget, error) {
	var t ReactionTarget
	if err := m.q.GetReactionTarget.Get(&t, messageUUID, conversationUUID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return t, envelope.NewError(envelope.NotFoundError, m.i18n.Ts("globals.messages.notFound", "name", m.i18n.T("globals.terms.message")), nil)
		}
		m.lo.Error("error fetching reaction target", "message_uuid", messageUUID, "error", err)
		return t, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return t, nil
}

// ReactionWindowOpen reports whether WhatsApp still accepts a business reaction in the target's chat.
func (m *Manager) ReactionWindowOpen(t ReactionTarget) bool {
	return m.whatsAppWindowOpen(t.ContactID, t.InboxID)
}

// SetAgentReaction stores the business's reaction on a message, replacing any other agent's. An empty emoji removes it.
func (m *Manager) SetAgentReaction(t ReactionTarget, userID int, emoji string) error {
	var err error
	if emoji == "" {
		_, err = m.q.ClearAgentReactions.Exec(t.ID)
	} else {
		_, err = m.q.SetAgentReaction.Exec(t.ID, userID, emoji)
	}
	if err != nil {
		m.lo.Error("error saving agent reaction", "message_uuid", t.UUID, "error", err)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	m.broadcastReactions(t)
	return nil
}

// ApplyWhatsAppReaction records a contact's reaction from WhatsApp on the message of the inbox it points at.
// It reports false when no such message is stored.
func (m *Manager) ApplyWhatsAppReaction(inboxID, contactID int, targetSourceID, emoji string) (bool, error) {
	var t ReactionTarget
	if err := m.q.GetReactionTargetBySourceID.Get(&t, targetSourceID, inboxID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	if t.ContactID != contactID {
		return false, nil
	}
	if !ValidReaction(emoji) {
		emoji = ""
	}
	var err error
	if emoji == "" {
		_, err = m.q.DeleteUserReaction.Exec(t.ID, contactID)
	} else {
		_, err = m.q.SetUserReaction.Exec(t.ID, contactID, emoji)
	}
	if err != nil {
		return false, err
	}
	m.broadcastReactions(t)
	return true, nil
}

func (m *Manager) broadcastReactions(t ReactionTarget) {
	var reactions json.RawMessage
	if err := m.q.GetMessageReactions.Get(&reactions, t.ID); err != nil {
		m.lo.Error("error fetching message reactions", "message_uuid", t.UUID, "error", err)
		return
	}
	m.BroadcastMessageUpdate(t.ConversationUUID, t.UUID, map[string]any{"reactions": reactions})
}

// WhatsAppTypingTarget returns the inbox and the contact's latest message of a WhatsApp conversation
// from the last 24 hours, which Meta attaches the typing indicator to. Empty when there is none.
func (m *Manager) WhatsAppTypingTarget(conversationUUID string) (int, string) {
	var row struct {
		SourceID string `db:"source_id"`
		InboxID  int    `db:"inbox_id"`
	}
	if err := m.q.GetLatestIncomingSourceID.Get(&row, conversationUUID); err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			m.lo.Error("error fetching whatsapp typing target", "conversation_uuid", conversationUUID, "error", err)
		}
		return 0, ""
	}
	return row.InboxID, row.SourceID
}

// SetTypingHook sets a function called when an agent starts typing in a conversation.
func (m *Manager) SetTypingHook(fn func(conversationUUID string)) { m.typingHook = fn }
