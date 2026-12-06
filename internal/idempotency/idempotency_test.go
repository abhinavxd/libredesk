package idempotency

import (
	"context"
	"testing"

	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/zerodha/logf"
)

func TestKeyLifecycle(t *testing.T) {
	db := testutil.NewDB(t, "idempotency")
	lo := logf.New(logf.Opts{Level: logf.FatalLevel})
	s, err := New(db, &lo)
	if err != nil {
		t.Fatal(err)
	}
	var userID int
	if err := db.Get(&userID, `INSERT INTO users (type, email, first_name) VALUES ('agent', 'api@example.com', 'API') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	h1 := Hash("POST", "/api/v1/whatsapp/messages", []byte(`{"a":1}`))
	h2 := Hash("POST", "/api/v1/whatsapp/messages", []byte(`{"a":2}`))

	begin := func(key, hash string) (Outcome, Response) {
		t.Helper()
		o, r, err := s.Begin(userID, key, hash)
		if err != nil {
			t.Fatal(err)
		}
		return o, r
	}

	if o, _ := begin("k1", h1); o != Proceed {
		t.Fatalf("new key: got %v", o)
	}
	if o, _ := begin("k1", h1); o != InProgress {
		t.Fatalf("running key: got %v", o)
	}
	if o, _ := begin("k1", h2); o != Mismatch {
		t.Fatalf("other body: got %v", o)
	}
	if err := s.Complete(userID, "k1", Response{StatusCode: 200, ContentType: "application/json", Body: []byte(`{"ok":true}`)}); err != nil {
		t.Fatal(err)
	}
	o, r := begin("k1", h1)
	if o != Replay || r.StatusCode != 200 || string(r.Body) != `{"ok":true}` || r.ContentType != "application/json" {
		t.Fatalf("replay: got %v %+v", o, r)
	}

	// A failed request frees its key.
	if o, _ := begin("k2", h1); o != Proceed {
		t.Fatal("k2 not claimed")
	}
	if err := s.Release(userID, "k2"); err != nil {
		t.Fatal(err)
	}
	if o, _ := begin("k2", h2); o != Proceed {
		t.Fatalf("released key: got %v", o)
	}

	// Keys are per user.
	var other int
	if err := db.Get(&other, `INSERT INTO users (type, email, first_name) VALUES ('agent', 'other@example.com', 'O') RETURNING id`); err != nil {
		t.Fatal(err)
	}
	if o, _, err := s.Begin(other, "k1", h2); err != nil || o != Proceed {
		t.Fatalf("other user: got %v %v", o, err)
	}

	// A request that died mid-way stops holding its key.
	db.MustExec(`UPDATE api_idempotency_keys SET updated_at = NOW() - INTERVAL '10 minutes' WHERE idempotency_key = 'k2'`)
	if o, _ := begin("k2", h1); o != Proceed {
		t.Fatalf("stale key: got %v", o)
	}

	// Expired keys are deleted, and an expired completed key can be used again.
	db.MustExec(`UPDATE api_idempotency_keys SET created_at = NOW() - INTERVAL '25 hours' WHERE idempotency_key = 'k1' AND user_id = $1`, userID)
	if o, _ := begin("k1", h2); o != Proceed {
		t.Fatalf("expired key: got %v", o)
	}
	db.MustExec(`UPDATE api_idempotency_keys SET created_at = NOW() - INTERVAL '25 hours'`)
	n, err := s.DeleteExpired(context.Background())
	if err != nil || n != 3 {
		t.Fatalf("deleted %d, err %v", n, err)
	}
}
