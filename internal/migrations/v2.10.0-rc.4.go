package migrations

import (
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

func V2_10_0_RC4(db *sqlx.DB, fs stuffbin.FileSystem, ko *koanf.Koanf) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS message_source_id_tombstones (
			source_id TEXT PRIMARY KEY,
			created_at TIMESTAMPTZ DEFAULT NOW() NOT NULL
		);

		INSERT INTO message_source_id_tombstones (source_id)
		SELECT DISTINCT source_id
		FROM conversation_messages
		WHERE source_id IS NOT NULL AND source_id <> ''
		ON CONFLICT (source_id) DO NOTHING;

		CREATE OR REPLACE FUNCTION record_deleted_message_source_id() RETURNS trigger AS $$
		BEGIN
			IF OLD.source_id IS NOT NULL AND OLD.source_id <> '' THEN
				INSERT INTO message_source_id_tombstones (source_id) VALUES (OLD.source_id)
				ON CONFLICT (source_id) DO NOTHING;
			END IF;
			RETURN OLD;
		END;
		$$ LANGUAGE plpgsql;

		DROP TRIGGER IF EXISTS record_deleted_message_source_id ON conversation_messages;
		CREATE TRIGGER record_deleted_message_source_id
		AFTER DELETE ON conversation_messages
		FOR EACH ROW EXECUTE FUNCTION record_deleted_message_source_id();
	`)
	return err
}
