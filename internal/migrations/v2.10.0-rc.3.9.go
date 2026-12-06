package migrations

import (
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

// V2_10_0_RC3_9 adds WhatsApp campaigns and their recipients.
func V2_10_0_RC3_9(db *sqlx.DB, fs stuffbin.FileSystem, ko *koanf.Koanf) error {
	for _, q := range []string{
		`DO $$ BEGIN
			CREATE TYPE campaign_status AS ENUM ('draft', 'scheduled', 'running', 'paused', 'completed', 'cancelled');
		EXCEPTION WHEN duplicate_object THEN NULL; END $$;`,
		`DO $$ BEGIN
			CREATE TYPE campaign_recipient_status AS ENUM ('pending', 'sending', 'queued', 'skipped', 'failed');
		EXCEPTION WHEN duplicate_object THEN NULL; END $$;`,
		`CREATE TABLE IF NOT EXISTS campaigns (
			id SERIAL PRIMARY KEY,
			created_at TIMESTAMPTZ DEFAULT NOW() NOT NULL,
			updated_at TIMESTAMPTZ DEFAULT NOW() NOT NULL,
			"name" TEXT NOT NULL,
			inbox_id INT NOT NULL REFERENCES inboxes(id) ON DELETE CASCADE ON UPDATE CASCADE,
			segment_id INT NULL REFERENCES contact_segments(id) ON DELETE RESTRICT ON UPDATE CASCADE,
			template_id INT NULL REFERENCES whatsapp_templates(id) ON DELETE SET NULL ON UPDATE CASCADE,
			template_params JSONB DEFAULT '{}'::jsonb NOT NULL,
			status campaign_status DEFAULT 'draft' NOT NULL,
			consent_mode TEXT DEFAULT 'granted' NOT NULL,
			rate_per_minute INT DEFAULT 60 NOT NULL,
			scheduled_at TIMESTAMPTZ NULL,
			started_at TIMESTAMPTZ NULL,
			finished_at TIMESTAMPTZ NULL,
			next_send_at TIMESTAMPTZ NULL,
			audience_ready BOOLEAN DEFAULT FALSE NOT NULL,
			created_by BIGINT NULL REFERENCES users(id) ON DELETE SET NULL ON UPDATE CASCADE,
			last_error TEXT DEFAULT '' NOT NULL,
			CONSTRAINT constraint_campaigns_on_name CHECK (length("name") <= 140),
			CONSTRAINT constraint_campaigns_on_consent_mode CHECK (consent_mode IN ('granted', 'not_revoked')),
			CONSTRAINT constraint_campaigns_on_rate CHECK (rate_per_minute BETWEEN 1 AND 600),
			CONSTRAINT constraint_campaigns_on_last_error CHECK (length(last_error) <= 1000)
		)`,
		`CREATE INDEX IF NOT EXISTS index_campaigns_on_status ON campaigns (status)`,
		`CREATE TABLE IF NOT EXISTS campaign_recipients (
			id BIGSERIAL PRIMARY KEY,
			created_at TIMESTAMPTZ DEFAULT NOW() NOT NULL,
			updated_at TIMESTAMPTZ DEFAULT NOW() NOT NULL,
			campaign_id INT NOT NULL REFERENCES campaigns(id) ON DELETE CASCADE ON UPDATE CASCADE,
			contact_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE ON UPDATE CASCADE,
			wa_id TEXT DEFAULT '' NOT NULL,
			status campaign_recipient_status DEFAULT 'pending' NOT NULL,
			conversation_id BIGINT NULL REFERENCES conversations(id) ON DELETE SET NULL ON UPDATE CASCADE,
			message_id BIGINT NULL REFERENCES conversation_messages(id) ON DELETE SET NULL ON UPDATE CASCADE,
			reason TEXT DEFAULT '' NOT NULL,
			sent_at TIMESTAMPTZ NULL,
			CONSTRAINT constraint_campaign_recipients_on_reason CHECK (length(reason) <= 1000),
			UNIQUE (campaign_id, contact_id)
		)`,
		`CREATE INDEX IF NOT EXISTS index_campaign_recipients_on_status ON campaign_recipients (campaign_id, status, id)`,
		`CREATE INDEX IF NOT EXISTS index_campaign_recipients_on_message_id ON campaign_recipients (message_id)`,
	} {
		if _, err := db.Exec(q); err != nil {
			return err
		}
	}
	return nil
}
