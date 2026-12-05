package main

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

func lastRecordedVersion(t *testing.T, db *sqlx.DB) string {
	t.Helper()
	v, err := getLastMigrationVersion(db)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestTransactionalMigrationRollsBack(t *testing.T) {
	db := testutil.NewDB(t, "upgrade_tx")
	before := lastRecordedVersion(t, db)

	failing := migFunc{version: "v99.0.0", txFn: func(tx *sqlx.Tx, _ stuffbin.FileSystem, _ *koanf.Koanf) error {
		if _, err := tx.Exec(`CREATE TABLE migration_probe (id INT)`); err != nil {
			return err
		}
		return errors.New("boom")
	}}
	if err := runMigration(db, nil, nil, failing); err == nil {
		t.Fatal("expected an error")
	}
	var exists bool
	if err := db.Get(&exists, `SELECT to_regclass('migration_probe') IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Fatal("a failed migration left its table behind")
	}
	if got := lastRecordedVersion(t, db); got != before {
		t.Fatalf("version recorded after a failure: %s", got)
	}

	ok := migFunc{version: "v99.0.0", txFn: func(tx *sqlx.Tx, _ stuffbin.FileSystem, _ *koanf.Koanf) error {
		_, err := tx.Exec(`CREATE TABLE migration_probe (id INT)`)
		return err
	}}
	if err := runMigration(db, nil, nil, ok); err != nil {
		t.Fatal(err)
	}
	if got := lastRecordedVersion(t, db); got != "v99.0.0" {
		t.Fatalf("version %s, want v99.0.0", got)
	}
}

func TestAdvisoryLockSerialisesUpgrades(t *testing.T) {
	db := testutil.NewDB(t, "upgrade_lock")
	var (
		running, maxRunning atomic.Int32
		wg                  sync.WaitGroup
	)
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := dbutil.WithAdvisoryLock(context.Background(), db, dbutil.SchemaLockKey, func() error {
				n := running.Add(1)
				for {
					m := maxRunning.Load()
					if n <= m || maxRunning.CompareAndSwap(m, n) {
						break
					}
				}
				time.Sleep(100 * time.Millisecond)
				running.Add(-1)
				return nil
			})
			if err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if maxRunning.Load() != 1 {
		t.Fatalf("%d upgrades ran at once", maxRunning.Load())
	}
}
