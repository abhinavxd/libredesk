package main

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/abhinavxd/libredesk/internal/crypto"
	"github.com/abhinavxd/libredesk/internal/testutil"
)

func TestReencryptAllRotatesEverySecret(t *testing.T) {
	db := testutil.NewDB(t, "rotate_key")
	ctx := context.Background()
	oldKey := "0123456789abcdef0123456789abcdef"
	newKey := "fedcba9876543210fedcba9876543210"
	enc := func(s string) string {
		v, err := crypto.Encrypt(s, oldKey)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}

	cfg, _ := json.Marshal(map[string]any{
		"imap": []any{map[string]any{"host": "imap.example.com", "password": enc("imap-pass"), "port": 993}},
		"smtp": []any{map[string]any{"password": enc("smtp-pass"), "max_conns": 10}},
	})
	var inboxID int
	if err := db.Get(&inboxID, `INSERT INTO inboxes (name, channel, config, secret) VALUES ('Soporte', 'email', $1, $2) RETURNING id`, string(cfg), enc("inbox-secret")); err != nil {
		t.Fatal(err)
	}
	var userID int
	if err := db.Get(&userID, `INSERT INTO users (type, email, first_name) VALUES ('agent', 'ana@example.com', 'Ana') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	db.MustExec(`INSERT INTO user_two_factor (user_id, secret) VALUES ($1, $2)`, userID, enc("totp-secret"))
	before := countValues(t, db)

	counts, err := reencryptAll(ctx, db, oldKey, newKey)
	if err != nil {
		t.Fatal(err)
	}
	if counts["inboxes.config"] != 1 || counts["inboxes.secret"] != 1 || counts["user_two_factor.secret"] != 1 {
		t.Fatalf("counts %v", counts)
	}

	var secret, totp, config string
	if err := db.QueryRow(`SELECT i.secret, t.secret, i.config::text FROM inboxes i, user_two_factor t WHERE i.id = $1 AND t.user_id = $2`, inboxID, userID).Scan(&secret, &totp, &config); err != nil {
		t.Fatal(err)
	}
	for want, got := range map[string]string{"inbox-secret": secret, "totp-secret": totp} {
		if plain, err := crypto.Decrypt(got, newKey); err != nil || plain != want {
			t.Fatalf("%s: %q %v", want, plain, err)
		}
	}
	var doc struct {
		IMAP []struct {
			Host     string `json:"host"`
			Password string `json:"password"`
			Port     int    `json:"port"`
		} `json:"imap"`
		SMTP []struct {
			Password string `json:"password"`
			MaxConns int    `json:"max_conns"`
		} `json:"smtp"`
	}
	if err := json.Unmarshal([]byte(config), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.IMAP[0].Host != "imap.example.com" || doc.IMAP[0].Port != 993 || doc.SMTP[0].MaxConns != 10 {
		t.Fatalf("other config fields changed: %s", config)
	}
	if plain, _ := crypto.Decrypt(doc.SMTP[0].Password, newKey); plain != "smtp-pass" {
		t.Fatalf("smtp password %q", plain)
	}
	if after := countValues(t, db); after != before {
		t.Fatalf("row counts changed: %d -> %d", before, after)
	}

	// A second run finds nothing left to do.
	if counts, err := reencryptAll(ctx, db, oldKey, newKey); err != nil || len(counts) != 0 {
		t.Fatalf("second run: %v %v", counts, err)
	}

	// A value under an unknown key aborts the whole rotation.
	third, _ := crypto.Encrypt("x", "abcdefabcdefabcdefabcdefabcdefab")
	db.MustExec(`INSERT INTO oidc (name, provider_url, client_id, client_secret, provider) VALUES ('sso', 'https://sso.example.com', $1, $2, 'custom')`, enc("cid"), third)
	if _, err := reencryptAll(ctx, db, oldKey, newKey); err == nil {
		t.Fatal("rotation succeeded with an undecryptable value")
	}
	var cid string
	if err := db.Get(&cid, `SELECT client_id FROM oidc WHERE name = 'sso'`); err != nil {
		t.Fatal(err)
	}
	if plain, err := crypto.Decrypt(cid, oldKey); err != nil || plain != "cid" {
		t.Fatal("a failed rotation changed a value")
	}
}

func countValues(t *testing.T, db interface {
	Get(dest any, query string, args ...any) error
}) int {
	t.Helper()
	var n int
	if err := db.Get(&n, `SELECT (SELECT COUNT(*) FROM inboxes) + (SELECT COUNT(*) FROM user_two_factor)`); err != nil {
		t.Fatal(err)
	}
	return n
}
