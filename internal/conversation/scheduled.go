package conversation

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	mmodels "github.com/abhinavxd/libredesk/internal/media/models"
)

const (
	// MaxScheduleAhead is how far ahead a reply can be scheduled.
	MaxScheduleAhead = 30 * 24 * time.Hour
	// minScheduleAhead keeps a "later" reply from being due before the request returns.
	minScheduleAhead = 30 * time.Second
)

// validateScheduledAt checks that a reply is scheduled in the future and within MaxScheduleAhead.
func (m *Manager) validateScheduledAt(at time.Time) error {
	now := time.Now()
	if at.Before(now.Add(minScheduleAhead)) {
		return envelope.NewError(envelope.InputError, m.i18n.T("conversation.schedule.error.past"), nil)
	}
	if at.After(now.Add(MaxScheduleAhead)) {
		return envelope.NewError(envelope.InputError, m.i18n.T("conversation.schedule.error.tooFar"), nil)
	}
	return nil
}

// updateLastMessageOnScheduledSend makes a scheduled reply the conversation preview once it went out.
func (m *Manager) updateLastMessageOnScheduledSend(message models.Message) {
	preview := strings.TrimSpace(message.TextContent)
	if preview == "" && len(message.Attachments) > 0 {
		preview = m.getMediaPreview(mmodels.Media{ContentType: message.Attachments[0].ContentType})
	}
	now := time.Now()
	if err := m.UpdateConversationLastMessage(message.ConversationID, message.ConversationUUID, preview, message.SenderType, message.Type, message.Private, now, message.SenderID); err != nil {
		return
	}
	m.BroadcastConversationUpdate(message.ConversationUUID, map[string]any{
		"last_message":        preview,
		"last_message_at":     now.Format(time.RFC3339Nano),
		"last_message_sender": message.SenderType,
	})
}

// CancelScheduledMessage deletes a scheduled reply that has not come due. senderID 0 allows any sender's.
func (m *Manager) CancelScheduledMessage(conversationUUID, messageUUID string, senderID int) error {
	var id int
	if err := m.q.CancelScheduledMessage.Get(&id, messageUUID, conversationUUID, senderID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return envelope.NewError(envelope.NotFoundError, m.i18n.T("conversation.schedule.error.notScheduled"), nil)
		}
		m.lo.Error("error cancelling scheduled message", "message_uuid", messageUUID, "error", err)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	m.lo.Info("scheduled message cancelled", "message_uuid", messageUUID, "conversation_uuid", conversationUUID)
	m.BroadcastMessageUpdate(conversationUUID, messageUUID, map[string]any{"removed": true})
	return nil
}

// SendScheduledMessageNow brings a scheduled reply forward so the queue sends it right away.
func (m *Manager) SendScheduledMessageNow(conversationUUID, messageUUID string, senderID int) error {
	var createdAt time.Time
	if err := m.q.SendScheduledMessageNow.Get(&createdAt, messageUUID, conversationUUID, senderID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return envelope.NewError(envelope.NotFoundError, m.i18n.T("conversation.schedule.error.notScheduled"), nil)
		}
		m.lo.Error("error sending scheduled message now", "message_uuid", messageUUID, "error", err)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	at := createdAt.Format(time.RFC3339Nano)
	m.BroadcastMessageUpdate(conversationUUID, messageUUID, map[string]any{"scheduled_at": at, "created_at": at})
	return nil
}
