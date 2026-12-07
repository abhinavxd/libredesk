// Copyright Kailash Nadh (https://github.com/knadh/listmonk)
// SPDX-License-Identifier: AGPL-3.0
// Adapted from listmonk for Libredesk.

package main

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/migrations"
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
	"golang.org/x/mod/semver"
)

// migFunc represents a migration function for a particular version.
// fn (generally) executes database migrations and additionally
// takes the filesystem and config objects in case there are additional bits
// of logic to be performed before executing upgrades. fn is idempotent.
//
// New migrations should set txFn instead of fn: it runs in a transaction
// together with recording the version, so a failure leaves nothing half
// applied. fn remains for older migrations and for statements that cannot run
// in a transaction, such as CREATE INDEX CONCURRENTLY.
type migFunc struct {
	version string
	fn      func(*sqlx.DB, stuffbin.FileSystem, *koanf.Koanf) error
	txFn    func(*sqlx.Tx, stuffbin.FileSystem, *koanf.Koanf) error
}

// migList is the list of available migList ordered by the semver.
// Each migration is a Go file in internal/migrations named after the semver.
// The functions are named as: v0.7.0 => migrations.V0_7_0() and are idempotent.
var migList = []migFunc{
	{version: "v0.3.0", fn: migrations.V0_3_0},
	{version: "v0.4.0", fn: migrations.V0_4_0},
	{version: "v0.5.0", fn: migrations.V0_5_0},
	{version: "v0.6.0", fn: migrations.V0_6_0},
	{version: "v0.7.0", fn: migrations.V0_7_0},
	{version: "v0.7.4", fn: migrations.V0_7_4},
	{version: "v0.8.5", fn: migrations.V0_8_5},
	{version: "v0.9.1", fn: migrations.V0_9_1},
	{version: "v0.10.0", fn: migrations.V0_10_0},
	{version: "v1.0.1", fn: migrations.V1_0_1},
	{version: "v2.0.0", fn: migrations.V2_0_0},
	{version: "v2.2.0", fn: migrations.V2_2_0},
	{version: "v2.3.0", fn: migrations.V2_3_0},
	{version: "v2.4.0", fn: migrations.V2_4_0},
	{version: "v2.5.0", fn: migrations.V2_5_0},
	{version: "v2.6.0", fn: migrations.V2_6_0},
	{version: "v2.8.0", fn: migrations.V2_8_0},
	{version: "v2.9.0-rc.8", fn: migrations.V2_9_0_RC8},
	{version: "v2.9.0-rc.9", fn: migrations.V2_9_0_RC9},
	{version: "v2.9.0-rc.10", fn: migrations.V2_9_0_RC10},
	{version: "v2.10.0-rc.1", fn: migrations.V2_10_0_RC1},
	{version: "v2.10.0-rc.2", fn: migrations.V2_10_0_RC2},
	{version: "v2.10.0-rc.3", fn: migrations.V2_10_0_RC3},
	{version: "v2.10.0-rc.3.1", fn: migrations.V2_10_0_RC3_1},
	{version: "v2.10.0-rc.3.2", fn: migrations.V2_10_0_RC3_2},
	{version: "v2.10.0-rc.3.3", fn: migrations.V2_10_0_RC3_3},
	{version: "v2.10.0-rc.3.4", fn: migrations.V2_10_0_RC3_4},
	{version: "v2.10.0-rc.3.5", fn: migrations.V2_10_0_RC3_5},
	{version: "v2.10.0-rc.3.6", fn: migrations.V2_10_0_RC3_6},
	{version: "v2.10.0-rc.3.7", fn: migrations.V2_10_0_RC3_7},
	{version: "v2.10.0-rc.3.8", fn: migrations.V2_10_0_RC3_8},
	{version: "v2.10.0-rc.3.9", fn: migrations.V2_10_0_RC3_9},
	{version: "v2.10.0-rc.3.10", fn: migrations.V2_10_0_RC3_10},
	{version: "v2.10.0-rc.3.11", fn: migrations.V2_10_0_RC3_11},
	{version: "v2.10.0-rc.3.12", txFn: migrations.V2_10_0_RC3_12},
	{version: "v2.10.0-rc.3.13", txFn: migrations.V2_10_0_RC3_13},
}

// upgrade upgrades the database to the current version by running SQL migration files
// for all version from the last known version to the current one.
func upgrade(db *sqlx.DB, fs stuffbin.FileSystem, prompt bool) {
	if prompt {
		var ok string
		fmt.Printf("** IMPORTANT: Take a backup of the database before upgrading.\n")
		fmt.Print("continue (y/n)?  ")
		if _, err := fmt.Scanf("%s", &ok); err != nil {
			log.Fatalf("error reading value from terminal: %v", err)
		}
		if !strings.EqualFold(ok, "y") {
			fmt.Println("upgrade cancelled")
			return
		}
	}

	// Several instances may start at once with --upgrade; the lock lets one of
	// them migrate while the others wait and then find nothing left to do.
	if err := dbutil.WithAdvisoryLock(context.Background(), db, dbutil.SchemaLockKey, func() error {
		return runMigrations(db, fs, ko)
	}); err != nil {
		log.Fatalf("%v", err)
	}
}

// runMigrations runs the pending migrations in order. The caller holds the schema lock.
func runMigrations(db *sqlx.DB, fs stuffbin.FileSystem, ko *koanf.Koanf) error {
	_, toRun, err := getPendingMigrations(db)
	if err != nil {
		return fmt.Errorf("error checking migrations: %w", err)
	}

	// No migrations to run.
	if len(toRun) == 0 {
		log.Printf("no upgrades to run. Database is up to date.")
		return nil
	}

	// Execute migrations in succession.
	for _, m := range toRun {
		log.Printf("running migration %s", m.version)
		if err := runMigration(db, fs, ko, m); err != nil {
			return fmt.Errorf("error running migration %s: %w", m.version, err)
		}
	}

	log.Printf("upgrade complete")
	return nil
}

// runMigration applies one migration and records its version.
func runMigration(db *sqlx.DB, fs stuffbin.FileSystem, ko *koanf.Koanf, m migFunc) error {
	if m.txFn != nil {
		tx, err := db.Beginx()
		if err != nil {
			return err
		}
		defer tx.Rollback() //nolint:errcheck // No-op after Commit.
		if err := m.txFn(tx, fs, ko); err != nil {
			return err
		}
		if err := recordMigrationVersion(m.version, tx); err != nil {
			return fmt.Errorf("recording version: %w", err)
		}
		return tx.Commit()
	}

	if err := m.fn(db, fs, ko); err != nil {
		return err
	}
	// Record the migration version in the settings table. There was no
	// settings table until v0.7.0, so ignore the no-table errors.
	if err := recordMigrationVersion(m.version, db); err != nil && !dbutil.IsTableNotExistError(err) {
		return fmt.Errorf("recording version: %w", err)
	}
	return nil
}

// getPendingMigrations gets the pending migrations by comparing the last
// recorded migration in the DB against all migrations listed in `migrations`.
func getPendingMigrations(db *sqlx.DB) (string, []migFunc, error) {
	lastVer, err := getLastMigrationVersion(db)
	if err != nil {
		return "", nil, err
	}

	// Iterate through the migration versions and get everything above the last
	// upgraded semver.
	var toRun []migFunc
	for i, m := range migList {
		if semver.Compare(m.version, lastVer) > 0 {
			toRun = migList[i:]
			break
		}
	}

	return lastVer, toRun, nil
}

// getLastMigrationVersion returns the last migration semver recorded in the DB.
// If there isn't any, `v0.0.0` is returned.
func getLastMigrationVersion(db *sqlx.DB) (string, error) {
	var v string
	if err := db.Get(&v, `
		SELECT COALESCE(
			(SELECT value->>-1 FROM settings WHERE key='migrations'),
		'v0.0.0')`); err != nil {
		if dbutil.IsTableNotExistError(err) {
			return "v0.0.0", nil
		}
		return v, err
	}
	return v, nil
}

// recordMigrationVersion inserts the given version (of DB migration) into the
// `migrations` array in the settings table.
func recordMigrationVersion(ver string, db sqlx.Execer) error {
	_, err := db.Exec(`INSERT INTO settings (key, value)
	VALUES('migrations', JSONB_BUILD_ARRAY($1::TEXT))
	ON CONFLICT (key) DO UPDATE SET value = settings.value || EXCLUDED.value`, ver)
	return err
}

// checkPendingUpgrade checks if the current database schema matches the expected binary version.
func checkPendingUpgrade(db *sqlx.DB) {
	lastVer, toRun, err := getPendingMigrations(db)
	if err != nil {
		log.Fatalf("error checking migrations: %v", err)
	}

	// No migrations to run.
	if len(toRun) == 0 {
		return
	}

	var vers []string
	for _, m := range toRun {
		vers = append(vers, m.version)
	}

	log.Fatalf(`there are %d pending database upgrade(s): %v. The last upgrade was %s. Backup the database and run libredesk --upgrade`,
		len(toRun), vers, lastVer)
}
