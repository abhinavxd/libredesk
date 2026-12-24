package migrations

import (
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

func V2_12_0_RC1(db *sqlx.DB, fs stuffbin.FileSystem, ko *koanf.Koanf) error {
	if _, err := db.Exec(`
		INSERT INTO settings ("key", value)
		VALUES
			('portal.enabled', 'false'::jsonb),
			('portal.inbox_id', '0'::jsonb),
			('portal.help_center_id', '0'::jsonb),
			('portal.tickets_from_article_only', 'false'::jsonb),
			('portal.form_id', '0'::jsonb),
			('portal.max_attachments', '5'::jsonb),
			('portal.max_attachment_size_mb', '0'::jsonb),
			('portal.status_in_progress', '""'::jsonb),
			('portal.status_awaiting_reply', '""'::jsonb),
			('portal.status_resolved', '""'::jsonb),
			('portal.reply_time_message', '""'::jsonb)
		ON CONFLICT ("key") DO NOTHING;
	`); err != nil {
		return err
	}

	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS portal_forms (
			id SERIAL PRIMARY KEY,
			created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			"name" TEXT NOT NULL,
			ask_subject BOOLEAN NOT NULL DEFAULT true,
			fields JSONB NOT NULL DEFAULT '[]'::jsonb,
			CONSTRAINT constraint_portal_forms_on_name CHECK (length("name") <= 140)
		);
	`); err != nil {
		return err
	}

	if _, err := db.Exec(`
		DELETE FROM settings WHERE "key" IN ('portal.login_url', 'portal.login_label');
	`); err != nil {
		return err
	}

	if _, err := db.Exec(`
		ALTER TABLE oidc
		ADD COLUMN IF NOT EXISTS enabled_for_portal BOOLEAN NOT NULL DEFAULT false;
	`); err != nil {
		return err
	}

	if _, err := db.Exec(`
		ALTER TABLE help_articles
		ADD COLUMN IF NOT EXISTS portal_form_id INTEGER NULL REFERENCES portal_forms(id) ON DELETE SET NULL;
	`); err != nil {
		return err
	}

	// Enable existing customer fields only on the first upgrade, preserving later permission changes.
	if _, err := db.Exec(`
		DO $$
		BEGIN
			IF NOT EXISTS (
				SELECT 1 FROM information_schema.columns
				WHERE table_schema = current_schema()
					AND table_name = 'custom_attribute_definitions'
					AND column_name = 'customer_writable'
			) THEN
				ALTER TABLE custom_attribute_definitions
				ADD COLUMN customer_writable BOOLEAN NOT NULL DEFAULT false;

				UPDATE custom_attribute_definitions AS attribute
				SET customer_writable = true
				WHERE attribute.applies_to IN ('contact', 'conversation')
					AND (
						EXISTS (
							SELECT 1 FROM portal_forms AS form,
								jsonb_array_elements(form.fields) AS field
							WHERE attribute.applies_to = 'conversation'
								AND field->>'target' = 'attribute'
								AND field->>'attribute_key' = attribute.key
						)
						OR EXISTS (
							SELECT 1 FROM inboxes AS inbox,
								jsonb_array_elements(
									jsonb_path_query_array(inbox.config, '$.prechat_form.fields[*]')
									|| jsonb_path_query_array(inbox.config, '$.prechat_form.visitors.fields[*]')
									|| jsonb_path_query_array(inbox.config, '$.prechat_form.users.fields[*]')
								) AS field
							WHERE inbox.channel = 'livechat'
								AND field->>'custom_attribute_id' = attribute.id::text
						)
					);
			END IF;
		END $$;
	`); err != nil {
		return err
	}
	return nil
}
