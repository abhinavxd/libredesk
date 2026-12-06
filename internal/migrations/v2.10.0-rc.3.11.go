package migrations

import (
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

// V2_10_0_RC3_11 adds API idempotency keys, WhatsApp message pricing and the WhatsApp rates setting.
func V2_10_0_RC3_11(db *sqlx.DB, fs stuffbin.FileSystem, ko *koanf.Koanf) error {
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS api_idempotency_keys (
			id BIGSERIAL PRIMARY KEY,
			created_at TIMESTAMPTZ DEFAULT NOW() NOT NULL,
			updated_at TIMESTAMPTZ DEFAULT NOW() NOT NULL,
			user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE ON UPDATE CASCADE,
			idempotency_key TEXT NOT NULL,
			request_hash TEXT NOT NULL,
			status_code INT NULL,
			content_type TEXT NULL,
			response BYTEA NULL,
			CONSTRAINT constraint_api_idempotency_keys_on_key CHECK (length(idempotency_key) BETWEEN 1 AND 255),
			CONSTRAINT constraint_api_idempotency_keys_unique UNIQUE (user_id, idempotency_key)
		)`,
		`CREATE INDEX IF NOT EXISTS index_api_idempotency_keys_on_created_at ON api_idempotency_keys (created_at)`,
		`CREATE TABLE IF NOT EXISTS whatsapp_message_pricing (
			message_id BIGINT PRIMARY KEY REFERENCES conversation_messages(id) ON DELETE CASCADE ON UPDATE CASCADE,
			created_at TIMESTAMPTZ DEFAULT NOW() NOT NULL,
			updated_at TIMESTAMPTZ DEFAULT NOW() NOT NULL,
			inbox_id INT NOT NULL REFERENCES inboxes(id) ON DELETE CASCADE ON UPDATE CASCADE,
			category TEXT NOT NULL,
			pricing_model TEXT NOT NULL DEFAULT '',
			pricing_type TEXT NOT NULL DEFAULT '',
			billable BOOLEAN NOT NULL DEFAULT false,
			CONSTRAINT constraint_whatsapp_message_pricing_on_category CHECK (length(category) BETWEEN 1 AND 64)
		)`,
		`CREATE INDEX IF NOT EXISTS index_whatsapp_message_pricing_on_created_at ON whatsapp_message_pricing (created_at, inbox_id)`,
		`INSERT INTO settings ("key", value) VALUES
			('whatsapp.rates', '{"currency": "USD", "marketing": 0, "utility": 0, "authentication": 0, "service": 0}'::jsonb)
			ON CONFLICT ("key") DO NOTHING`,
	} {
		if _, err := db.Exec(q); err != nil {
			return err
		}
	}
	return nil
}
