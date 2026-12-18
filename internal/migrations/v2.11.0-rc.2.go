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
	return nil
}
