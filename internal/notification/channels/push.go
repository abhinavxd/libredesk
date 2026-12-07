package channels

import (
	"fmt"

	"github.com/abhinavxd/libredesk/internal/notification/models"
)

type PushSender interface {
	Send(userID int, payload models.PushPayload, reference models.NotificationReference) bool
}

type push struct {
	sender PushSender
}

func NewPush(sender PushSender) Provider {
	return &push{sender: sender}
}

func (p *push) Channel() models.NotificationChannel {
	return models.NotificationChannelPush
}

func (p *push) Send(delivery Delivery) Result {
	n := delivery.Notification
	sent := p.sender.Send(delivery.Recipient.UserID, models.PushPayload{
		Title: n.Title,
		Body:  n.Body.String,
		Tag:   fmt.Sprintf("%s_%s", n.Type, n.ConversationUUID),
		URL:   pushRoute(n.Type, n.ConversationUUID, n.MessageUUID),
	}, models.NotificationReference{Type: n.Type, ConversationID: n.ConversationID, MessageID: n.MessageID, NotificationID: delivery.NotificationID})
	return Result{Sent: sent}
}

func pushRoute(notificationType models.NotificationType, conversationUUID, messageUUID string) string {
	list := "assigned"
	switch notificationType {
	case models.NotificationTypeMention:
		list = "mentioned"
	case models.NotificationTypeUnassignedMessage:
		list = "unassigned"
	}
	route := fmt.Sprintf("/inboxes/%s/conversation/%s", list, conversationUUID)
	if messageUUID != "" {
		route += "?scrollTo=" + messageUUID
	}
	return route
}
