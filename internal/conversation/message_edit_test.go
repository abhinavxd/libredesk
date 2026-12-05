package conversation

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/ws"
	wsmodels "github.com/abhinavxd/libredesk/internal/ws/models"
)

func TestEditIncomingMessageKeepsTheOriginalAndTellsAgents(t *testing.T) {
	f := newSendRetryFixture(t, 0)
	hub := ws.NewHub(f.m.lo, nil)
	f.m.wsHub = hub
	agent := &ws.Client{ID: 1, Hub: hub, Send: make(chan wsmodels.WSMessage, 4)}
	hub.AddClient(agent)

	var convUUID, msgUUID string
	if err := f.db.Get(&convUUID, `SELECT uuid FROM conversations WHERE id = $1`, f.convID); err != nil {
		t.Fatal(err)
	}
	hub.SubscribeOpenConv(agent, convUUID)
	if err := f.db.Get(&msgUUID, `INSERT INTO conversation_messages (conversation_id, type, status, sender_id, sender_type, content, text_content, content_type, source_id)
		SELECT $1, 'incoming', 'received', contact_id, 'contact', 'helo', 'helo', 'text', 'telegram:42:7' FROM conversations WHERE id = $1
		RETURNING uuid`, f.convID); err != nil {
		t.Fatal(err)
	}

	for _, text := range []string{"hello", "hello!"} {
		found, err := f.m.EditIncomingMessage("telegram:42:7", text)
		if err != nil || !found {
			t.Fatalf("edit = %v, %v", found, err)
		}
	}
	var row struct {
		Content string          `db:"content"`
		Meta    json.RawMessage `db:"meta"`
	}
	if err := f.db.Get(&row, `SELECT content, meta FROM conversation_messages WHERE uuid = $1`, msgUUID); err != nil {
		t.Fatal(err)
	}
	var meta map[string]any
	_ = json.Unmarshal(row.Meta, &meta)
	if row.Content != "hello!" || meta["original_content"] != "helo" || meta["edited_at"] == nil {
		t.Fatalf("content %q, meta %v", row.Content, meta)
	}

	select {
	case msg := <-agent.Send:
		var ev struct {
			Type string         `json:"type"`
			Data map[string]any `json:"data"`
		}
		_ = json.Unmarshal(msg.Data, &ev)
		if ev.Type != wsmodels.MessageTypeMessageUpdate || ev.Data["uuid"] != msgUUID || ev.Data["content"] != "hello" {
			t.Fatalf("got %s", msg.Data)
		}
	case <-time.After(time.Second):
		t.Fatal("agent viewing the conversation was not told about the edit")
	}

	if found, err := f.m.EditIncomingMessage("telegram:42:999", "x"); err != nil || found {
		t.Fatalf("editing an unknown message = %v, %v", found, err)
	}
	// Agents' own messages cannot be rewritten this way.
	if _, err := f.db.Exec(`UPDATE conversation_messages SET source_id = 'telegram:42:8' WHERE uuid = $1`, f.first); err != nil {
		t.Fatal(err)
	}
	if found, _ := f.m.EditIncomingMessage("telegram:42:8", "x"); found {
		t.Fatal("an outgoing message was edited")
	}
}
