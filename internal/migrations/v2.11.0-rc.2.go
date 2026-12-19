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
	for name, ddl := range map[string]string{
		"index_activity_logs_on_actor_id_created_at":      `CREATE INDEX CONCURRENTLY IF NOT EXISTS index_activity_logs_on_actor_id_created_at ON activity_logs (actor_id, created_at DESC NULLS LAST)`,
		"index_activity_logs_on_activity_type_created_at": `CREATE INDEX CONCURRENTLY IF NOT EXISTS index_activity_logs_on_activity_type_created_at ON activity_logs (activity_type, created_at DESC NULLS LAST)`,
		"index_activity_logs_on_created_at_desc":          `CREATE INDEX CONCURRENTLY IF NOT EXISTS index_activity_logs_on_created_at_desc ON activity_logs (created_at DESC NULLS LAST)`,
	} {
		if err := createIndexConcurrently(db, name, ddl); err != nil {
			return err
		}
	}

	// The composite indexes cover lookups by actor and activity type.
	if _, err := db.Exec(`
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
	return nil
}
