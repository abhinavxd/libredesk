package user

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/crypto"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/totp"
	"github.com/jmoiron/sqlx"
	"github.com/volatiletech/null/v9"
)

// RecoveryCodeCount is how many recovery codes a user gets.
const RecoveryCodeCount = 10

// TwoFactorStatus is a user's two-factor state, without the secret.
type TwoFactorStatus struct {
	Enabled           bool      `json:"enabled"`
	EnabledAt         null.Time `json:"enabled_at"`
	RecoveryCodesLeft int       `json:"recovery_codes_left"`
}

// TwoFactorSetup is what a user needs to add the account to an authenticator app.
type TwoFactorSetup struct {
	Secret string `json:"secret"`
	URI    string `json:"uri"`
}

type twoFactorRow struct {
	Secret            string    `db:"secret"`
	EnabledAt         null.Time `db:"enabled_at"`
	LastUsedStep      int64     `db:"last_used_step"`
	RecoveryCodesLeft int       `db:"recovery_codes_left"`
}

// now is replaced in tests.
var now = time.Now

func (u *Manager) twoFactorRow(userID int) (twoFactorRow, bool, error) {
	var row twoFactorRow
	if err := u.q.GetTwoFactor.Get(&row, userID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return row, false, nil
		}
		u.lo.Error("error fetching two-factor settings", "user_id", userID, "error", err)
		return row, false, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	secret, err := crypto.Decrypt(row.Secret, u.encryptionKey)
	if err != nil {
		u.lo.Error("error decrypting two-factor secret", "user_id", userID, "error", err)
		return row, false, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	row.Secret = secret
	return row, true, nil
}

// GetTwoFactorStatus returns whether a user has two-factor enabled.
func (u *Manager) GetTwoFactorStatus(userID int) (TwoFactorStatus, error) {
	row, found, err := u.twoFactorRow(userID)
	if err != nil || !found {
		return TwoFactorStatus{}, err
	}
	return TwoFactorStatus{Enabled: row.EnabledAt.Valid, EnabledAt: row.EnabledAt, RecoveryCodesLeft: row.RecoveryCodesLeft}, nil
}

// TwoFactorEnabled reports whether a user must give a second factor to sign in.
func (u *Manager) TwoFactorEnabled(userID int) (bool, error) {
	st, err := u.GetTwoFactorStatus(userID)
	return st.Enabled, err
}

// BeginTwoFactorSetup creates a new secret for the user to scan. Two-factor is not enforced
// until EnableTwoFactor confirms a code from it.
func (u *Manager) BeginTwoFactorSetup(userID int, issuer, account string) (TwoFactorSetup, error) {
	secret, err := totp.NewSecret()
	if err != nil {
		u.lo.Error("error generating two-factor secret", "error", err)
		return TwoFactorSetup{}, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	enc, err := crypto.Encrypt(secret, u.encryptionKey)
	if err != nil {
		u.lo.Error("error encrypting two-factor secret", "error", err)
		return TwoFactorSetup{}, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	var id int
	if err := u.q.BeginTwoFactor.Get(&id, userID, enc); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return TwoFactorSetup{}, envelope.NewError(envelope.InputError, u.i18n.T("user.twoFactor.alreadyEnabled"), nil)
		}
		u.lo.Error("error saving two-factor secret", "user_id", userID, "error", err)
		return TwoFactorSetup{}, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return TwoFactorSetup{Secret: secret, URI: totp.URI(issuer, account, secret)}, nil
}

// EnableTwoFactor turns two-factor on once the user proves their app works, and returns the
// recovery codes, which are shown only this once.
func (u *Manager) EnableTwoFactor(userID int, code string) ([]string, error) {
	row, found, err := u.twoFactorRow(userID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, envelope.NewError(envelope.InputError, u.i18n.T("user.twoFactor.notSetUp"), nil)
	}
	if row.EnabledAt.Valid {
		return nil, envelope.NewError(envelope.InputError, u.i18n.T("user.twoFactor.alreadyEnabled"), nil)
	}
	step, ok := totp.Validate(row.Secret, code, now(), row.LastUsedStep)
	if !ok {
		return nil, envelope.NewError(envelope.InputError, u.i18n.T("user.twoFactor.invalidCode"), nil)
	}

	tx, err := u.db.Beginx()
	if err != nil {
		return nil, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	defer tx.Rollback()
	res, err := tx.Stmtx(u.q.EnableTwoFactor).Exec(userID, step)
	if err != nil {
		u.lo.Error("error enabling two-factor", "user_id", userID, "error", err)
		return nil, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, envelope.NewError(envelope.InputError, u.i18n.T("user.twoFactor.alreadyEnabled"), nil)
	}
	codes, err := u.replaceRecoveryCodes(tx, userID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	u.lo.Info("two-factor enabled", "user_id", userID)
	return codes, nil
}

// VerifyTwoFactor checks a code from the authenticator app, or a recovery code, which is then
// used up. Each app code works once.
func (u *Manager) VerifyTwoFactor(userID int, code string) error {
	invalid := envelope.NewError(envelope.InputError, u.i18n.T("user.twoFactor.invalidCode"), nil)
	row, found, err := u.twoFactorRow(userID)
	if err != nil {
		return err
	}
	if !found || !row.EnabledAt.Valid {
		return invalid
	}
	if totp.IsCode(code) {
		step, ok := totp.Validate(row.Secret, code, now(), row.LastUsedStep)
		if !ok {
			return invalid
		}
		var id int
		if err := u.q.UseTwoFactorStep.Get(&id, userID, step); err != nil {
			// Another request used this code first.
			if errors.Is(err, sql.ErrNoRows) {
				return invalid
			}
			u.lo.Error("error recording two-factor use", "user_id", userID, "error", err)
			return envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
		return nil
	}
	var id int
	if err := u.q.UseRecoveryCode.Get(&id, userID, hashRecoveryCode(code)); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return invalid
		}
		u.lo.Error("error using recovery code", "user_id", userID, "error", err)
		return envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	u.lo.Info("recovery code used", "user_id", userID)
	return nil
}

// RegenerateRecoveryCodes replaces a user's recovery codes after they prove they hold a
// second factor.
func (u *Manager) RegenerateRecoveryCodes(userID int, code string) ([]string, error) {
	if err := u.VerifyTwoFactor(userID, code); err != nil {
		return nil, err
	}
	tx, err := u.db.Beginx()
	if err != nil {
		return nil, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	defer tx.Rollback()
	codes, err := u.replaceRecoveryCodes(tx, userID)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return codes, nil
}

// DisableTwoFactor turns two-factor off for a user. Callers check the user's password and
// code, or that an admin is resetting it.
func (u *Manager) DisableTwoFactor(userID int) error {
	if _, err := u.q.DeleteTwoFactor.Exec(userID); err != nil {
		u.lo.Error("error disabling two-factor", "user_id", userID, "error", err)
		return envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if _, err := u.q.DeleteRecoveryCodes.Exec(userID); err != nil {
		u.lo.Error("error deleting recovery codes", "user_id", userID, "error", err)
		return envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	u.lo.Info("two-factor disabled", "user_id", userID)
	return nil
}

func (u *Manager) replaceRecoveryCodes(tx *sqlx.Tx, userID int) ([]string, error) {
	if _, err := tx.Stmtx(u.q.DeleteRecoveryCodes).Exec(userID); err != nil {
		u.lo.Error("error deleting recovery codes", "user_id", userID, "error", err)
		return nil, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	codes := make([]string, 0, RecoveryCodeCount)
	insert := tx.Stmtx(u.q.InsertRecoveryCode)
	for range RecoveryCodeCount {
		code, err := newRecoveryCode()
		if err != nil {
			return nil, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
		if _, err := insert.Exec(userID, hashRecoveryCode(code)); err != nil {
			u.lo.Error("error saving recovery code", "user_id", userID, "error", err)
			return nil, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
		codes = append(codes, code)
	}
	return codes, nil
}

// newRecoveryCode returns a code like "k7qm-3xpa-wd": 50 random bits, easy to type.
func newRecoveryCode() (string, error) {
	b := make([]byte, 7)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	s := strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(b))[:10]
	return s[:4] + "-" + s[4:8] + "-" + s[8:], nil
}

// hashRecoveryCode hashes a recovery code as typed, ignoring case, spaces and dashes.
func hashRecoveryCode(code string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(totp.Normalize(code))))
	return hex.EncodeToString(sum[:])
}
