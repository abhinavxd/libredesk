package migrations

import (
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

func V2_11_0_RC2(db *sqlx.DB, fs stuffbin.FileSystem, ko *koanf.Koanf) error {
	for _, activityType := range []string{
		"agent_created",
		"agents_imported",
		"agent_updated",
		"agent_deleted",
		"agent_api_key_generated",
		"agent_api_key_revoked",
		"role_deleted",
		"oidc_updated",
		"inbox_updated",
		"inbox_deleted",
		"automation_rule_updated",
		"automation_rule_deleted",
		"sla_updated",
		"sla_deleted",
		"business_hours_updated",
		"settings_updated",
		"webhook_created",
		"webhook_updated",
		"ai_settings_updated",
		"ai_tool_created",
		"ai_tool_updated",
		"private_note_deleted",
		"contact_blocked",
	} {
		if _, err := db.Exec(`ALTER TYPE activity_log_type ADD VALUE IF NOT EXISTS '` + activityType + `';`); err != nil {
			return err
		}
	}

	// The activity log lists newest first with NULLS LAST, which a plain created_at index can't serve without a full sort.
	if _, err := db.Exec(`
		CREATE INDEX IF NOT EXISTS index_activity_logs_on_actor_id_created_at ON activity_logs (actor_id, created_at DESC NULLS LAST);
		CREATE INDEX IF NOT EXISTS index_activity_logs_on_activity_type_created_at ON activity_logs (activity_type, created_at DESC NULLS LAST);
		CREATE INDEX IF NOT EXISTS index_activity_logs_on_created_at_desc ON activity_logs (created_at DESC NULLS LAST);

		-- The composite indexes cover lookups by actor and activity type.
		DROP INDEX IF EXISTS index_activity_logs_on_actor_id;
		DROP INDEX IF EXISTS index_activity_logs_on_activity_type;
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
