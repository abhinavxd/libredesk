package conversation

import (
	"database/sql"
	"encoding/json"
	"errors"
)

// EditIncomingMessage replaces the text of the customer message with sourceID after the
// customer edited it in their messaging app, and shows the change to agents. It reports false
// when no such message was stored.
func (m *Manager) EditIncomingMessage(sourceID, content string) (bool, error) {
	var row struct {
		UUID             string          `db:"uuid"`
		ConversationUUID string          `db:"conversation_uuid"`
		Meta             json.RawMessage `db:"meta"`
	}
	if err := m.q.EditIncomingMessage.Get(&row, sourceID, content); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		m.lo.Error("error editing incoming message", "source_id", sourceID, "error", err)
		return false, err
	}
	m.BroadcastMessageUpdate(row.ConversationUUID, row.UUID, map[string]any{
		"content":      content,
		"text_content": content,
		"meta":         stripCSATUUID(row.Meta),
	})
	return true, nil
}
