// Package ws handles WebSocket connections and broadcasting messages to clients.
package ws

import (
	"encoding/json"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/abhinavxd/libredesk/internal/ws/models"
	"github.com/fasthttp/websocket"
	"github.com/zerodha/logf"
)

// agentOfflineGrace is how long an agent can have no open socket before being marked offline, so page reloads don't flip their status.
const agentOfflineGrace = 30 * time.Second

// Hub maintains the set of registered websockets clients.
type Hub struct {
	lo *logf.Logger

	clients      map[int][]*Client
	clientsMutex sync.RWMutex

	offlineGrace time.Duration
	closing      atomic.Bool

	convSubsList   map[string]map[*Client]struct{}
	convSubsOpen   map[string]map[*Client]struct{}
	clientListSubs map[*Client]map[string]struct{}
	clientOpenSub  map[*Client]string
	subsMu         sync.RWMutex

	userStore         userStore
	conversationStore conversationStore
}

type userStore interface {
	UpdateLastActive(userID int) (bool, error)
	MarkAgentOffline(userID int) bool
}

type conversationStore interface {
	BroadcastTypingToWidgetClientsOnly(conversationUUID string, isTyping bool)
	FilterAuthorizedListUUIDs(agentID int, uuids []string) ([]string, error)
	BroadcastAgentAvailability(agentID int, status string)
}

// NewHub creates a new websocket hub.
func NewHub(lo *logf.Logger, userStore userStore) *Hub {
	return &Hub{
		lo:                lo,
		clients:           make(map[int][]*Client, 64),
		clientsMutex:      sync.RWMutex{},
		offlineGrace:      agentOfflineGrace,
		convSubsList:      make(map[string]map[*Client]struct{}, 1024),
		convSubsOpen:      make(map[string]map[*Client]struct{}, 64),
		clientListSubs:    make(map[*Client]map[string]struct{}, 64),
		clientOpenSub:     make(map[*Client]string, 64),
		userStore:         userStore,
		conversationStore: nil,
	}
}

func (h *Hub) KickUser(userID int) {
	h.clientsMutex.RLock()
	clients := append([]*Client(nil), h.clients[userID]...)
	h.clientsMutex.RUnlock()
	if len(clients) == 0 {
		return
	}
	h.lo.Debug("kicking user ws connections", "user_id", userID, "connections", len(clients))
	closeClients(clients, websocket.CloseNormalClosure, "kicked")
}

// CloseAll sends a close frame to every connected client and returns the number closed.
func (h *Hub) CloseAll() int {
	h.closing.Store(true)
	h.clientsMutex.RLock()
	clients := make([]*Client, 0, len(h.clients))
	for _, userClients := range h.clients {
		clients = append(clients, userClients...)
	}
	h.clientsMutex.RUnlock()
	closeClients(clients, websocket.CloseGoingAway, "server shutting down")
	return len(clients)
}

// SubscribeListReplace replaces list-source subs; open-source subs are untouched so deep links survive list refreshes.
func (h *Hub) SubscribeListReplace(client *Client, uuids []string) {
	h.subsMu.Lock()
	defer h.subsMu.Unlock()
	for uuid := range h.clientListSubs[client] {
		delete(h.convSubsList[uuid], client)
		if len(h.convSubsList[uuid]) == 0 {
			delete(h.convSubsList, uuid)
		}
	}
	h.clientListSubs[client] = make(map[string]struct{}, len(uuids))
	for _, uuid := range uuids {
		h.clientListSubs[client][uuid] = struct{}{}
		if h.convSubsList[uuid] == nil {
			h.convSubsList[uuid] = make(map[*Client]struct{})
		}
		h.convSubsList[uuid][client] = struct{}{}
	}
}

// SubscribeOpenConv sets the client's single open-conversation sub, replacing any previous one.
func (h *Hub) SubscribeOpenConv(client *Client, uuid string) {
	h.subsMu.Lock()
	defer h.subsMu.Unlock()
	if prev, ok := h.clientOpenSub[client]; ok && prev != uuid {
		delete(h.convSubsOpen[prev], client)
		if len(h.convSubsOpen[prev]) == 0 {
			delete(h.convSubsOpen, prev)
		}
		h.sendViewers(prev)
	}
	h.clientOpenSub[client] = uuid
	if h.convSubsOpen[uuid] == nil {
		h.convSubsOpen[uuid] = make(map[*Client]struct{})
	}
	h.convSubsOpen[uuid][client] = struct{}{}
	client.viewing = true
	h.sendViewers(uuid)
}

// LeaveConversation drops the client from the conversation's viewers without ending its open-conversation sub.
func (h *Hub) LeaveConversation(client *Client, uuid string) {
	h.subsMu.Lock()
	defer h.subsMu.Unlock()
	if !client.viewing || h.clientOpenSub[client] != uuid {
		return
	}
	client.viewing = false
	h.sendViewers(uuid)
}

// ListSubscribers returns the union of list-source and open-source subscribers for a conversation.
func (h *Hub) ListSubscribers(uuid string) []*Client {
	h.subsMu.RLock()
	defer h.subsMu.RUnlock()
	listSet := h.convSubsList[uuid]
	openSet := h.convSubsOpen[uuid]
	if len(listSet) == 0 && len(openSet) == 0 {
		return nil
	}
	union := make(map[*Client]struct{}, len(listSet)+len(openSet))
	for c := range listSet {
		union[c] = struct{}{}
	}
	for c := range openSet {
		union[c] = struct{}{}
	}
	out := make([]*Client, 0, len(union))
	for c := range union {
		out = append(out, c)
	}
	return out
}

// RetainSubscribers drops the conversation's subscribers whose agent is not in allowedAgentIDs.
func (h *Hub) RetainSubscribers(uuid string, allowedAgentIDs []int) {
	for _, c := range h.ListSubscribers(uuid) {
		if !slices.Contains(allowedAgentIDs, c.ID) {
			h.removeConversationSub(c, uuid)
		}
	}
}

// ClearClientSubs drops all of a client's list and open subscriptions.
func (h *Hub) ClearClientSubs(client *Client) {
	h.subsMu.Lock()
	defer h.subsMu.Unlock()
	for uuid := range h.clientListSubs[client] {
		delete(h.convSubsList[uuid], client)
		if len(h.convSubsList[uuid]) == 0 {
			delete(h.convSubsList, uuid)
		}
	}
	delete(h.clientListSubs, client)
	if prev, ok := h.clientOpenSub[client]; ok {
		delete(h.convSubsOpen[prev], client)
		if len(h.convSubsOpen[prev]) == 0 {
			delete(h.convSubsOpen, prev)
		}
		delete(h.clientOpenSub, client)
		client.viewing = false
		h.sendViewers(prev)
	}
}

// SetConversationStore sets the conversation store for cross-broadcasting.
func (h *Hub) SetConversationStore(manager conversationStore) {
	h.conversationStore = manager
}

// AddClient adds a new client to the hub.
func (h *Hub) AddClient(client *Client) {
	h.clientsMutex.Lock()
	defer h.clientsMutex.Unlock()
	h.clients[client.ID] = append(h.clients[client.ID], client)
}

// RemoveClient removes a client from the hub.
func (h *Hub) RemoveClient(client *Client) {
	h.clientsMutex.Lock()
	defer h.clientsMutex.Unlock()

	if clients, ok := h.clients[client.ID]; ok {
		if i := slices.Index(clients, client); i >= 0 {
			clients = slices.Delete(clients, i, i+1)
		}
		if len(clients) == 0 {
			delete(h.clients, client.ID)
			if h.userStore != nil && !h.closing.Load() {
				time.AfterFunc(h.offlineGrace, func() { h.markOfflineIfDisconnected(client.ID) })
			}
		} else {
			h.clients[client.ID] = clients
		}
	}
	h.ClearClientSubs(client)
}

func (h *Hub) ConnectedUserIDs() []int {
	h.clientsMutex.RLock()
	defer h.clientsMutex.RUnlock()
	out := make([]int, 0, len(h.clients))
	for id, clients := range h.clients {
		if len(clients) > 0 {
			out = append(out, id)
		}
	}
	return out
}

// PushToClients sends a raw payload directly to the given client connections.
func (h *Hub) PushToClients(clients []*Client, data []byte) {
	for _, c := range clients {
		c.SendMessage(data, websocket.TextMessage)
	}
}

// BroadcastMessage broadcasts a message to the specified users.
// If no users are specified, the message is broadcast to all users.
func (h *Hub) BroadcastMessage(msg models.BroadcastMessage) {
	h.clientsMutex.RLock()
	defer h.clientsMutex.RUnlock()

	// Broadcast to all users if no users are specified.
	if len(msg.Users) == 0 {
		for _, clients := range h.clients {
			for _, client := range clients {
				client.SendMessage(msg.Data, websocket.TextMessage)
			}
		}
		return
	}

	// Broadcast to specified users.
	for _, userID := range msg.Users {
		for _, client := range h.clients[userID] {
			client.SendMessage(msg.Data, websocket.TextMessage)
		}
	}
}

func (h *Hub) BroadcastTypingToConversation(conversationUUID string, typingMsg models.TypingMessage) {
	if h.conversationStore != nil && !typingMsg.IsPrivateMessage {
		h.conversationStore.BroadcastTypingToWidgetClientsOnly(conversationUUID, typingMsg.IsTyping)
	}
}

// BroadcastAgentTyping tells the other agents viewing the conversation that this client's agent is writing a reply.
func (h *Hub) BroadcastAgentTyping(client *Client, uuid string) {
	h.subsMu.RLock()
	defer h.subsMu.RUnlock()
	if !client.viewing || h.clientOpenSub[client] != uuid {
		return
	}
	others := slices.DeleteFunc(h.viewingClients(uuid), func(c *Client) bool { return c.ID == client.ID })
	h.sendToClients(others, models.Message{
		Type: models.MessageTypeAgentTyping,
		Data: models.AgentTyping{ConversationUUID: uuid, AgentID: client.ID},
	})
}

func (h *Hub) BroadcastTypingToAllConversationClients(conversationUUID string, data []byte) {
	for _, c := range h.ListSubscribers(conversationUUID) {
		c.SendMessage(data, websocket.TextMessage)
	}
}

func (h *Hub) removeConversationSub(client *Client, uuid string) {
	h.subsMu.Lock()
	defer h.subsMu.Unlock()
	delete(h.convSubsList[uuid], client)
	if len(h.convSubsList[uuid]) == 0 {
		delete(h.convSubsList, uuid)
	}
	delete(h.clientListSubs[client], uuid)
	delete(h.convSubsOpen[uuid], client)
	if len(h.convSubsOpen[uuid]) == 0 {
		delete(h.convSubsOpen, uuid)
	}
	if h.clientOpenSub[client] == uuid {
		delete(h.clientOpenSub, client)
		client.viewing = false
		h.sendViewers(uuid)
	}
}

// viewingClients returns the clients with the conversation on screen. Callers must hold subsMu.
func (h *Hub) viewingClients(uuid string) []*Client {
	var out []*Client
	for c := range h.convSubsOpen[uuid] {
		if c.viewing {
			out = append(out, c)
		}
	}
	return out
}

// sendViewers sends everyone viewing the conversation its viewer list. Callers must hold subsMu so an older list never arrives last.
func (h *Hub) sendViewers(uuid string) {
	clients := h.viewingClients(uuid)
	agentIDs := make([]int, 0, len(clients))
	for _, c := range clients {
		agentIDs = append(agentIDs, c.ID)
	}
	// An agent with two tabs open is one viewer.
	slices.Sort(agentIDs)
	h.sendToClients(clients, models.Message{
		Type: models.MessageTypeConversationViewers,
		Data: models.ConversationViewers{ConversationUUID: uuid, AgentIDs: slices.Compact(agentIDs)},
	})
}

func (h *Hub) sendToClients(clients []*Client, msg models.Message) {
	if len(clients) == 0 {
		return
	}
	data, err := json.Marshal(msg)
	if err != nil {
		h.lo.Error("error marshalling WS message", "type", msg.Type, "error", err)
		return
	}
	h.PushToClients(clients, data)
}

// markOfflineIfDisconnected marks the agent offline unless they reconnected during the grace period or the server is shutting down.
func (h *Hub) markOfflineIfDisconnected(userID int) {
	h.clientsMutex.RLock()
	connected := len(h.clients[userID]) > 0
	h.clientsMutex.RUnlock()
	if connected || h.closing.Load() {
		return
	}
	if h.userStore.MarkAgentOffline(userID) {
		h.broadcastAgentAvailability(userID, umodels.Offline)
	}
}

func (h *Hub) broadcastAgentAvailability(userID int, status string) {
	if h.conversationStore != nil {
		h.conversationStore.BroadcastAgentAvailability(userID, status)
	}
}

func closeClients(clients []*Client, closeCode int, reason string) {
	closeMsg := websocket.FormatCloseMessage(closeCode, reason)
	deadline := time.Now().Add(closeFrameWait)
	for _, c := range clients {
		_ = c.Conn.WriteControl(websocket.CloseMessage, closeMsg, deadline)
		_ = c.Conn.SetReadDeadline(time.Now())
		_ = c.Conn.Close()
		c.Hub.RemoveClient(c)
		c.close()
	}
}
