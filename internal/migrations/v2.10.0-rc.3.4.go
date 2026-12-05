package migrations

import (
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

// V2_10_0_RC3_4 adds two-factor authentication with an authenticator app and recovery codes.
func V2_10_0_RC3_4(db *sqlx.DB, fs stuffbin.FileSystem, ko *koanf.Koanf) error {
	_, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS user_two_factor (
			user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE ON UPDATE CASCADE,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			secret TEXT NOT NULL,
			enabled_at TIMESTAMPTZ NULL,
			last_used_step BIGINT NOT NULL DEFAULT 0
		);
		CREATE TABLE IF NOT EXISTS user_recovery_codes (
			id BIGSERIAL PRIMARY KEY,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE ON UPDATE CASCADE,
			code_hash TEXT NOT NULL,
			used_at TIMESTAMPTZ NULL,
			CONSTRAINT constraint_user_recovery_codes_unique UNIQUE (user_id, code_hash)
		);
	`)
	return err
}
