package migrations

import (
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

func V2_11_0_RC2(db *sqlx.DB, fs stuffbin.FileSystem, ko *koanf.Koanf) error {
	_, err := db.Exec(`
		ALTER TABLE inboxes
			ADD COLUMN IF NOT EXISTS cc_on_automated_replies BOOL NOT NULL DEFAULT false;
	`)
	return err
}
