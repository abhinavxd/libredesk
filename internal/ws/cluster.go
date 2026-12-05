package ws

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/abhinavxd/libredesk/internal/cluster"
	"github.com/abhinavxd/libredesk/internal/ws/models"
	"github.com/fasthttp/websocket"
	"github.com/volatiletech/null/v9"
)

// Cluster event topics handled by every instance's hub.
const (
	topicUsers      = "ws.users"
	topicAuthorized = "ws.authorized"
	topicSubs       = "ws.subscribers"
	topicRetain     = "ws.retain"
	topicKick       = "ws.kick"
)

// Assignment is a conversation's assignee and team, from which each instance works out which
// of its connected agents may read the conversation.
type Assignment struct {
	UserID null.Int `json:"user_id"`
	TeamID null.Int `json:"team_id"`
}

// AuthorizedResolver returns the agents connected to this instance who may read a conversation
// with the given assignment.
type AuthorizedResolver func(assignedUserID, assignedTeamID null.Int) []int

type usersEvent struct {
	Users []int           `json:"users"`
	Data  json.RawMessage `json:"data"`
}

type authorizedEvent struct {
	Assignments []Assignment    `json:"assignments"`
	Data        json.RawMessage `json:"data"`
	// RetainUUID, when set, drops subscriptions to that conversation of agents not authorized
	// under the first assignment.
	RetainUUID string `json:"retain_uuid,omitempty"`
}

type subsEvent struct {
	UUIDs []string        `json:"uuids"`
	Data  json.RawMessage `json:"data"`
}

type retainEvent struct {
	UUID       string     `json:"uuid"`
	Assignment Assignment `json:"assignment"`
}

type kickEvent struct {
	UserID int `json:"user_id"`
}

// SetAuthorizedResolver sets how the hub finds the local agents allowed to read a conversation.
func (h *Hub) SetAuthorizedResolver(r AuthorizedResolver) {
	h.resolver = r
}

// SetCluster shares broadcasts with the other instances through bus, and agent presence
// through presence. Without it, the hub only reaches clients connected to this instance.
func (h *Hub) SetCluster(bus *cluster.Bus, presence *cluster.Presence) {
	h.bus = bus
	h.presence = presence
	bus.Handle(topicUsers, func(p json.RawMessage) {
		var e usersEvent
		if json.Unmarshal(p, &e) == nil {
			h.pushToUsers(e.Users, e.Data)
		}
	})
	bus.Handle(topicAuthorized, func(p json.RawMessage) {
		var e authorizedEvent
		if json.Unmarshal(p, &e) == nil {
			h.pushToAuthorized(e)
		}
	})
	bus.Handle(topicSubs, func(p json.RawMessage) {
		var e subsEvent
		if json.Unmarshal(p, &e) == nil {
			h.pushToSubscribers(e.UUIDs, e.Data)
		}
	})
	bus.Handle(topicRetain, func(p json.RawMessage) {
		var e retainEvent
		if json.Unmarshal(p, &e) == nil {
			h.retainAuthorized(e.UUID, e.Assignment)
		}
	})
	bus.Handle(topicKick, func(p json.RawMessage) {
		var e kickEvent
		if json.Unmarshal(p, &e) == nil {
			h.kickLocal(e.UserID)
		}
	})
}

// publish sends an event to every instance, or reports false when there is no cluster.
func (h *Hub) publish(topic string, payload any) bool {
	if h.bus == nil {
		return false
	}
	if err := h.bus.Publish(topic, payload); err != nil {
		h.lo.Error("error publishing websocket event", "topic", topic, "error", err)
	}
	return true
}

// BroadcastToAuthorized sends data to every agent, on any instance, who may read a conversation
// under any of the given assignments. With retainUUID set, subscriptions to that conversation
// are then trimmed to the agents authorized under the first assignment.
func (h *Hub) BroadcastToAuthorized(assignments []Assignment, data []byte, retainUUID string) {
	e := authorizedEvent{Assignments: assignments, Data: data, RetainUUID: retainUUID}
	if !h.publish(topicAuthorized, e) {
		h.pushToAuthorized(e)
	}
}

// BroadcastToSubscribers sends data to the agents, on any instance, subscribed to any of the conversations.
func (h *Hub) BroadcastToSubscribers(uuids []string, data []byte) {
	if len(uuids) == 0 {
		return
	}
	e := subsEvent{UUIDs: uuids, Data: data}
	if !h.publish(topicSubs, e) {
		h.pushToSubscribers(uuids, data)
	}
}

// RetainAuthorizedSubscribers drops, on every instance, the conversation subscriptions of agents
// who may no longer read it under assignment.
func (h *Hub) RetainAuthorizedSubscribers(uuid string, assignment Assignment) {
	e := retainEvent{UUID: uuid, Assignment: assignment}
	if !h.publish(topicRetain, e) {
		h.retainAuthorized(uuid, assignment)
	}
}

func (h *Hub) pushToUsers(users []int, data []byte) {
	h.clientsMutex.RLock()
	defer h.clientsMutex.RUnlock()
	if len(users) == 0 {
		for _, clients := range h.clients {
			for _, client := range clients {
				client.SendMessage(data, websocket.TextMessage)
			}
		}
		return
	}
	for _, userID := range users {
		for _, client := range h.clients[userID] {
			client.SendMessage(data, websocket.TextMessage)
		}
	}
}

func (h *Hub) authorizedLocal(a Assignment) []int {
	if h.resolver == nil {
		return nil
	}
	return h.resolver(a.UserID, a.TeamID)
}

func (h *Hub) pushToAuthorized(e authorizedEvent) {
	var users []int
	for _, a := range e.Assignments {
		for _, id := range h.authorizedLocal(a) {
			if !slices.Contains(users, id) {
				users = append(users, id)
			}
		}
	}
	if len(users) > 0 {
		h.pushToUsers(users, e.Data)
	}
	if e.RetainUUID != "" && len(e.Assignments) > 0 {
		h.retainAuthorized(e.RetainUUID, e.Assignments[0])
	}
}

func (h *Hub) pushToSubscribers(uuids []string, data []byte) {
	seen := map[*Client]struct{}{}
	for _, uuid := range uuids {
		for _, c := range h.ListSubscribers(uuid) {
			if _, ok := seen[c]; ok {
				continue
			}
			seen[c] = struct{}{}
			c.SendMessage(data, websocket.TextMessage)
		}
	}
}

func (h *Hub) retainAuthorized(uuid string, a Assignment) {
	h.RetainSubscribers(uuid, h.authorizedLocal(a))
}

// presenceTimeout bounds presence calls made while handling a connection.
const presenceTimeout = 2 * time.Second

func (h *Hub) presenceChanged(userID int, connected bool) {
	if h.presence == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), presenceTimeout)
		defer cancel()
		if connected {
			h.presence.Connected(ctx, userID)
		} else {
			h.presence.Disconnected(ctx, userID)
		}
	}()
}

func (h *Hub) connectedElsewhere(userID int) bool {
	if h.presence == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), presenceTimeout)
	defer cancel()
	return h.presence.ConnectedElsewhere(ctx, userID)
}

// broadcastMessage is the cluster-aware form of BroadcastMessage.
func (h *Hub) broadcastMessage(msg models.BroadcastMessage) {
	e := usersEvent{Users: msg.Users, Data: msg.Data}
	if !h.publish(topicUsers, e) {
		h.pushToUsers(msg.Users, msg.Data)
	}
}
