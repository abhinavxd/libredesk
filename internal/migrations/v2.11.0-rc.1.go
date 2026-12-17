package migrations

import (
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

func V2_11_0_RC1(db *sqlx.DB, fs stuffbin.FileSystem, ko *koanf.Koanf) error {
	if _, err := db.Exec(`
		ALTER TABLE users
			ADD COLUMN IF NOT EXISTS meta JSONB DEFAULT '{}'::jsonb NOT NULL;
		ALTER TABLE contact_channel_identities
			ADD COLUMN IF NOT EXISTS valid_from TIMESTAMPTZ,
			ADD COLUMN IF NOT EXISTS confirmed_at TIMESTAMPTZ,
			ADD COLUMN IF NOT EXISTS retired_at TIMESTAMPTZ,
			ADD COLUMN IF NOT EXISTS channel_account_ids TEXT[] NOT NULL DEFAULT '{}';
		CREATE UNIQUE INDEX IF NOT EXISTS index_unique_active_contact_channel_identity
			ON contact_channel_identities (channel, identifier) WHERE retired_at IS NULL;
		CREATE INDEX IF NOT EXISTS index_retired_contact_channel_identity
			ON contact_channel_identities (channel, identifier, retired_at) WHERE retired_at IS NOT NULL;
		DROP INDEX IF EXISTS index_unique_contact_channel_identities_on_channel_identifier;
	`); err != nil {
		return err
	}
	for _, event := range []string{
		"conversation.priority_changed",
		"conversation.attributes_changed",
		"conversation.team_assigned",
		"conversation.team_unassigned",
		"message.deleted",
		"contact.created",
		"contact.updated",
		"contact.attributes_changed",
		"contact.deleted",
		"contact.blocked",
		"sla.applied",
		"sla.breached",
		"csat.submitted",
		"ai.handed_off",
	} {
		if _, err := db.Exec(`ALTER TYPE webhook_event ADD VALUE IF NOT EXISTS '` + event + `';`); err != nil {
			return err
		}
	}
	return nil
}
