package migrations

import (
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

func V2_11_0_RC2(db *sqlx.DB, fs stuffbin.FileSystem, ko *koanf.Koanf) error {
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

	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS user_two_factor (
    user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE ON UPDATE CASCADE,
    secret TEXT NOT NULL,
    enabled BOOLEAN NOT NULL DEFAULT FALSE,
    last_step BIGINT NOT NULL DEFAULT -1,
    recovery_hashes TEXT[] NOT NULL DEFAULT '{}',
    failed_attempts INTEGER NOT NULL DEFAULT 0,
    locked_until TIMESTAMPTZ,
    setup_expires_at TIMESTAMPTZ NOT NULL
);`)
	if err != nil {
		return err
	}

	_, err = db.Exec(`INSERT INTO settings (key, value) VALUES ('security.require_two_factor', 'false'::jsonb) ON CONFLICT (key) DO NOTHING;`)
	return err
}
