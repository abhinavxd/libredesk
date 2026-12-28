package conversation

import (
	"encoding/json"
	"slices"
	"time"

	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/inbox"
	"github.com/abhinavxd/libredesk/internal/inbox/channel/livechat"
	"github.com/abhinavxd/libredesk/internal/ws"
	wsmodels "github.com/abhinavxd/libredesk/internal/ws/models"
)

// broadcastConv shadows the per-user fields (another agent's unread state) out of the shared payload.
type broadcastConv struct {
	*cmodels.ConversationListItem
	UnreadMessageCount   *struct{} `json:"unread_message_count,omitempty"`
	MentionedMessageUUID *struct{} `json:"mentioned_message_uuid,omitempty"`
}

func (m *Manager) BroadcastNewConversation(conv *cmodels.ConversationListItem) {
	m.broadcastConvToAuthorized(conv, nil)
}

// BroadcastConvReassignment notifies the union of agents authorized under old and new assignee state, so agents losing access receive the updated payload and their frontend can filter the conv out.
func (m *Manager) BroadcastConvReassignment(oldConv, newConv *cmodels.ConversationListItem) {
	allowed := m.broadcastConvToAuthorized(newConv, oldConv)
	if newConv != nil {
		m.wsHub.RetainSubscribers(newConv.UUID, allowed)
	}
}

func (m *Manager) BroadcastNewMessage(message *cmodels.Message, conv *cmodels.ConversationListItem, preview string) {
	if conv == nil {
		return
	}
	data := map[string]any{
		"conversation_uuid": message.ConversationUUID,
		"uuid":              message.UUID,
		"type":              message.Type,
		"preview":           preview,
		"sender_type":       message.SenderType,
		"sender_id":         message.SenderID,
		"conversation":      convToBroadcast(conv),
	}

	addMessageIdentity(data, message)

	userIDs := m.AuthorizedConnectedAgentIDs(conv.AssignedUserID, conv.AssignedTeamID)
	if len(userIDs) == 0 {
		return
	}
	m.broadcastToUsers(userIDs, wsmodels.Message{
		Type: wsmodels.MessageTypeNewMessage,
		Data: data,
	})
}

// BroadcastMessageUpdate broadcasts a partial message update to list subscribers.
func (m *Manager) BroadcastMessageUpdate(conversationUUID, messageUUID string, data map[string]any) {
	data["conversation_uuid"] = conversationUUID
	data["uuid"] = messageUUID
	m.broadcastToConversationListSubs(conversationUUID, wsmodels.Message{
		Type: wsmodels.MessageTypeMessageUpdate,
		Data: data,
	})
}

// BroadcastConversationUpdate broadcasts a partial conversation update to list subscribers.
func (m *Manager) BroadcastConversationUpdate(conversationUUID string, data map[string]any) {
	data["uuid"] = conversationUUID
	m.broadcastToConversationListSubs(conversationUUID, wsmodels.Message{
		Type: wsmodels.MessageTypeConversationUpdate,
		Data: data,
	})
}

// BroadcastConversationRead sends a user's new read state for a conversation to that user's open tabs.
func (m *Manager) BroadcastConversationRead(userID int, state map[string]any) {
	m.broadcastToUsers([]int{userID}, wsmodels.Message{
		Type: wsmodels.MessageTypeConversationRead,
		Data: state,
	})
}

func (m *Manager) BroadcastContactUpdate(contactID int, data map[string]any) {
	data["contact_id"] = contactID
	var uuids []string
	if err := m.q.GetConversationUUIDsByContact.Select(&uuids, contactID); err != nil {
		m.lo.Error("error fetching contact's conversations for broadcast", "contact_id", contactID, "error", err)
		return
	}
	if len(uuids) == 0 {
		return
	}
	seen := map[*ws.Client]struct{}{}
	for _, uuid := range uuids {
		for _, c := range m.wsHub.ListSubscribers(uuid) {
			seen[c] = struct{}{}
		}
	}
	if len(seen) == 0 {
		return
	}
	clients := make([]*ws.Client, 0, len(seen))
	for c := range seen {
		clients = append(clients, c)
	}
	messageBytes, err := json.Marshal(wsmodels.Message{
		Type: "contact_update",
		Data: data,
	})
	if err != nil {
		m.lo.Error("error marshalling contact_update WS message", "error", err)
		return
	}
	m.wsHub.PushToClients(clients, messageBytes)
}

// BroadcastTypingToConversation broadcasts typing status to all subscribers of a conversation.
// Set broadcastToWidgets to false when the typing event originates from a widget client to avoid echo.
func (m *Manager) BroadcastTypingToConversation(conversationUUID string, isTyping bool, broadcastToWidgets bool) {
	message := wsmodels.Message{
		Type: wsmodels.MessageTypeTyping,
		Data: map[string]any{
			"conversation_uuid": conversationUUID,
			"is_typing":         isTyping,
		},
	}

	messageBytes, err := json.Marshal(message)
	if err != nil {
		m.lo.Error("error marshalling typing WS message", "error", err)
		return
	}

	// Always broadcast to agent clients (main app WebSocket clients)
	m.wsHub.BroadcastTypingToAllConversationClients(conversationUUID, messageBytes)

	// Broadcast to widget clients (customers) only if this typing event comes from agents
	if broadcastToWidgets {
		m.broadcastTypingToWidgetClients(conversationUUID, isTyping)
	}
}

// BroadcastTypingToWidgetClientsOnly broadcasts typing status only to widget clients.
func (m *Manager) BroadcastTypingToWidgetClientsOnly(conversationUUID string, isTyping bool) {
	m.broadcastTypingToWidgetClients(conversationUUID, isTyping)
}

func (m *Manager) broadcastReplyUpdate(message *cmodels.Message, fields map[string]any) {
	addMessageIdentity(fields, message)
	m.BroadcastMessageUpdate(message.ConversationUUID, message.UUID, fields)
}

// broadcastConvToAuthorized returns the connected agents authorized under conv's current assignment. Agents who lost access since oldConv get conv without its tags and attributes.
func (m *Manager) broadcastConvToAuthorized(conv, oldConv *cmodels.ConversationListItem) []int {
	if conv == nil {
		return nil
	}
	authorized := m.AuthorizedConnectedAgentIDs(conv.AssignedUserID, conv.AssignedTeamID)
	m.broadcastConvToUsers(authorized, conv)
	if oldConv == nil {
		return authorized
	}

	lostAccess := slices.DeleteFunc(m.AuthorizedConnectedAgentIDs(oldConv.AssignedUserID, oldConv.AssignedTeamID), func(id int) bool {
		return slices.Contains(authorized, id)
	})
	hidden := *conv
	hidden.HideDetails()
	m.broadcastConvToUsers(lostAccess, &hidden)
	return authorized
}

func (m *Manager) broadcastConvToUsers(userIDs []int, conv *cmodels.ConversationListItem) {
	// broadcastToUsers sends to everyone when the list is empty.
	if len(userIDs) == 0 {
		return
	}
	m.broadcastToUsers(userIDs, wsmodels.Message{
		Type: wsmodels.MessageTypeNewConversation,
		Data: convToBroadcast(conv),
	})
}

// retainAuthorizedSubscribers drops live-update subscriptions of agents who can no longer read the conversation.
func (m *Manager) retainAuthorizedSubscribers(conv *cmodels.ConversationListItem) {
	if conv == nil {
		return
	}
	m.wsHub.RetainSubscribers(conv.UUID, m.AuthorizedConnectedAgentIDs(conv.AssignedUserID, conv.AssignedTeamID))
}

// broadcastToUsers broadcasts a message to a list of users, if the list is empty it broadcasts to all users.
func (m *Manager) broadcastToUsers(userIDs []int, message wsmodels.Message) {
	messageBytes, err := json.Marshal(message)
	if err != nil {
		m.lo.Error("error marshalling WS message", "error", err)
		return
	}
	m.wsHub.BroadcastMessage(wsmodels.BroadcastMessage{
		Data:  messageBytes,
		Users: userIDs,
	})
}

// broadcastToConversationListSubs pushes a message to the conversation's list and open subscribers.
func (m *Manager) broadcastToConversationListSubs(conversationUUID string, message wsmodels.Message) {
	clients := m.wsHub.ListSubscribers(conversationUUID)
	if len(clients) == 0 {
		return
	}
	messageBytes, err := json.Marshal(message)
	if err != nil {
		m.lo.Error("error marshalling WS message", "error", err)
		return
	}
	m.wsHub.PushToClients(clients, messageBytes)
}

// broadcastTypingToWidgetClients broadcasts typing status to widget clients (customers) for a conversation.
func (m *Manager) broadcastTypingToWidgetClients(conversationUUID string, isTyping bool) {
	conversation, err := m.GetConversation(0, conversationUUID, "")
	if err != nil {
		m.lo.Error("error getting conversation for widget typing broadcast", "error", err, "conversation_uuid", conversationUUID)
		return
	}

	inboxInstance, err := m.inboxStore.Get(conversation.InboxID)
	if err != nil {
		m.lo.Error("error getting inbox for widget typing broadcast", "error", err, "inbox_id", conversation.InboxID)
		return
	}

	if liveChatInbox, ok := inboxInstance.(*livechat.LiveChat); ok {
		liveChatInbox.BroadcastTypingToClients(conversationUUID, conversation.ContactID, isTyping)
	}
}

func (m *Manager) BroadcastAgentAvailability(agentID int, status string) {
	m.broadcastToUsers([]int{}, wsmodels.Message{
		Type: wsmodels.MessageTypeAgentAvailability,
		Data: map[string]any{
			"agent_id":            agentID,
			"availability_status": status,
		},
	})

	// Get all recent live chat conversations for this agent and broadcast the availability update to online widgets.
	var conversations []struct {
		UUID      string `db:"uuid"`
		ContactID int    `db:"contact_id"`
		InboxID   int    `db:"inbox_id"`
	}
	if err := m.q.GetActiveLivechatConversationsByAgent.Select(&conversations, agentID); err != nil {
		m.lo.Error("error fetching active livechat conversations for agent", "error", err, "agent_id", agentID)
		return
	}
	for _, conv := range conversations {
		m.BroadcastConversationToWidget(conv.UUID, conv.ContactID, conv.InboxID, map[string]any{
			"assignee": map[string]any{"availability_status": status},
		})
	}
}

// BroadcastConversationToWidget broadcasts a partial conversation update to widget clients.
func (m *Manager) BroadcastConversationToWidget(conversationUUID string, contactID, inboxID int, data map[string]any) {
	inboxInstance, err := m.inboxStore.Get(inboxID)
	if err != nil {
		if err == inbox.ErrInboxNotFound {
			return
		}
		m.lo.Error("error getting inbox for widget conversation broadcast", "error", err, "inbox_id", inboxID)
		return
	}

	if liveChatInbox, ok := inboxInstance.(*livechat.LiveChat); ok {
		data["uuid"] = conversationUUID
		liveChatInbox.BroadcastConversationToClients(conversationUUID, contactID, data)
	}
}

// Either event can arrive first, so both carry the fields that replace a pending reply.
func addMessageIdentity(data map[string]any, message *cmodels.Message) {
	data["id"] = message.ID
	data["created_at"] = message.CreatedAt.Format(time.RFC3339Nano)
	var meta struct {
		EchoID string `json:"echo_id"`
	}
	if json.Unmarshal(message.Meta, &meta) == nil && meta.EchoID != "" {
		data["echo_id"] = meta.EchoID
	}
}

func convToBroadcast(conv *cmodels.ConversationListItem) *broadcastConv {
	if conv == nil {
		return nil
	}
	return &broadcastConv{ConversationListItem: conv}
}
