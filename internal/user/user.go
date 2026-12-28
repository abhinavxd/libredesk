// Package user managers all users in libredesk - agents and contacts.
package user

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"log"

	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/envelope"
	rmodels "github.com/abhinavxd/libredesk/internal/role/models"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	"github.com/abhinavxd/libredesk/internal/user/models"
	wmodels "github.com/abhinavxd/libredesk/internal/webhook/models"
	"github.com/jmoiron/sqlx"
	"github.com/knadh/go-i18n"
	"github.com/lib/pq"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
	"golang.org/x/crypto/bcrypt"
)

var (
	//go:embed queries.sql
	efs embed.FS

	minPassword     = 10
	maxPassword     = 72
	maxListPageSize = 500

	maxListColumns     = 50
	minListColumnWidth = 60
	maxListColumnWidth = 1000

	// A bcrypt hash of discarded random bytes, compared on unknown emails so they take as long as known ones.
	unknownUserPasswordHash = []byte("$2a$10$IU4sED0xqZXehjVwLMs4YeXbcDKF31t59TrcPmwiy8Ln.kzO8bpQq")

	// undoSendSecondsOptions mirrors the choices on the account preferences page.
	undoSendSecondsOptions = []int{0, 5, 10, 15, 20}

	// ErrPasswordTooLong is returned when the password passed to
	// GenerateFromPassword is too long (i.e. > 72 bytes).
	ErrPasswordTooLong = errors.New("password length exceeds 72 bytes")

	PasswordHint = fmt.Sprintf("Password must be %d-%d characters long should contain at least one uppercase letter, one lowercase letter, one number, and one special character.", minPassword, maxPassword)
)

const (
	lastActiveFlushDebounce = 30 * time.Second
	agentCacheTTL           = 10 * time.Minute
)

// Manager handles user-related operations.
type Manager struct {
	lo           *logf.Logger
	i18n         *i18n.I18n
	q            queries
	db           *sqlx.DB
	webhookStore webhookStore
	agentCache   map[int]cachedAgent
	agentCacheMu sync.RWMutex

	lastActiveFlushAt   map[int]time.Time
	lastActiveFlushAtMu sync.Mutex
}

type cachedAgent struct {
	user      models.User
	expiresAt time.Time
}

type webhookStore interface {
	HasSubscribers(event wmodels.WebhookEvent) bool
	TriggerEvent(event wmodels.WebhookEvent, data any)
}

// Opts contains options for initializing the Manager. Contact events are not sent when Webhook is nil.
type Opts struct {
	DB      *sqlx.DB
	Lo      *logf.Logger
	Webhook webhookStore
}

// queries contains prepared SQL queries.
type queries struct {
	GetUser                          *sqlx.Stmt `query:"get-user"`
	GetNotes                         *sqlx.Stmt `query:"get-notes"`
	GetNote                          *sqlx.Stmt `query:"get-note"`
	GetUserIDsByRole                 *sqlx.Stmt `query:"get-user-ids-by-role"`
	GetUserByExternalID              *sqlx.Stmt `query:"get-user-by-external-id"`
	GetUsersCompact                  string     `query:"get-users-compact"`
	GetUsersPageBase                 string     `query:"get-users-page-base"`
	GetAgentsCompact                 *sqlx.Stmt `query:"get-agents-compact"`
	GetAgentsCompactByIDs            *sqlx.Stmt `query:"get-agents-compact-by-ids"`
	UpdateContact                    *sqlx.Stmt `query:"update-contact"`
	UpdateContactBasicInfo           *sqlx.Stmt `query:"update-contact-basic-info"`
	UpdateAgent                      *sqlx.Stmt `query:"update-agent"`
	UpdateCustomAttributes           *sqlx.Stmt `query:"update-custom-attributes"`
	UpsertCustomAttributes           *sqlx.Stmt `query:"upsert-custom-attributes"`
	MergeCustomAttributes            *sqlx.Stmt `query:"merge-custom-attributes"`
	RemoveCustomAttribute            *sqlx.Stmt `query:"remove-custom-attribute"`
	UpdateAvatar                     *sqlx.Stmt `query:"update-avatar"`
	UpdatePreferences                *sqlx.Stmt `query:"update-preferences"`
	UpdateAvailability               *sqlx.Stmt `query:"update-availability"`
	UpdateLastActiveAt               *sqlx.Stmt `query:"update-last-active-at"`
	UpdateWidgetLastActiveAt         *sqlx.Stmt `query:"update-widget-last-active-at"`
	UpdateInactiveOffline            *sqlx.Stmt `query:"update-inactive-offline"`
	SetAgentOffline                  *sqlx.Stmt `query:"set-agent-offline"`
	GetAvailabilityStatus            *sqlx.Stmt `query:"get-availability-status"`
	UpdateLastLoginAt                *sqlx.Stmt `query:"update-last-login-at"`
	SoftDeleteAgent                  *sqlx.Stmt `query:"soft-delete-agent"`
	SetUserPassword                  *sqlx.Stmt `query:"set-user-password"`
	SetResetPasswordToken            *sqlx.Stmt `query:"set-reset-password-token"`
	SetPassword                      *sqlx.Stmt `query:"set-password"`
	DeleteNote                       *sqlx.Stmt `query:"delete-note"`
	InsertAgent                      *sqlx.Stmt `query:"insert-agent"`
	InsertContactWithExtID           *sqlx.Stmt `query:"insert-contact-with-external-id"`
	InsertContactNoExtID             *sqlx.Stmt `query:"insert-contact-without-external-id"`
	InsertContactIfAbsent            *sqlx.Stmt `query:"insert-contact-if-absent"`
	InsertContact                    *sqlx.Stmt `query:"insert-contact"`
	GetContactByEmail                *sqlx.Stmt `query:"get-contact-by-email"`
	GetContactByEmailWithoutExtID    *sqlx.Stmt `query:"get-contact-by-email-without-ext-id"`
	IsEmailBlocked                   *sqlx.Stmt `query:"is-email-blocked"`
	SetExternalUserID                *sqlx.Stmt `query:"set-external-user-id"`
	SetContactPhoneIfMissing         *sqlx.Stmt `query:"set-contact-phone-if-missing"`
	UpdateChannelUsername            *sqlx.Stmt `query:"update-channel-username"`
	UpdateContactNameIfDefault       *sqlx.Stmt `query:"update-contact-name-if-default"`
	GetContactIDByChannelIdentity    *sqlx.Stmt `query:"get-contact-id-by-channel-identity"`
	GetChannelIdentitiesByContact    *sqlx.Stmt `query:"get-channel-identities-by-contact"`
	FindContactsByChannelIdentities  *sqlx.Stmt `query:"find-contacts-by-channel-identities"`
	GetChannelRecipient              *sqlx.Stmt `query:"get-channel-recipient"`
	FindContactsForIdentityChange    *sqlx.Stmt `query:"find-contacts-for-identity-change"`
	ResolveHistoricalSender          *sqlx.Stmt `query:"resolve-historical-sender"`
	LinkChannelReceipt               *sqlx.Stmt `query:"link-channel-receipt"`
	RegisterChannelAccount           *sqlx.Stmt `query:"register-channel-account"`
	ActivateChannelIdentity          *sqlx.Stmt `query:"activate-channel-identity"`
	RetireWhatsAppPhoneNumbers       *sqlx.Stmt `query:"retire-whatsapp-phone-numbers"`
	RetireChannelIdentity            *sqlx.Stmt `query:"retire-channel-identity"`
	UpsertContactWithChannelIdentity *sqlx.Stmt `query:"upsert-contact-with-channel-identity"`
	DeleteOrphanedContact            *sqlx.Stmt `query:"delete-orphaned-contact"`
	InsertNote                       *sqlx.Stmt `query:"insert-note"`
	InsertVisitor                    *sqlx.Stmt `query:"insert-visitor"`
	GetVisitorByEmail                *sqlx.Stmt `query:"get-visitor-by-email"`
	UpdateVisitorEmail               *sqlx.Stmt `query:"update-visitor-email"`
	UpgradeVisitorToContact          *sqlx.Stmt `query:"upgrade-visitor-to-contact"`
	ToggleEnable                     *sqlx.Stmt `query:"toggle-enable"`

	// API key queries
	GetUserByAPIKey      *sqlx.Stmt `query:"get-user-by-api-key"`
	SetAPIKey            *sqlx.Stmt `query:"set-api-key"`
	RevokeAPIKey         *sqlx.Stmt `query:"revoke-api-key"`
	UpdateAPISecretHash  *sqlx.Stmt `query:"update-api-secret-hash"`
	UpdateAPIKeyLastUsed *sqlx.Stmt `query:"update-api-key-last-used"`

	MergeVisitorToContact *sqlx.Stmt `query:"merge-visitor-to-contact"`
	DeleteContact         *sqlx.Stmt `query:"delete-contact"`
	ExportContactData     *sqlx.Stmt `query:"export-contact-data"`
}

// New creates and returns a new instance of the Manager.
func New(i18n *i18n.I18n, opts Opts) (*Manager, error) {
	var q queries
	if err := dbutil.ScanSQLFile("queries.sql", &q, opts.DB, efs); err != nil {
		return nil, fmt.Errorf("error scanning SQL file: %w", err)
	}
	return &Manager{
		webhookStore:      opts.Webhook,
		q:                 q,
		lo:                opts.Lo,
		i18n:              i18n,
		db:                opts.DB,
		agentCache:        make(map[int]cachedAgent),
		lastActiveFlushAt: make(map[int]time.Time),
	}, nil
}

// VerifyPassword authenticates an user by email and password, returning the user if successful.
func (u *Manager) VerifyPassword(email string, password []byte) (models.User, error) {
	var user models.User
	if err := u.q.GetUser.Get(&user, 0, email, pq.Array([]string{models.UserTypeAgent})); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			// Without this compare a fast rejection would show which emails have an agent account.
			_ = bcrypt.CompareHashAndPassword(unknownUserPasswordHash, password)
			u.lo.Warn("password login rejected: invalid credentials")
			return user, envelope.NewError(envelope.InputError, u.i18n.T("user.invalidEmailPassword"), nil)
		}
		u.lo.Error("error fetching user from db", "error", err)
		return user, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if err := u.verifyPassword(password, user.Password.String); err != nil {
		if errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
			u.lo.Warn("password login rejected: invalid credentials", "user_id", user.ID)
		}
		return user, envelope.NewError(envelope.InputError, u.i18n.T("user.invalidEmailPassword"), nil)
	}
	return user, nil
}

// GetAllUsers returns a list of all users.
func (u *Manager) GetAllUsers(page, pageSize int, userTypes []string, order, orderBy string, filtersJSON, location string) ([]models.UserCompact, error) {
	query, qArgs, err := u.makeUserListQuery(page, pageSize, userTypes, order, orderBy, filtersJSON, location)
	if err != nil {
		u.lo.Error("error creating user list query", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	// Start a read-only txn.
	tx, err := u.db.BeginTxx(context.Background(), &sql.TxOptions{
		ReadOnly: true,
	})
	if err != nil {
		u.lo.Error("error starting read-only transaction", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	defer tx.Rollback()

	// Execute query
	var users = make([]models.UserCompact, 0)
	if err := tx.Select(&users, query, qArgs...); err != nil {
		u.lo.Error("error fetching users", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	return users, nil
}

// Get retrieves an user by ID or email or type. At least one of ID or email must be provided.
func (u *Manager) Get(id int, email string, userType []string) (models.User, error) {
	if id == 0 && email == "" {
		return models.User{}, envelope.NewError(envelope.InputError, u.i18n.T("validation.invalidUser"), nil)
	}

	var user models.User
	if err := u.q.GetUser.Get(&user, id, email, pq.Array(userType)); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return user, envelope.NewError(envelope.NotFoundError, u.i18n.T("validation.notFoundUser"), nil)
		}
		u.lo.Error("error fetching user from db", "error", err)
		return user, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return user, nil
}

// GetContactOrVisitor retrieves a user by ID or email that is either a contact or visitor.
func (u *Manager) GetContactOrVisitor(id int, email string) (models.User, error) {
	return u.Get(id, email, []string{models.UserTypeContact, models.UserTypeVisitor})
}

func (u *Manager) GetSystemUser() (models.User, error) {
	return u.Get(0, models.SystemUserEmail, []string{models.UserTypeAgent})
}

// GetContactByExternalID retrieves a contact by external user ID.
func (u *Manager) GetContactByExternalID(externalUserID string) (models.User, error) {
	var user models.User
	if err := u.q.GetUserByExternalID.Get(&user, externalUserID); err != nil {
		if err == sql.ErrNoRows {
			return user, envelope.NewError(envelope.NotFoundError, u.i18n.T("validation.notFoundUser"), nil)
		}
		u.lo.Error("error fetching user by external ID", "external_user_id", externalUserID, "error", err)
		return user, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return user, nil
}

// GetContactByEmail retrieves a contact by email address regardless of external_user_id.
func (u *Manager) GetContactByEmail(email string) (models.User, error) {
	var user models.User
	if err := u.q.GetContactByEmail.Get(&user, email); err != nil {
		if err == sql.ErrNoRows {
			return user, envelope.NewError(envelope.NotFoundError, u.i18n.T("validation.notFoundUser"), nil)
		}
		u.lo.Error("error fetching contact by email", "email", email, "error", err)
		return user, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return user, nil
}

// GetContactByEmailWithoutExtID retrieves a contact by email that has no external_user_id set.
func (u *Manager) GetContactByEmailWithoutExtID(email string) (models.User, error) {
	var user models.User
	if err := u.q.GetContactByEmailWithoutExtID.Get(&user, email); err != nil {
		if err == sql.ErrNoRows {
			return user, envelope.NewError(envelope.NotFoundError, u.i18n.T("validation.notFoundUser"), nil)
		}
		u.lo.Error("error fetching contact by email without ext_id", "email", email, "error", err)
		return user, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return user, nil
}

// IsEmailBlocked checks if any contact or visitor with the given email is blocked.
func (u *Manager) IsEmailBlocked(email string) (bool, error) {
	var blocked bool
	if err := u.q.IsEmailBlocked.Get(&blocked, email); err != nil {
		u.lo.Error("error checking if email is blocked", "email", email, "error", err)
		return false, fmt.Errorf("checking if email is blocked: %w", err)
	}
	return blocked, nil
}

// GetVisitorByEmail retrieves a visitor by email address.
func (u *Manager) GetVisitorByEmail(email string) (models.User, error) {
	var user models.User
	if err := u.q.GetVisitorByEmail.Get(&user, email); err != nil {
		if err == sql.ErrNoRows {
			return user, envelope.NewError(envelope.NotFoundError, u.i18n.T("validation.notFoundUser"), nil)
		}
		u.lo.Error("error fetching visitor by email", "email", email, "error", err)
		return user, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return user, nil
}

// UpdateVisitorEmail rejects changes if the visitor became a contact during an assistant run.
func (u *Manager) UpdateVisitorEmail(id int, email string) error {
	var changed bool
	if err := u.q.UpdateVisitorEmail.Get(&changed, id, email); err != nil {
		return err
	}
	if changed {
		u.SendContactWebhook(wmodels.EventContactUpdated, id)
	}
	return nil
}

// UpgradeVisitorToContact reports whether the visitor still matched the reply address and was upgraded.
func (u *Manager) UpgradeVisitorToContact(visitorID int, email string) (bool, error) {
	res, err := u.q.UpgradeVisitorToContact.Exec(visitorID, email)
	if err != nil {
		u.lo.Error("error upgrading visitor to contact", "visitor_id", visitorID, "error", err)
		return false, fmt.Errorf("upgrading visitor to contact: %w", err)
	}
	rows, err := res.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("upgrading visitor to contact: %w", err)
	}
	if rows > 0 {
		u.SendContactWebhook(wmodels.EventContactUpdated, visitorID)
	}
	return rows > 0, nil
}

// SetExternalUserID sets the external_user_id on an existing contact, reporting whether a row was updated.
func (u *Manager) SetExternalUserID(id int, externalUserID string) (bool, error) {
	found, err := u.updateContactRow(wmodels.EventContactUpdated, u.q.SetExternalUserID, id, externalUserID)
	if err != nil {
		u.lo.Error("error setting external user ID", "id", id, "external_user_id", externalUserID, "error", err)
		return false, fmt.Errorf("setting external user ID: %w", err)
	}
	return found, nil
}

// UpdateAvatar updates the user avatar.
func (u *Manager) UpdateAvatar(id int, path string) error {
	if _, err := u.updateContactRow(wmodels.EventContactUpdated, u.q.UpdateAvatar, id, null.NewString(path, path != "")); err != nil {
		u.lo.Error("error updating user avatar", "error", err)
		return envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return nil
}

// UpdateLastLoginAt updates the last login timestamp of an user.
func (u *Manager) UpdateLastLoginAt(id int) error {
	if _, err := u.q.UpdateLastLoginAt.Exec(id); err != nil {
		u.lo.Error("error updating user last login at", "error", err)
		return envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return nil
}

// SetResetPasswordToken sets a reset password token for an user and returns the token.
func (u *Manager) SetResetPasswordToken(id int) (string, error) {
	token, err := stringutil.RandomAlphanumeric(32)
	if err != nil {
		u.lo.Error("error generating reset password token", "error", err)
		return "", envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if _, err := u.q.SetResetPasswordToken.Exec(id, token); err != nil {
		u.lo.Error("error setting reset password token", "error", err)
		return "", envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return token, nil
}

// ResetPassword sets a password for a given user's reset password token and returns the saved user ID and email.
func (u *Manager) ResetPassword(token, password string) (models.User, error) {
	if !IsStrongPassword(password) {
		return models.User{}, envelope.NewError(envelope.InputError, "Password is not strong enough, "+PasswordHint, nil)
	}
	passwordHash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		u.lo.Error("error generating bcrypt password", "error", err)
		return models.User{}, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	var agent models.User
	if err := u.q.SetPassword.Get(&agent, passwordHash, token); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return models.User{}, envelope.NewError(envelope.InputError, u.i18n.T("user.resetPasswordTokenExpired"), nil)
		}
		u.lo.Error("error setting new password", "error", err)
		return models.User{}, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return agent, nil
}

// UpdatePreferences saves the preferences set in update and returns all of the agent's preferences.
func (u *Manager) UpdatePreferences(id int, update models.PreferencesUpdate) (models.Preferences, error) {
	var preferences models.Preferences
	if update.UndoSendSeconds != nil && !slices.Contains(undoSendSecondsOptions, *update.UndoSendSeconds) {
		return preferences, envelope.NewError(envelope.InputError, u.i18n.T("validation.invalidValue"), nil)
	}
	if update.ConversationList != nil && !validListDisplay(*update.ConversationList) {
		return preferences, envelope.NewError(envelope.InputError, u.i18n.T("validation.invalidValue"), nil)
	}
	updateJSON, err := json.Marshal(update)
	if err != nil {
		u.lo.Error("error marshalling user preferences", "user_id", id, "error", err)
		return preferences, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if err := u.q.UpdatePreferences.Get(&preferences, id, updateJSON); err != nil {
		u.lo.Error("error updating user preferences", "user_id", id, "error", err)
		return preferences, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	u.InvalidateAgentCache(id)
	return preferences, nil
}

// UpdateAvailability updates the availability status of an user.
func (u *Manager) UpdateAvailability(id int, status string) error {
	if _, err := u.q.UpdateAvailability.Exec(id, status); err != nil {
		u.lo.Error("error updating user availability", "error", err)
		return envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return nil
}

// UpdateLastActive updates last_active_at and returns true if the user flipped from offline to online.
func (u *Manager) UpdateLastActive(id int) (wasOffline bool, err error) {
	agent, cachedOK := u.GetAgentFromCache(id)
	alreadyOnline := cachedOK && agent.AvailabilityStatus == models.Online

	// Already online and within the debounce window - nothing to do.
	if alreadyOnline && !u.reserveFlush(id) {
		return false, nil
	}

	if err := u.q.UpdateLastActiveAt.Get(&wasOffline, id); err != nil {
		u.lo.Error("error updating user last active at", "error", err)
		return false, fmt.Errorf("updating user last active at: %w", err)
	}

	if wasOffline {
		u.InvalidateAgentCache(id)
	}
	return wasOffline, nil
}

// UpdateWidgetLastActive returns sql.ErrNoRows if the socket no longer matches an enabled visitor or contact.
func (u *Manager) UpdateWidgetLastActive(id int, externalUserID string) (wasOffline bool, err error) {
	err = u.q.UpdateWidgetLastActiveAt.Get(&wasOffline, id, externalUserID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		u.lo.Error("error updating widget user activity", "user_id", id, "error", err)
	}
	return wasOffline, err
}

// IsOffline returns true if the user's availability status is offline.
func (u *Manager) IsOffline(id int) bool {
	var status string
	if err := u.q.GetAvailabilityStatus.Get(&status, id); err != nil {
		return true
	}
	return status == "offline"
}

// SaveCustomAttributes sets or merges custom attributes for a user.
// If replace is true, existing attributes are overwritten. Otherwise, attributes are merged.
func (u *Manager) SaveCustomAttributes(id int, customAttributes map[string]any, replace bool) error {
	jsonb, err := json.Marshal(customAttributes)
	if err != nil {
		u.lo.Error("error marshalling custom attributes", "error", err)
		return envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	stmt := u.q.UpsertCustomAttributes
	if replace {
		stmt = u.q.UpdateCustomAttributes
	}
	if _, err := u.updateContactRow(wmodels.EventContactAttributesChanged, stmt, id, jsonb); err != nil {
		u.lo.Error("error saving custom attributes", "error", err)
		return envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return nil
}

// MergeCustomAttributes merges the given attributes into the saved ones and removes those sent as nil.
func (u *Manager) MergeCustomAttributes(id int, customAttributes map[string]any) error {
	jsonb, err := json.Marshal(customAttributes)
	if err != nil {
		u.lo.Error("error marshalling custom attributes", "error", err)
		return envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if _, err := u.updateContactRow(wmodels.EventContactAttributesChanged, u.q.MergeCustomAttributes, id, jsonb); err != nil {
		u.lo.Error("error merging custom attributes", "error", err)
		return envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return nil
}

func (u *Manager) RemoveCustomAttribute(id int, key string) error {
	if _, err := u.updateContactRow(wmodels.EventContactAttributesChanged, u.q.RemoveCustomAttribute, id, key); err != nil {
		u.lo.Error("error removing custom attribute", "error", err)
		return envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return nil
}

// ToggleEnabled reports whether the user changed state.
func (u *Manager) ToggleEnabled(id int, typ string, enabled bool) (bool, error) {
	res, err := u.q.ToggleEnable.Exec(id, typ, enabled)
	if err != nil {
		u.lo.Error("error toggling user enabled status", "error", err)
		return false, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	rows, _ := res.RowsAffected()
	if rows > 0 {
		u.SendContactWebhook(wmodels.EventContactBlocked, id)
	}
	return rows > 0, nil
}

// GenerateAPIKey generates a new API key and secret for a user
func (u *Manager) GenerateAPIKey(userID int) (string, string, error) {
	// Generate API key (32 characters)
	apiKey, err := stringutil.RandomAlphanumeric(32)
	if err != nil {
		u.lo.Error("error generating API key", "error", err, "user_id", userID)
		return "", "", envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	// Generate API secret (64 characters)
	apiSecret, err := stringutil.RandomAlphanumeric(64)
	if err != nil {
		u.lo.Error("error generating API secret", "error", err, "user_id", userID)
		return "", "", envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	// Update user with API key.
	if _, err := u.q.SetAPIKey.Exec(userID, apiKey, hashAPISecret(apiSecret)); err != nil {
		u.lo.Error("error saving API key", "error", err, "user_id", userID)
		return "", "", envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	return apiKey, apiSecret, nil
}

// ValidateAPIKey validates API key and secret and returns the user
func (u *Manager) ValidateAPIKey(apiKey, apiSecret string) (models.User, error) {
	var user models.User

	// Find user by API key.
	if err := u.q.GetUserByAPIKey.Get(&user, apiKey); err != nil {
		if err == sql.ErrNoRows {
			return user, envelope.NewError(envelope.UnauthorizedError, u.i18n.T("validation.invalidCredential"), nil)
		}
		u.lo.Error("error looking up API key user", "error", err)
		return user, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	// Verify API secret.
	storedHash := user.APISecret.String
	if strings.HasPrefix(storedHash, "$2") {
		if err := bcrypt.CompareHashAndPassword([]byte(storedHash), []byte(apiSecret)); err != nil {
			return user, envelope.NewError(envelope.UnauthorizedError, u.i18n.T("validation.invalidCredential"), nil)
		}
		// Matching on storedHash keeps a rotation that landed meanwhile from being overwritten.
		if _, err := u.q.UpdateAPISecretHash.Exec(user.ID, storedHash, hashAPISecret(apiSecret)); err != nil {
			u.lo.Error("failed to upgrade API secret hash", "error", err, "user_id", user.ID)
		}
	} else if subtle.ConstantTimeCompare([]byte(storedHash), []byte(hashAPISecret(apiSecret))) != 1 {
		return user, envelope.NewError(envelope.UnauthorizedError, u.i18n.T("validation.invalidCredential"), nil)
	}

	// Update last used timestamp.
	if _, err := u.q.UpdateAPIKeyLastUsed.Exec(user.ID); err != nil {
		u.lo.Error("failed to update API key last used timestamp", "error", err, "user_id", user.ID)
	}

	return user, nil
}

// RevokeAPIKey reports whether an existing API key was revoked.
func (u *Manager) RevokeAPIKey(userID int) (bool, error) {
	res, err := u.q.RevokeAPIKey.Exec(userID)
	if err != nil {
		u.lo.Error("error revoking API key", "error", err, "user_id", userID)
		return false, envelope.NewError(envelope.GeneralError, u.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	rows, _ := res.RowsAffected()
	return rows > 0, nil
}

// MergeVisitorToContact reports whether an active visitor was merged into the contact.
func (u *Manager) MergeVisitorToContact(visitorID, contactID int) (bool, error) {
	// The merge deletes the visitor, so its details are read first.
	var (
		visitor    models.User
		visitorErr error
		notify     = u.hasSubscribers(wmodels.EventContactDeleted)
	)
	if notify {
		visitor, visitorErr = u.GetVisitor(visitorID)
	}
	var merged bool
	if err := u.q.MergeVisitorToContact.Get(&merged, visitorID, contactID); err != nil {
		return false, fmt.Errorf("merging visitor to contact: %w", err)
	}
	if merged && notify && visitorErr == nil {
		u.sendContactDeletedWebhook(visitor, contactID)
	}
	return merged, nil
}

// SendContactWebhook sends the stored contact with the event, and does nothing for agents and AI assistants.
func (u *Manager) SendContactWebhook(event wmodels.WebhookEvent, id int) {
	if !u.hasSubscribers(event) {
		return
	}
	contact, err := u.GetContactOrVisitor(id, "" /** email **/)
	if err != nil {
		return
	}
	payload := map[string]any{"contact_id": id, "contact": contact}
	switch event {
	case wmodels.EventContactBlocked:
		payload["blocked"] = !contact.Enabled
	case wmodels.EventContactAttributesChanged:
		payload["custom_attributes"] = contact.CustomAttributes
	}
	u.webhookStore.TriggerEvent(event, payload)
}

func (u *Manager) GetUserIDsByRole(roleID int) ([]int, error) {
	var ids []int
	if err := u.q.GetUserIDsByRole.Select(&ids, roleID); err != nil {
		u.lo.Error("error fetching user ids by role", "role_id", roleID, "error", err)
		return nil, err
	}
	return ids, nil
}

// ChangeSystemUserPassword sets a newly prompted password for the System user and removes its two-factor authentication.
func ChangeSystemUserPassword(ctx context.Context, db *sqlx.DB) (int, error) {
	// Prompt for password and get hashed password
	hashedPassword, err := promptAndHashPassword(ctx)
	if err != nil {
		return 0, err
	}

	// Update system user's password in the database.
	id, err := updateSystemUserPassword(db, hashedPassword)
	if err != nil {
		return 0, fmt.Errorf("error updating system user password: %v", err)
	}
	return id, nil
}

// CreateSystemUser creates a system user with the provided password or a random one.
func CreateSystemUser(ctx context.Context, password string, db *sqlx.DB) error {
	var err error

	// Set random password if not provided.
	if password == "" {
		password, err = stringutil.RandomAlphanumeric(32)
		if err != nil {
			return fmt.Errorf("failed to generate system used password: %v", err)
		}
	} else {
		log.Print("using provided password for system user")
	}

	hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("failed to hash system user password: %v", err)
	}

	_, err = db.Exec(`
		WITH sys_user AS (
			INSERT INTO users (email, type, first_name, last_name, password)
			VALUES ($1, $2, $3, $4, $5)
			RETURNING id
		)
		INSERT INTO user_roles (user_id, role_id)
		SELECT sys_user.id, roles.id 
		FROM sys_user, roles 
		WHERE roles.name = $6`,
		models.SystemUserEmail, models.UserTypeAgent, "System", "", hashedPassword, rmodels.RoleAdmin)
	if err != nil {
		return fmt.Errorf("failed to create system user: %v", err)
	}
	log.Print("system user created successfully. Use command 'libredesk --set-system-user-password' to set the password and login with email 'System'.")
	return nil
}

// IsStrongPassword checks if the password meets the required strength for system user.
func IsStrongPassword(password string) bool {
	if len(password) < minPassword || len(password) > maxPassword {
		return false
	}
	hasUppercase := regexp.MustCompile(`[A-Z]`).MatchString(password)
	hasLowercase := regexp.MustCompile(`[a-z]`).MatchString(password)
	hasNumber := regexp.MustCompile(`[0-9]`).MatchString(password)
	// Matches special characters
	hasSpecial := regexp.MustCompile(`[\W_]`).MatchString(password)
	return hasUppercase && hasLowercase && hasNumber && hasSpecial
}

// promptAndHashPassword handles password input and validation, and returns the hashed password.
func promptAndHashPassword(ctx context.Context) ([]byte, error) {
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
			fmt.Printf("Please set System user password (%s): ", PasswordHint)
			buffer := make([]byte, 256)
			n, err := os.Stdin.Read(buffer)
			if err != nil {
				return nil, fmt.Errorf("error reading input: %v", err)
			}
			password := strings.TrimSpace(string(buffer[:n]))
			if IsStrongPassword(password) {
				// Hash the password using bcrypt.
				hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
				if err != nil {
					return nil, fmt.Errorf("failed to hash password: %v", err)
				}
				return hashedPassword, nil
			}
			fmt.Println("Password does not meet the strength requirements.")
		}
	}
}

// updateSystemUserPassword updates the password of the system user in the database.
// updateSystemUserPassword sets the System user's password and removes its authenticator, so an operator with server access can always recover the account.
func updateSystemUserPassword(db *sqlx.DB, hashedPassword []byte) (int, error) {
	var id int
	err := db.Get(&id, `
		WITH sys AS (
			UPDATE users SET password = $1 WHERE email = $2 RETURNING id
		), cleared AS (
			DELETE FROM user_two_factor WHERE user_id IN (SELECT id FROM sys)
		)
		SELECT id FROM sys`, hashedPassword, models.SystemUserEmail)
	if err != nil {
		return 0, fmt.Errorf("failed to update system user password: %v", err)
	}
	return id, nil
}

// makeUserListQuery generates a query to fetch users based on the provided filters.
func (u *Manager) makeUserListQuery(page, pageSize int, userTypes []string, order, orderBy, filtersJSON, location string) (string, []any, error) {
	pageBase := fmt.Sprintf(u.q.GetUsersPageBase, cmp.Or(orderBy, "NULL"))
	return dbutil.BuildCountedPaginatedQuery(u.q.GetUsersCompact, pageBase, []any{pq.Array(userTypes)}, dbutil.PaginationOptions{
		Order:    order,
		OrderBy:  orderBy,
		Page:     page,
		PageSize: pageSize,
		Location: location,
	}, filtersJSON, dbutil.AllowedFields{
		"users": {"email", "phone_number", "created_at", "updated_at"},
	}, dbutil.FieldRenderers{
		"users": {"full_name": {Render: renderUserFullNameFilter}},
	})
}

// verifyPassword compares the provided password with the stored password hash.
func (u *Manager) verifyPassword(pwd []byte, pwdHash string) error {
	if err := bcrypt.CompareHashAndPassword([]byte(pwdHash), pwd); err != nil {
		if !errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
			u.lo.Error("error verifying password", "error", err)
		}
		return fmt.Errorf("error verifying password: %w", err)
	}
	return nil
}

// generatePassword generates a random password and returns its bcrypt hash.
func (u *Manager) generatePassword() ([]byte, error) {
	password, _ := stringutil.RandomAlphanumeric(70)
	bytes, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		u.lo.Error("error generating bcrypt password", "error", err)
		return nil, fmt.Errorf("generating bcrypt password: %w", err)
	}
	return bytes, nil
}

// reserveFlush atomically claims the flush slot, returning false if still inside the debounce window.
func (u *Manager) reserveFlush(id int) bool {
	u.lastActiveFlushAtMu.Lock()
	defer u.lastActiveFlushAtMu.Unlock()
	if last, ok := u.lastActiveFlushAt[id]; ok && time.Since(last) < lastActiveFlushDebounce {
		return false
	}
	// Stamp timestamp.
	u.lastActiveFlushAt[id] = time.Now()
	return true
}

// hashAPISecret returns the hex SHA-256 of an API secret (a 64 char random token, so no work factor needed).
func hashAPISecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

func renderUserFullNameFilter(operator, value string, paramIndex int) (string, []any, error) {
	switch operator {
	case "contains", "ilike":
		query := fmt.Sprintf("(users.first_name || ' ' || COALESCE(users.last_name, '')) ILIKE $%d ESCAPE '\\'", paramIndex)
		return query, []any{dbutil.ContainsPattern(value)}, nil
	default:
		return "", nil, fmt.Errorf("invalid operator for full name: %s", operator)
	}
}

// updateContactRow sends the event if the update changed any value, and reports whether the row exists.
func (u *Manager) updateContactRow(event wmodels.WebhookEvent, stmt *sqlx.Stmt, id int, args ...any) (bool, error) {
	var changed bool
	if err := stmt.Get(&changed, append([]any{id}, args...)...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}
	if changed {
		u.SendContactWebhook(event, id)
	}
	return true, nil
}

// hasSubscribers reports whether a webhook wants the event, and is false when no webhook store is set.
func (u *Manager) hasSubscribers(event wmodels.WebhookEvent) bool {
	return u.webhookStore != nil && u.webhookStore.HasSubscribers(event)
}

// sendContactDeletedWebhook takes the details read before the delete. mergedIntoID is 0 unless the visitor was merged into a contact.
func (u *Manager) sendContactDeletedWebhook(contact models.User, mergedIntoID int) {
	u.webhookStore.TriggerEvent(wmodels.EventContactDeleted, map[string]any{
		"contact_id":     contact.ID,
		"merged_into_id": null.NewInt(mergedIntoID, mergedIntoID > 0),
		"contact":        contact,
	})
}

// validListDisplay accepts known layouts and unique columns, empty values keep the saved setting.
func validListDisplay(d models.ConversationListDisplay) bool {
	if !slices.Contains([]string{"", "cards", "table"}, d.Layout) {
		return false
	}
	if !slices.Contains([]string{"", "default", "compact", "simple", "details_below", "custom"}, d.CardStyle) {
		return false
	}
	if d.Card != nil && !validListCard(*d.Card) {
		return false
	}
	if !slices.Contains([]string{"", "beside", "full"}, d.OpenChat) {
		return false
	}
	if len(d.Columns) > maxListColumns {
		return false
	}
	seen := make(map[string]bool, len(d.Columns))
	for _, column := range d.Columns {
		if column.Key == "" || seen[column.Key] {
			return false
		}
		if column.Width != 0 && (column.Width < minListColumnWidth || column.Width > maxListColumnWidth) {
			return false
		}
		seen[column.Key] = true
	}
	return true
}

// validListCard accepts a known picture and fields that appear once on the card.
func validListCard(card models.ListCard) bool {
	if !slices.Contains([]string{"photo", "channel", "none"}, card.Picture) {
		return false
	}
	// The frontend reads both lists without checking for null.
	if card.Top == nil || card.Bottom == nil {
		return false
	}
	keys := slices.Concat(card.Top, card.Bottom)
	if len(keys) > maxListColumns || slices.Contains(keys, "") {
		return false
	}
	slices.Sort(keys)
	return len(slices.Compact(keys)) == len(card.Top)+len(card.Bottom)
}
