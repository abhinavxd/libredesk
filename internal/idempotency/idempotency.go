// Package idempotency keeps the first response to an API request sent with an Idempotency-Key header,
// so a client that retries after a timeout gets that response back instead of sending a second message.
package idempotency

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"time"

	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/jmoiron/sqlx"
	"github.com/zerodha/logf"
)

//go:embed queries.sql
var efs embed.FS

const (
	// Retention is how long a key and its response are kept.
	Retention = 24 * time.Hour
	// StaleAfter is how long a request may hold a key before a retry may take it over.
	StaleAfter = 5 * time.Minute
	// MaxKeyLength is the longest key accepted.
	MaxKeyLength = 255
	// cleanupInterval is how often expired keys are deleted.
	cleanupInterval = time.Hour
)

// Outcome says what to do with a request that carries a key.
type Outcome int

const (
	// Proceed means the key is new: run the request, then Complete or Release the key.
	Proceed Outcome = iota
	// Replay means the request already ran: send the stored response.
	Replay
	// InProgress means the first request with this key is still running.
	InProgress
	// Mismatch means the key was used for a different request.
	Mismatch
)

// Response is a stored answer.
type Response struct {
	StatusCode  int
	ContentType string
	Body        []byte
}

// Store keeps idempotency keys in the database.
type Store struct {
	q  queries
	lo *logf.Logger
}

type queries struct {
	ClaimKey      *sqlx.Stmt `query:"claim-key"`
	GetKey        *sqlx.Stmt `query:"get-key"`
	CompleteKey   *sqlx.Stmt `query:"complete-key"`
	ReleaseKey    *sqlx.Stmt `query:"release-key"`
	DeleteExpired *sqlx.Stmt `query:"delete-expired"`
}

// New returns a Store.
func New(db *sqlx.DB, lo *logf.Logger) (*Store, error) {
	var q queries
	if err := dbutil.ScanSQLFile("queries.sql", &q, db, efs); err != nil {
		return nil, err
	}
	return &Store{q: q, lo: lo}, nil
}

// Hash fingerprints a request, so a key reused for a different one is caught.
func Hash(method, uri string, body []byte) string {
	h := sha256.New()
	h.Write([]byte(method))
	h.Write([]byte{0})
	h.Write([]byte(uri))
	h.Write([]byte{0})
	h.Write(body)
	return hex.EncodeToString(h.Sum(nil))
}

func interval(d time.Duration) string {
	return fmt.Sprintf("%d seconds", int(d.Seconds()))
}

// Begin claims the key for a request with the given hash, or says why the request must not run.
func (s *Store) Begin(userID int, key, hash string) (Outcome, Response, error) {
	var id int64
	err := s.q.ClaimKey.Get(&id, userID, key, hash, interval(StaleAfter), interval(Retention))
	if err == nil {
		return Proceed, Response{}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Proceed, Response{}, err
	}

	var row struct {
		RequestHash string        `db:"request_hash"`
		StatusCode  sql.NullInt64 `db:"status_code"`
		ContentType string        `db:"content_type"`
		Response    []byte        `db:"response"`
	}
	if err := s.q.GetKey.Get(&row, userID, key); err != nil {
		// Released between the two queries: the first request failed and a retry is running it again.
		if errors.Is(err, sql.ErrNoRows) {
			return InProgress, Response{}, nil
		}
		return Proceed, Response{}, err
	}
	if row.RequestHash != hash {
		return Mismatch, Response{}, nil
	}
	if !row.StatusCode.Valid {
		return InProgress, Response{}, nil
	}
	return Replay, Response{StatusCode: int(row.StatusCode.Int64), ContentType: row.ContentType, Body: row.Response}, nil
}

// Complete stores the response of a request that ran.
func (s *Store) Complete(userID int, key string, res Response) error {
	_, err := s.q.CompleteKey.Exec(userID, key, res.StatusCode, res.ContentType, res.Body)
	return err
}

// Release frees a key whose request failed, so a retry runs it again.
func (s *Store) Release(userID int, key string) error {
	_, err := s.q.ReleaseKey.Exec(userID, key)
	return err
}

// DeleteExpired removes keys past their retention.
func (s *Store) DeleteExpired(ctx context.Context) (int64, error) {
	res, err := s.q.DeleteExpired.ExecContext(ctx, interval(Retention))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// Run deletes expired keys until ctx is done.
func (s *Store) Run(ctx context.Context) {
	t := time.NewTicker(cleanupInterval)
	defer t.Stop()
	for {
		if n, err := s.DeleteExpired(ctx); err != nil {
			s.lo.Error("error deleting expired idempotency keys", "error", err)
		} else if n > 0 {
			s.lo.Info("deleted expired idempotency keys", "count", n)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
