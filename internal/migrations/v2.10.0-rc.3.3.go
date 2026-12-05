package migrations

import (
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

// V2_10_0_RC3_3 lets several instances share the outgoing message queue: an instance claims a
// pending message for a while before sending it.
func V2_10_0_RC3_3(db *sqlx.DB, fs stuffbin.FileSystem, ko *koanf.Koanf) error {
	_, err := db.Exec(`ALTER TABLE conversation_messages ADD COLUMN IF NOT EXISTS send_locked_until TIMESTAMPTZ NULL;`)
	return err
}
