package migrations

import (
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

func V2_11_0_RC3(db *sqlx.DB, fs stuffbin.FileSystem, ko *koanf.Koanf) error {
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
	return nil
}
