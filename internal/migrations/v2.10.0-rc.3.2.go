package migrations

import (
	"github.com/jmoiron/sqlx"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
)

// V2_10_0_RC3_2 adds the durable webhook delivery outbox and automatic retries of outgoing messages.
func V2_10_0_RC3_2(db *sqlx.DB, fs stuffbin.FileSystem, ko *koanf.Koanf) error {
	_, err := db.Exec(`
		DO $$
		BEGIN
			IF NOT EXISTS (SELECT 1 FROM pg_type WHERE typname = 'webhook_delivery_status') THEN
				CREATE TYPE webhook_delivery_status AS ENUM ('pending', 'delivered', 'failed', 'cancelled');
			END IF;
		END$$;

		CREATE TABLE IF NOT EXISTS webhook_deliveries (
			id BIGSERIAL PRIMARY KEY,
			created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			uuid UUID NOT NULL DEFAULT gen_random_uuid() UNIQUE,
			webhook_id INT NOT NULL REFERENCES webhooks(id) ON DELETE CASCADE ON UPDATE CASCADE,
			event TEXT NOT NULL,
			body TEXT NOT NULL,
			status webhook_delivery_status NOT NULL DEFAULT 'pending',
			attempts INT NOT NULL DEFAULT 0,
			next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
			locked_until TIMESTAMPTZ NULL,
			webhook_updated_at TIMESTAMPTZ NULL,
			last_status_code INT NULL,
			last_error TEXT NOT NULL DEFAULT '',
			last_response TEXT NOT NULL DEFAULT '',
			delivered_at TIMESTAMPTZ NULL,
			CONSTRAINT constraint_webhook_deliveries_on_event CHECK (length(event) <= 255)
		);
		CREATE INDEX IF NOT EXISTS index_webhook_deliveries_on_due ON webhook_deliveries (next_attempt_at) WHERE status = 'pending';
		CREATE INDEX IF NOT EXISTS index_webhook_deliveries_on_webhook_id_created_at ON webhook_deliveries (webhook_id, created_at DESC);
		CREATE INDEX IF NOT EXISTS index_webhook_deliveries_on_updated_at ON webhook_deliveries (updated_at) WHERE status <> 'pending';

		-- Adding columns with constant defaults does not rewrite the table.
		ALTER TABLE conversation_messages ADD COLUMN IF NOT EXISTS send_attempts INT NOT NULL DEFAULT 0;
		ALTER TABLE conversation_messages ADD COLUMN IF NOT EXISTS next_send_at TIMESTAMPTZ NULL;
	`)
	return err
}
