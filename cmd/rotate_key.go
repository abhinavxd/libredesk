package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/abhinavxd/libredesk/internal/crypto"
	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/jmoiron/sqlx"
	"github.com/lib/pq"
)

// oldEncryptionKeyEnv holds the key being replaced. An environment variable keeps it out of the
// process list and the shell history.
const oldEncryptionKeyEnv = "LIBREDESK_OLD_ENCRYPTION_KEY"

// encryptedTables are the tables whose text and JSON columns can hold values encrypted with
// app.encryption_key. Every "enc:" value in them, at any depth of a JSON document, is rotated.
var encryptedTables = []string{
	"ai_assistant_webhooks",
	"ai_assistants",
	"ai_providers",
	"ai_tools",
	"context_links",
	"inboxes",
	"oidc",
	"settings",
	"user_two_factor",
	"webhooks",
}

// rotateEncryptionKey re-encrypts every stored secret with app.encryption_key, reading the
// previous key from LIBREDESK_OLD_ENCRYPTION_KEY. It runs in one transaction: if a value does not
// decrypt with either key, nothing is changed.
func rotateEncryptionKey(ctx context.Context, db *sqlx.DB) {
	oldKey := os.Getenv(oldEncryptionKeyEnv)
	newKey := ko.String("app.encryption_key")
	if len(oldKey) != 32 || len(newKey) != 32 {
		log.Fatalf("set the new 32 character key in app.encryption_key and the previous one in %s", oldEncryptionKeyEnv)
	}
	if oldKey == newKey {
		log.Fatalf("the new key in app.encryption_key is the same as %s", oldEncryptionKeyEnv)
	}

	var counts map[string]int
	err := dbutil.WithAdvisoryLock(ctx, db, dbutil.SchemaLockKey, func() error {
		var err error
		counts, err = reencryptAll(ctx, db, oldKey, newKey)
		return err
	})
	if err != nil {
		log.Fatalf("error rotating the encryption key, nothing was changed: %v", err)
	}
	total := 0
	for col, n := range counts {
		log.Printf("re-encrypted %d values in %s", n, col)
		total += n
	}
	log.Printf("encryption key rotated: %d values re-encrypted. Restart every instance with the new key.", total)
}

func reencryptAll(ctx context.Context, db *sqlx.DB, oldKey, newKey string) (map[string]int, error) {
	tx, err := db.BeginTxx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck // No-op after Commit.

	var cols []struct {
		Table  string `db:"table_name"`
		Column string `db:"column_name"`
		Type   string `db:"data_type"`
	}
	if err := tx.SelectContext(ctx, &cols, `
		SELECT table_name, column_name, data_type FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = ANY($1)
		AND data_type IN ('text', 'character varying', 'json', 'jsonb')
		ORDER BY table_name, ordinal_position`, pq.Array(encryptedTables)); err != nil {
		return nil, err
	}

	counts := map[string]int{}
	for _, c := range cols {
		n, err := reencryptColumn(ctx, tx, c.Table, c.Column, c.Type, oldKey, newKey)
		if err != nil {
			return nil, fmt.Errorf("%s.%s: %w", c.Table, c.Column, err)
		}
		if n > 0 {
			counts[c.Table+"."+c.Column] = n
		}
	}
	return counts, tx.Commit()
}

func reencryptColumn(ctx context.Context, tx *sqlx.Tx, table, column, typ, oldKey, newKey string) (int, error) {
	t, c := pq.QuoteIdentifier(table), pq.QuoteIdentifier(column)
	rows, err := tx.QueryxContext(ctx, fmt.Sprintf(`SELECT ctid::text, %s::text FROM %s WHERE %s::text LIKE '%%enc:%%' FOR UPDATE`, c, t, c))
	if err != nil {
		return 0, err
	}
	type change struct{ ctid, value string }
	var changes []change
	for rows.Next() {
		var ctid, value string
		if err := rows.Scan(&ctid, &value); err != nil {
			rows.Close()
			return 0, err
		}
		var (
			out     string
			changed bool
		)
		if typ == "json" || typ == "jsonb" {
			out, changed, err = reencryptJSON(value, oldKey, newKey)
		} else {
			out, changed, err = crypto.Reencrypt(value, oldKey, newKey)
		}
		if err != nil {
			rows.Close()
			return 0, fmt.Errorf("row %s: %w", ctid, err)
		}
		if changed {
			changes = append(changes, change{ctid, out})
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	for _, ch := range changes {
		if _, err := tx.ExecContext(ctx, fmt.Sprintf(`UPDATE %s SET %s = $1::%s WHERE ctid = $2::tid`, t, c, typ), ch.value, ch.ctid); err != nil {
			return 0, err
		}
	}
	return len(changes), nil
}

// reencryptJSON rewrites every encrypted string in a JSON document.
func reencryptJSON(doc, oldKey, newKey string) (string, bool, error) {
	var v any
	dec := json.NewDecoder(strings.NewReader(doc))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return doc, false, err
	}
	changed := false
	var walk func(any) (any, error)
	walk = func(node any) (any, error) {
		switch n := node.(type) {
		case string:
			out, ch, err := crypto.Reencrypt(n, oldKey, newKey)
			if err != nil {
				return nil, err
			}
			changed = changed || ch
			return out, nil
		case map[string]any:
			for k, val := range n {
				out, err := walk(val)
				if err != nil {
					return nil, fmt.Errorf("%s: %w", k, err)
				}
				n[k] = out
			}
			return n, nil
		case []any:
			for i, val := range n {
				out, err := walk(val)
				if err != nil {
					return nil, err
				}
				n[i] = out
			}
			return n, nil
		}
		return node, nil
	}
	out, err := walk(v)
	if err != nil {
		return doc, false, err
	}
	if !changed {
		return doc, false, nil
	}
	b, err := json.Marshal(out)
	if err != nil {
		return doc, false, err
	}
	return string(b), true, nil
}
