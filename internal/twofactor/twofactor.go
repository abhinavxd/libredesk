package twofactor

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"image/png"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/crypto"
	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/jmoiron/sqlx"
	"github.com/knadh/go-i18n"
	"github.com/lib/pq"
	"github.com/pquerna/otp"
	"github.com/pquerna/otp/hotp"
	"github.com/pquerna/otp/totp"
	"github.com/zerodha/logf"
)

const (
	maxAttempts       = 5
	lockDuration      = 5 * time.Minute
	maxLockDuration   = time.Hour
	recoveryCodeCount = 10
)

// Changes to an enrollment that need a valid code first.
const (
	opConfirmSetup operation = iota
	opLogin
	opDisable
	opRegenerate
)

//go:embed queries.sql
var efs embed.FS

type operation int

type Manager struct {
	db   *sqlx.DB
	q    queries
	key  string
	i18n *i18n.I18n
	lo   *logf.Logger
}

type queries struct {
	GetStatus        *sqlx.Stmt `query:"get-status"`
	BeginSetup       *sqlx.Stmt `query:"begin-setup"`
	LockEnrollment   *sqlx.Stmt `query:"lock-enrollment"`
	SaveEnrollment   *sqlx.Stmt `query:"save-enrollment"`
	DeleteEnrollment *sqlx.Stmt `query:"delete-enrollment"`
	GetAgentsWithout *sqlx.Stmt `query:"get-agents-without-two-factor"`
}

type Status struct {
	Enabled                bool `json:"enabled" db:"enabled"`
	RecoveryCodesRemaining int  `json:"recovery_codes_remaining" db:"recovery_codes_remaining"`
}

type Setup struct {
	Secret string `json:"secret"`
	QRCode string `json:"qr_code"`
}

type enrollment struct {
	Secret         string         `db:"secret"`
	Enabled        bool           `db:"enabled"`
	LastStep       int64          `db:"last_step"`
	RecoveryHashes pq.StringArray `db:"recovery_hashes"`
	FailedAttempts int            `db:"failed_attempts"`
	LockedUntil    sql.NullTime   `db:"locked_until"`
}

func New(db *sqlx.DB, key string, translations *i18n.I18n, lo *logf.Logger) (*Manager, error) {
	var q queries
	if err := dbutil.ScanSQLFile("queries.sql", &q, db, efs); err != nil {
		return nil, err
	}
	return &Manager{db: db, q: q, key: key, i18n: translations, lo: lo}, nil
}

func (m *Manager) Status(userID int) (Status, error) {
	var status Status
	if err := m.q.GetStatus.Get(&status, userID); err != nil {
		return status, m.dbError(err)
	}
	return status, nil
}

// BeginSetup stores a new authenticator secret that stays inactive until ConfirmSetup accepts its first code.
func (m *Manager) BeginSetup(userID int, account string) (Setup, error) {
	key, err := totp.Generate(totp.GenerateOpts{Issuer: "libredesk", AccountName: account})
	if err != nil {
		return Setup{}, m.dbError(err)
	}
	encrypted, err := crypto.Encrypt(key.Secret(), m.key)
	if err != nil {
		return Setup{}, m.dbError(err)
	}
	img, err := key.Image(256 /** width **/, 256 /** height **/)
	if err != nil {
		return Setup{}, m.dbError(err)
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return Setup{}, m.dbError(err)
	}
	result, err := m.q.BeginSetup.Exec(userID, encrypted)
	if err != nil {
		return Setup{}, m.dbError(err)
	}
	// The query skips an enabled enrollment, so a password alone cannot replace an active authenticator.
	if count, _ := result.RowsAffected(); count == 0 {
		return Setup{}, m.inputError("twoFactor.alreadyEnabled")
	}
	return Setup{Secret: key.Secret(), QRCode: "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())}, nil
}

// ConfirmSetup enables a started setup and returns the recovery codes.
func (m *Manager) ConfirmSetup(userID int, code string) ([]string, error) {
	return m.verifyAndUpdate(userID, code, opConfirmSetup)
}

func (m *Manager) VerifyLogin(userID int, code string) error {
	_, err := m.verifyAndUpdate(userID, code, opLogin)
	return err
}

func (m *Manager) Disable(userID int, code string) error {
	_, err := m.verifyAndUpdate(userID, code, opDisable)
	return err
}

func (m *Manager) RegenerateRecoveryCodes(userID int, code string) ([]string, error) {
	return m.verifyAndUpdate(userID, code, opRegenerate)
}

// Reset removes the user's authenticator and recovery codes without a code, for admins handling a lost device.
func (m *Manager) Reset(userID int) error {
	if _, err := m.q.DeleteEnrollment.Exec(userID); err != nil {
		return m.dbError(err)
	}
	return nil
}

// AgentIDsWithoutTwoFactor returns enabled agents who have not finished two-factor setup.
func (m *Manager) AgentIDsWithoutTwoFactor() ([]int, error) {
	var ids []int
	if err := m.q.GetAgentsWithout.Select(&ids); err != nil {
		return nil, m.dbError(err)
	}
	return ids, nil
}

// verifyAndUpdate checks the code and applies op while holding the enrollment row lock, so parallel requests cannot reuse a code or skip the attempt count.
func (m *Manager) verifyAndUpdate(userID int, code string, op operation) ([]string, error) {
	tx, err := m.db.Beginx()
	if err != nil {
		return nil, m.dbError(err)
	}
	defer tx.Rollback()

	var state enrollment
	if err := tx.Stmtx(m.q.LockEnrollment).Get(&state, userID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, m.inputError("twoFactor.notEnabled")
		}
		return nil, m.dbError(err)
	}

	now := time.Now()
	if state.LockedUntil.Valid && now.Before(state.LockedUntil.Time) {
		return nil, m.tooManyAttempts(state.LockedUntil.Time.Sub(now))
	}
	// An expired lock keeps the attempt count, so the next wrong code locks again for longer. Only a valid code clears it.
	if state.LockedUntil.Valid {
		state.LockedUntil = sql.NullTime{}
	}

	if op == opConfirmSetup && state.Enabled {
		return nil, m.inputError("twoFactor.alreadyEnabled")
	}
	if op != opConfirmSetup && !state.Enabled {
		return nil, m.inputError("twoFactor.notEnabled")
	}

	valid, err := m.verifyCode(&state, strings.TrimSpace(code), now)
	if err != nil {
		return nil, err
	}
	if !valid {
		state.FailedAttempts++
		locked := state.FailedAttempts >= maxAttempts
		wait := lockFor(state.FailedAttempts)
		if locked {
			state.LockedUntil = sql.NullTime{Time: now.Add(wait), Valid: true}
		}
		// A rejected code commits too, otherwise the attempt count would roll back.
		if err := m.saveAndCommit(tx, userID, state); err != nil {
			return nil, err
		}
		if locked {
			return nil, m.tooManyAttempts(wait)
		}
		return nil, m.inputError("twoFactor.invalidCode")
	}
	state.FailedAttempts = 0

	if op == opDisable {
		if _, err := tx.Stmtx(m.q.DeleteEnrollment).Exec(userID); err != nil {
			return nil, m.dbError(err)
		}
		if err := tx.Commit(); err != nil {
			return nil, m.dbError(err)
		}
		return nil, nil
	}

	var codes []string
	if op == opConfirmSetup || op == opRegenerate {
		codes, state.RecoveryHashes = newRecoveryCodes()
		state.Enabled = true
	}
	if err := m.saveAndCommit(tx, userID, state); err != nil {
		return nil, err
	}
	return codes, nil
}

// saveAndCommit writes the enrollment and commits the transaction that holds its row lock.
func (m *Manager) saveAndCommit(tx *sqlx.Tx, userID int, state enrollment) error {
	if _, err := tx.Stmtx(m.q.SaveEnrollment).Exec(userID, state.Enabled, state.LastStep, state.RecoveryHashes, state.FailedAttempts, state.LockedUntil); err != nil {
		return m.dbError(err)
	}
	if err := tx.Commit(); err != nil {
		return m.dbError(err)
	}
	return nil
}

// verifyCode treats a six-character code as an authenticator code and anything else as a recovery code, which works without the secret's encryption key.
func (m *Manager) verifyCode(state *enrollment, code string, now time.Time) (bool, error) {
	if len(code) != otp.DigitsSix.Length() {
		index := slices.Index(state.RecoveryHashes, recoveryHash(code))
		if index < 0 {
			return false, nil
		}
		state.RecoveryHashes = slices.Delete(state.RecoveryHashes, index, index+1)
		return true, nil
	}

	secret, err := crypto.Decrypt(state.Secret, m.key)
	if err != nil {
		return false, m.dbError(err)
	}
	step, valid := matchStep(secret, code, now, state.LastStep)
	if valid {
		state.LastStep = step
	}
	return valid, nil
}

func (m *Manager) inputError(key string) error {
	return envelope.NewError(envelope.InputError, m.i18n.T(key), nil)
}

// tooManyAttempts tells the agent how many minutes are left, rounded up.
func (m *Manager) tooManyAttempts(wait time.Duration) error {
	minutes := int(math.Ceil(wait.Minutes()))
	return envelope.NewError(envelope.RateLimitError, m.i18n.Ts("twoFactor.tooManyAttempts", "minutes", strconv.Itoa(minutes)), nil)
}

func (m *Manager) dbError(err error) error {
	m.lo.Error("two-factor operation failed", "error", err)
	return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
}

// lockFor returns 5 minutes at the limit and doubles for every wrong code after it, up to 1 hour.
func lockFor(failedAttempts int) time.Duration {
	wait := lockDuration
	for range failedAttempts - maxAttempts {
		wait *= 2
		if wait >= maxLockDuration {
			return maxLockDuration
		}
	}
	return wait
}

// matchStep returns the 30-second step the code belongs to, trying the current step and one on each side, and rejects steps at or before lastStep so a code works once.
func matchStep(secret, code string, now time.Time, lastStep int64) (int64, bool) {
	step := now.Unix() / 30
	for _, candidate := range []int64{step, step - 1, step + 1} {
		if candidate <= lastStep {
			continue
		}
		valid, err := hotp.ValidateCustom(code, uint64(candidate), secret, hotp.ValidateOpts{Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
		if err == nil && valid {
			return candidate, true
		}
	}
	return 0, false
}

// newRecoveryCodes returns ten random codes for the user and the hashes that get stored.
func newRecoveryCodes() ([]string, pq.StringArray) {
	codes := make([]string, recoveryCodeCount)
	hashes := make(pq.StringArray, recoveryCodeCount)
	for i := range recoveryCodeCount {
		raw := make([]byte, 16)
		rand.Read(raw)
		text := hex.EncodeToString(raw)
		codes[i] = fmt.Sprintf("%s-%s-%s-%s", text[:8], text[8:16], text[16:24], text[24:])
		hashes[i] = recoveryHash(codes[i])
	}
	return codes, hashes
}

// recoveryHash ignores case, dashes and surrounding spaces so a retyped code still matches.
func recoveryHash(code string) string {
	code = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
	sum := sha256.Sum256([]byte(code))
	return hex.EncodeToString(sum[:])
}
