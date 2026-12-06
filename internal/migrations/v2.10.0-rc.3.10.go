package migrations

import (
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

// V2_10_0_RC3_10 adds scheduled replies and message reactions.
func V2_10_0_RC3_10(db *sqlx.DB, fs stuffbin.FileSystem, ko *koanf.Koanf) error {
	for _, q := range []string{
		`ALTER TABLE conversation_messages ADD COLUMN IF NOT EXISTS scheduled_at TIMESTAMPTZ NULL`,
		`CREATE INDEX IF NOT EXISTS index_conversation_messages_on_scheduled_at ON conversation_messages (scheduled_at) WHERE status = 'pending' AND scheduled_at IS NOT NULL`,
		`CREATE TABLE IF NOT EXISTS message_reactions (
			id BIGSERIAL PRIMARY KEY,
			created_at TIMESTAMPTZ DEFAULT NOW() NOT NULL,
			message_id BIGINT NOT NULL REFERENCES conversation_messages(id) ON DELETE CASCADE ON UPDATE CASCADE,
			user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE ON UPDATE CASCADE,
			emoji TEXT NOT NULL,
			CONSTRAINT constraint_message_reactions_on_emoji CHECK (length(emoji) BETWEEN 1 AND 32),
			CONSTRAINT constraint_message_reactions_unique UNIQUE (message_id, user_id)
		)`,
	} {
		if _, err := db.Exec(q); err != nil {
			return err
		}
	}
	return nil
}
