package migrations

import (
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

// V2_10_0_RC3_7 adds the Facebook Messenger and Instagram channels.
func V2_10_0_RC3_7(db *sqlx.DB, fs stuffbin.FileSystem, ko *koanf.Koanf) error {
	for _, q := range []string{
		`ALTER TYPE channels ADD VALUE IF NOT EXISTS 'messenger';`,
		`ALTER TYPE channels ADD VALUE IF NOT EXISTS 'instagram';`,
	} {
		if _, err := db.Exec(q); err != nil {
			return err
		}
	}
	return nil
}
