package conversation

import (
	"encoding/json"
	"strings"
	"testing"

	authzmodels "github.com/abhinavxd/libredesk/internal/authz/models"
	cmodels "github.com/abhinavxd/libredesk/internal/conversation/models"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/abhinavxd/libredesk/internal/ws"
	wsmodels "github.com/abhinavxd/libredesk/internal/ws/models"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

type agentsByID struct {
	userStore
	agents map[int]umodels.User
}

func (s agentsByID) GetAgentCachedOrLoad(id int) (umodels.User, error) { return s.agents[id], nil }

func TestConvToBroadcastOmitsPerUserFields(t *testing.T) {
	c := &cmodels.ConversationListItem{
		ID:                   42,
		UnreadMessageCount:   7,
		MentionedMessageUUID: null.StringFrom("abc-123"),
		Subject:              null.StringFrom("hello"),
		AssignedUserID:       null.IntFrom(7),
		Assignee:             json.RawMessage(`{"id":7,"first_name":"Agent","last_name":"One","avatar_url":"/avatar.png","type":"agent","availability_status":"online"}`),
	}
	b, err := json.Marshal(convToBroadcast(c))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if strings.Contains(s, "unread_message_count") || strings.Contains(s, "mentioned_message_uuid") {
		t.Fatalf("per-user field leaked: %s", s)
	}
	if !strings.Contains(s, `"id":42`) || !strings.Contains(s, "hello") {
		t.Fatalf("normal fields missing: %s", s)
	}
	var payload struct {
		Assignee json.RawMessage `json:"assignee"`
	}
	if err := json.Unmarshal(b, &payload); err != nil {
		t.Fatal(err)
	}
	wantAssignee, err := json.Marshal(c.Assignee)
	if err != nil {
		t.Fatal(err)
	}
	if string(payload.Assignee) != string(wantAssignee) {
		t.Fatalf("assignee details missing: %s", payload.Assignee)
	}
	for _, assignee := range []json.RawMessage{nil, json.RawMessage(`null`)} {
		c.Assignee = assignee
		b, err := json.Marshal(convToBroadcast(c))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), `"assignee":null`) {
			t.Fatalf("unassigned conversation has a non-null assignee: %s", b)
		}
	}
	if got, _ := json.Marshal(convToBroadcast(nil)); string(got) != "null" {
		t.Fatalf("nil conv = %s", got)
	}
}

func TestReassignmentHidesDetailsFromAgentsWhoLostAccess(t *testing.T) {
	lo := logf.New(logf.Opts{})
	hub := ws.NewHub(&lo, nil /** userStore **/)
	agents := map[int]umodels.User{}
	clients := map[int]*ws.Client{}
	for id := 1; id <= 3; id++ {
		agents[id] = umodels.User{ID: id, Enabled: true, Permissions: []string{authzmodels.PermConversationsRead, authzmodels.PermConversationsReadAssigned}}
		clients[id] = &ws.Client{ID: id, Hub: hub, Send: make(chan wsmodels.WSMessage, 1)}
		hub.AddClient(clients[id])
	}
	m := &Manager{lo: &lo, wsHub: hub, userStore: agentsByID{agents: agents}}

	oldConv := &cmodels.ConversationListItem{UUID: "ticket", AssignedUserID: null.IntFrom(1)}
	newConv := &cmodels.ConversationListItem{UUID: "ticket", AssignedUserID: null.IntFrom(2), CustomAttributes: json.RawMessage(`{"plan":"secret-plan"}`)}
	newConv.Contact.CustomAttributes = json.RawMessage(`{"city":"secret-city"}`)
	m.BroadcastConvReassignment(oldConv, newConv)

	for id, want := range map[int]struct{ sent, details bool }{1: {true, false}, 2: {true, true}, 3: {false, false}} {
		var got string
		select {
		case msg := <-clients[id].Send:
			got = string(msg.Data)
		default:
		}
		if (got != "") != want.sent {
			t.Fatalf("agent %d: got an update = %v, want %v", id, got != "", want.sent)
		}
		if strings.Contains(got, "secret-plan") != want.details || strings.Contains(got, "secret-city") != want.details {
			t.Fatalf("agent %d: details sent, want %v: %s", id, want.details, got)
		}
	}
}
