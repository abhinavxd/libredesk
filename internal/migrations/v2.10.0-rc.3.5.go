package migrations

import (
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

// V2_10_0_RC3_5 adds external bots: assistants that answer through a webhook.
func V2_10_0_RC3_5(db *sqlx.DB, fs stuffbin.FileSystem, ko *koanf.Koanf) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS ai_assistant_webhooks (
			assistant_id INTEGER PRIMARY KEY REFERENCES ai_assistants(id) ON DELETE CASCADE,
			created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			url TEXT NOT NULL,
			secret TEXT NOT NULL,
			token TEXT NOT NULL,
			token_hash TEXT NOT NULL UNIQUE,
			CONSTRAINT constraint_ai_assistant_webhooks_on_url CHECK (length(url) <= 2048)
		);
	`)
	return err
}
