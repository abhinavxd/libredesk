package migrations

import (
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

func V2_10_1_RC1(db *sqlx.DB, fs stuffbin.FileSystem, ko *koanf.Koanf) error {
	_, err := db.Exec(`
		ALTER TABLE users
			ADD COLUMN IF NOT EXISTS whatsapp_username TEXT NOT NULL DEFAULT '',
			ADD COLUMN IF NOT EXISTS whatsapp_username_seen_at TIMESTAMPTZ;
		ALTER TABLE contact_channel_identities
			ADD COLUMN IF NOT EXISTS valid_from TIMESTAMPTZ,
			ADD COLUMN IF NOT EXISTS phone_confirmed_at TIMESTAMPTZ,
			ADD COLUMN IF NOT EXISTS retired_at TIMESTAMPTZ,
			ADD COLUMN IF NOT EXISTS whatsapp_account_ids TEXT[] NOT NULL DEFAULT '{}';
		CREATE UNIQUE INDEX IF NOT EXISTS index_unique_active_contact_channel_identity
			ON contact_channel_identities (channel, identifier) WHERE retired_at IS NULL;
		DROP INDEX IF EXISTS index_unique_contact_channel_identities_on_channel_identifier;
	`)
	return err
}
