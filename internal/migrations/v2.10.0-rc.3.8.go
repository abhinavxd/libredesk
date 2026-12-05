package migrations

import (
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

// V2_10_0_RC3_8 adds what campaigns need from contacts: marketing consent with its history,
// tags on contacts, saved segments, the opt-out and opt-in keywords, and the contacts:import
// and campaigns:manage permissions for the Admin role.
func V2_10_0_RC3_8(db *sqlx.DB, fs stuffbin.FileSystem, ko *koanf.Koanf) error {
	for _, q := range []string{
		`DO $$ BEGIN
			CREATE TYPE marketing_consent AS ENUM ('unknown', 'granted', 'revoked');
		EXCEPTION WHEN duplicate_object THEN NULL; END $$;`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS marketing_consent marketing_consent DEFAULT 'unknown' NOT NULL`,
		`ALTER TABLE users ADD COLUMN IF NOT EXISTS marketing_consent_at TIMESTAMPTZ NULL`,
		`CREATE TABLE IF NOT EXISTS contact_consent_events (
			id BIGSERIAL PRIMARY KEY,
			created_at TIMESTAMPTZ DEFAULT NOW() NOT NULL,
			contact_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE ON UPDATE CASCADE,
			status marketing_consent NOT NULL,
			source TEXT NOT NULL,
			actor_id BIGINT NULL REFERENCES users(id) ON DELETE SET NULL ON UPDATE CASCADE,
			note TEXT DEFAULT '' NOT NULL,
			CONSTRAINT constraint_contact_consent_events_on_source CHECK (length(source) <= 50),
			CONSTRAINT constraint_contact_consent_events_on_note CHECK (length(note) <= 1000)
		)`,
		`CREATE INDEX IF NOT EXISTS index_contact_consent_events_on_contact_id ON contact_consent_events (contact_id, created_at DESC)`,
		`CREATE TABLE IF NOT EXISTS contact_tags (
			contact_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE ON UPDATE CASCADE,
			tag_id INT NOT NULL REFERENCES tags(id) ON DELETE CASCADE ON UPDATE CASCADE,
			created_at TIMESTAMPTZ DEFAULT NOW() NOT NULL,
			PRIMARY KEY (contact_id, tag_id)
		)`,
		`CREATE INDEX IF NOT EXISTS index_contact_tags_on_tag_id ON contact_tags (tag_id, contact_id)`,
		`CREATE TABLE IF NOT EXISTS contact_segments (
			id SERIAL PRIMARY KEY,
			created_at TIMESTAMPTZ DEFAULT NOW() NOT NULL,
			updated_at TIMESTAMPTZ DEFAULT NOW() NOT NULL,
			"name" TEXT NOT NULL UNIQUE,
			description TEXT DEFAULT '' NOT NULL,
			rules JSONB DEFAULT '{}'::jsonb NOT NULL,
			CONSTRAINT constraint_contact_segments_on_name CHECK (length("name") <= 140),
			CONSTRAINT constraint_contact_segments_on_description CHECK (length(description) <= 1000)
		)`,
		`INSERT INTO settings ("key", value) VALUES
			('marketing.opt_out_keywords', '["STOP", "BAJA", "UNSUBSCRIBE", "CANCELAR"]'::jsonb),
			('marketing.opt_in_keywords', '["START", "ALTA", "SUBSCRIBE"]'::jsonb),
			('marketing.opt_out_reply', '""'::jsonb),
			('marketing.opt_in_reply', '""'::jsonb)
		ON CONFLICT ("key") DO NOTHING`,
	} {
		if _, err := db.Exec(q); err != nil {
			return err
		}
	}
	for _, permission := range []string{"contacts:import", "campaigns:manage"} {
		if _, err := db.Exec(`UPDATE roles SET permissions = array_append(permissions, $1)
			WHERE name = 'Admin' AND NOT ($1 = ANY(permissions))`, permission); err != nil {
			return err
		}
	}
	return nil
}
