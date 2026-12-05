package dbutil

import (
	"context"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"
)

// SchemaLockKey is the Postgres advisory lock key that serialises schema
// installs and upgrades across instances. The value is arbitrary but must
// never change between releases.
const SchemaLockKey int64 = 0x4c44534348454d41 // "LDSCHEMA"

// WithAdvisoryLock runs fn while holding a session-level Postgres advisory
// lock on key. Other processes calling it with the same key wait until fn
// returns, so only one of them changes the schema at a time. The lock lives on
// a dedicated connection and is released when fn returns, or by Postgres when
// the connection drops (for example if the process exits inside fn).
func WithAdvisoryLock(ctx context.Context, db *sqlx.DB, key int64, fn func() error) error {
	conn, err := db.Connx(ctx)
	if err != nil {
		return fmt.Errorf("getting connection for advisory lock: %w", err)
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, key); err != nil {
		return fmt.Errorf("acquiring advisory lock: %w", err)
	}
	defer func() {
		// Use a fresh context so the unlock still runs if ctx was cancelled.
		unlockCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, _ = conn.ExecContext(unlockCtx, `SELECT pg_advisory_unlock($1)`, key)
	}()

	return fn()
}
