package migrations

import (
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

func V2_10_0_RC4(db *sqlx.DB, fs stuffbin.FileSystem, ko *koanf.Koanf) error {
	_, err := db.Exec(`
		ALTER TABLE users ADD COLUMN IF NOT EXISTS meta JSONB NOT NULL DEFAULT '{}'::jsonb;

		INSERT INTO settings (key, value) VALUES
			('translation.enabled', 'false'::jsonb),
			('translation.provider', '"none"'::jsonb),
			('translation.api_key', '""'::jsonb),
			('translation.endpoint', '""'::jsonb),
			('translation.model', '""'::jsonb)
		ON CONFLICT (key) DO NOTHING;
	`)
	return err
}
