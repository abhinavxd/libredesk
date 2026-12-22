// Package inbox provides functionality to manage inboxes in the system.
package inbox

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/abhinavxd/libredesk/internal/conversation/models"
	"github.com/abhinavxd/libredesk/internal/crypto"
	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/envelope"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/jmoiron/sqlx"
	"github.com/knadh/go-i18n"
	"github.com/lib/pq"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

const (
	ChannelEmail    = "email"
	ChannelLiveChat = "livechat"
	ChannelWhatsApp = "whatsapp"
)

var (
	// Embedded filesystem
	//go:embed queries.sql
	efs embed.FS

	// ErrInboxNotFound is returned when an inbox is not found.
	ErrInboxNotFound = errors.New("inbox not found")

	ErrOAuthConfigChanged = errors.New("inbox authentication changed; discard stale OAuth tokens")
)

type initFn func(imodels.Inbox, MessageStore, UserStore) (Inbox, error)

// Closer provides a function for closing an inbox.
type Closer interface {
	Close() error
}

// Identifier provides a method for obtaining a unique identifier for the inbox.
type Identifier interface {
	Identifier() int
}

// MessageHandler defines methods for handling message operations.
type MessageHandler interface {
	Receive(context.Context) error
	Send(models.OutboundMessage) error
}

// Inbox combines the operations of an inbox including its lifecycle, identification, and message handling.
type Inbox interface {
	Closer
	Identifier
	MessageHandler
	Name() string
	FromAddress() string
	FromNameTemplate() string
	ReplyToAddress() string
	Channel() string
}

// EmailInbox exposes the addresses an email inbox owns and alias send verification.
type EmailInbox interface {
	Inbox
	PrimaryAddress() string
	StartAliasVerification(string, string) error
}

// ClientCounter is an optional interface for inboxes that track active client connections.
type ClientCounter interface {
	ConnectedClients() int
}

// MessageStore defines methods for storing and processing messages.
type MessageStore interface {
	MessageExists(string) (bool, error)
	EnqueueIncoming(models.IncomingMessage) error
}

// UserStore defines methods for fetching user information.
type UserStore interface {
	GetChannelRecipientContext(ctx context.Context, contactID int, channel, accountID string) (string, error)
	GetAgent(id int, email string) (umodels.User, error)
	IsEmailBlocked(email string) (bool, error)
}

// UpdateResult holds the inbox read under the row lock and the version saved by the same transaction.
type UpdateResult struct {
	Before imodels.Inbox
	After  imodels.Inbox
}

type aliasVerificationState struct {
	Email      string     `db:"email"`
	Status     string     `db:"verification_status"`
	VerifiedAt *time.Time `db:"verified_at"`
}

// Opts contains the options for initializing the inbox manager.
type Opts struct {
	QueueSize   int
	Concurrency int
}

// receiverState tracks a *single*s inbox receiver goroutine.
type receiverState struct {
	cancel context.CancelFunc
	done   chan struct{} // closed when the goroutine exits
}

type Manager struct {
	mu            sync.RWMutex
	queries       queries
	inboxes       map[int]Inbox
	lo            *logf.Logger
	i18n          *i18n.I18n
	receivers     map[int]receiverState
	msgStore      MessageStore
	usrStore      UserStore
	wg            sync.WaitGroup
	encryptionKey string
	db            *sqlx.DB
}

// Prepared queries.
type queries struct {
	GetInbox               *sqlx.Stmt `query:"get-inbox"`
	GetInboxByUUID         *sqlx.Stmt `query:"get-inbox-by-uuid"`
	GetActive              *sqlx.Stmt `query:"get-active-inboxes"`
	GetAll                 *sqlx.Stmt `query:"get-all-inboxes"`
	Update                 *sqlx.Stmt `query:"update"`
	Toggle                 *sqlx.Stmt `query:"toggle"`
	SoftDelete             *sqlx.Stmt `query:"soft-delete"`
	InsertInbox            *sqlx.Stmt `query:"insert-inbox"`
	UpdateConfig           *sqlx.Stmt `query:"update-config"`
	LockInbox              *sqlx.Stmt `query:"lock-inbox"`
	ResetAliasVerification *sqlx.Stmt `query:"reset-alias-verification"`
	DeleteAddresses        *sqlx.Stmt `query:"delete-inbox-email-addresses"`
	InsertAddress          *sqlx.Stmt `query:"insert-inbox-email-address"`

	GetAliasVerificationStates   *sqlx.Stmt `query:"get-alias-verification-states"`
	StartAliasVerification       *sqlx.Stmt `query:"start-alias-verification"`
	FailAliasVerification        *sqlx.Stmt `query:"fail-alias-verification"`
	CompleteAliasVerification    *sqlx.Stmt `query:"complete-alias-verification"`
	FailAliasVerificationByToken *sqlx.Stmt `query:"fail-alias-verification-by-token"`
	ExpireAliasVerifications     *sqlx.Stmt `query:"expire-alias-verifications"`
}

// New returns a new inbox manager.
func New(lo *logf.Logger, db *sqlx.DB, i18n *i18n.I18n, encryptionKey string) (*Manager, error) {
	var q queries
	if err := dbutil.ScanSQLFile("queries.sql", &q, db, efs); err != nil {
		return nil, err
	}

	m := &Manager{
		lo:            lo,
		inboxes:       make(map[int]Inbox),
		receivers:     make(map[int]receiverState),
		queries:       q,
		i18n:          i18n,
		encryptionKey: encryptionKey,
		db:            db,
	}
	return m, nil
}

// SetMessageStore sets the message store for the manager.
func (m *Manager) SetMessageStore(store MessageStore) {
	m.msgStore = store
}

// SetUserStore sets the user store for the manager.
func (m *Manager) SetUserStore(store UserStore) {
	m.usrStore = store
}

// Register registers the inbox with the manager.
func (m *Manager) Register(i Inbox) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.inboxes[i.Identifier()] = i
}

// Get retrieves the initialized inbox instance with the specified ID from memory.
func (m *Manager) Get(id int) (Inbox, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	i, ok := m.inboxes[id]
	if !ok {
		return nil, ErrInboxNotFound
	}
	return i, nil
}

// GetDBRecord returns the inbox record from the DB by numeric ID or UUID.
// If the identifier contains a dash, it's treated as a UUID; otherwise as a numeric ID.
func (m *Manager) GetDBRecord(identifier any) (imodels.Inbox, error) {
	var inbox imodels.Inbox

	// If it's a string with dashes, look up by UUID; otherwise by numeric ID.
	str := fmt.Sprintf("%v", identifier)
	if strings.Contains(str, "-") {
		if err := m.queries.GetInboxByUUID.Get(&inbox, str); err != nil {
			if err == sql.ErrNoRows {
				return inbox, envelope.NewError(envelope.InputError, m.i18n.T("validation.notFoundInbox"), nil)
			}
			m.lo.Error("error fetching inbox", "error", err)
			return inbox, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
	} else {
		id, err := strconv.Atoi(str)
		if err != nil {
			return inbox, envelope.NewError(envelope.InputError, m.i18n.T("validation.notFoundInbox"), nil)
		}
		if err := m.queries.GetInbox.Get(&inbox, id); err != nil {
			if err == sql.ErrNoRows {
				return inbox, envelope.NewError(envelope.InputError, m.i18n.T("validation.notFoundInbox"), nil)
			}
			m.lo.Error("error fetching inbox", "error", err)
			return inbox, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
	}

	return m.decryptRecord(inbox)
}

func (m *Manager) decryptRecord(inbox imodels.Inbox) (imodels.Inbox, error) {
	decryptedConfig, err := m.decryptInboxConfig(inbox.Config)
	if err != nil {
		m.lo.Error("error decrypting inbox config", "id", inbox.ID, "error", err)
		return imodels.Inbox{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	inbox.Config = decryptedConfig

	m.decryptInboxSecret(&inbox)

	return inbox, nil
}

// GetAll returns all inboxes from the DB.
func (m *Manager) GetAll() ([]imodels.Inbox, error) {
	var inboxes = make([]imodels.Inbox, 0)
	if err := m.queries.GetAll.Select(&inboxes); err != nil {
		m.lo.Error("error fetching inboxes", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	// Decrypt sensitive fields in each inbox config
	for i := range inboxes {
		decryptedConfig, err := m.decryptInboxConfig(inboxes[i].Config)
		if err != nil {
			m.lo.Error("error decrypting inbox config", "id", inboxes[i].ID, "error", err)
			return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
		inboxes[i].Config = decryptedConfig

		// Decrypt secret field
		m.decryptInboxSecret(&inboxes[i])
	}

	return inboxes, nil
}

// Create creates an inbox in the DB.
func (m *Manager) Create(inbox imodels.Inbox) (imodels.Inbox, error) {
	var primary string
	if inbox.Channel == ChannelEmail {
		var err error
		if primary, inbox.Aliases, err = m.normalizeEmailAddresses(inbox.From, inbox.Aliases); err != nil {
			return imodels.Inbox{}, err
		}
		for i := range inbox.Aliases {
			inbox.Aliases[i].VerificationStatus = imodels.AliasVerificationNotVerified
			inbox.Aliases[i].VerifiedAt = nil
		}
	}
	if inbox.Channel == ChannelLiveChat {
		secret := inbox.Secret.String
		if secret == "" {
			generated, err := stringutil.RandomAlphanumeric(32)
			if err != nil {
				return imodels.Inbox{}, fmt.Errorf("generating inbox secret: %w", err)
			}
			secret = generated
		}
		encryptedSecret, err := crypto.Encrypt(secret, m.encryptionKey)
		if err != nil {
			return imodels.Inbox{}, fmt.Errorf("encrypting inbox secret: %w", err)
		}
		inbox.Secret = null.StringFrom(encryptedSecret)
	}

	// Encrypt sensitive fields before saving
	encryptedConfig, err := m.encryptInboxConfig(inbox.Config)
	if err != nil {
		m.lo.Error("error encrypting inbox config", "error", err)
		return imodels.Inbox{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	tx, err := m.db.Beginx()
	if err != nil {
		return imodels.Inbox{}, m.persistenceError("starting inbox creation", err)
	}
	defer func() { _ = tx.Rollback() }()

	var createdInbox imodels.Inbox
	if err := tx.Stmtx(m.queries.InsertInbox).Get(&createdInbox, inbox.Channel, encryptedConfig, inbox.Name, inbox.From, inbox.Enabled, inbox.CSATEnabled, inbox.PromptTagsOnReply, inbox.ReopenWindowHours, inbox.Secret, inbox.LinkedEmailInboxID, inbox.FromNameTemplate); err != nil {
		return imodels.Inbox{}, m.persistenceError("creating inbox", err)
	}
	if inbox.Channel == ChannelEmail {
		if err := m.insertEmailAddresses(tx, createdInbox.ID, primary, inbox.Aliases); err != nil {
			return imodels.Inbox{}, err
		}
		createdInbox.Aliases = inbox.Aliases
	}
	if err := tx.Commit(); err != nil {
		return imodels.Inbox{}, m.persistenceError("committing inbox creation", err)
	}

	// Decrypt before returning
	decryptedConfig, err := m.decryptInboxConfig(createdInbox.Config)
	if err != nil {
		m.lo.Error("error decrypting inbox config after creation", "error", err)
	} else {
		createdInbox.Config = decryptedConfig
	}

	// Decrypt secret field
	m.decryptInboxSecret(&createdInbox)

	return createdInbox, nil
}

// InitInboxes initializes and registers active inboxes with the manager.
func (m *Manager) InitInboxes(initFn initFn) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	inboxRecords, err := m.getActive()
	if err != nil {
		m.lo.Error("error fetching active inboxes", "error", err)
		return fmt.Errorf("fetching active inboxes: %v", err)
	}

	for _, inboxRecord := range inboxRecords {
		inbox, err := initFn(inboxRecord, m.msgStore, m.usrStore)
		if err != nil {
			m.lo.Error("error initializing inbox",
				"name", inboxRecord.Name,
				"channel", inboxRecord.Channel,
				"error", err)
			continue
		}
		m.inboxes[inbox.Identifier()] = inbox
	}
	return nil
}

// ReloadInbox reloads a single inbox by ID. It stops the old receiver,
// fetches the current state from DB, and re-initializes if active.
func (m *Manager) ReloadInbox(ctx context.Context, id int, initFn initFn) error {
	// Stop old receiver and close old inbox.
	m.stopInbox(id)

	// Fetch current inbox state from DB.
	record, err := m.GetDBRecord(id)
	if err != nil {
		// Not found (e.g. deleted) - already removed above.
		return nil
	}

	// Only re-init if enabled.
	if !record.Enabled {
		return nil
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	inbox, err := initFn(record, m.msgStore, m.usrStore)
	if err != nil {
		return fmt.Errorf("initializing inbox %s: %w", record.Name, err)
	}
	m.inboxes[inbox.Identifier()] = inbox
	m.startReceiver(ctx, inbox)
	return nil
}

// Update returns the decrypted inbox versions before and after a successful save.
func (m *Manager) Update(id int, inbox imodels.Inbox) (UpdateResult, error) {
	tx, err := m.db.Beginx()
	if err != nil {
		return UpdateResult{}, m.persistenceError("starting inbox update", err)
	}
	defer func() { _ = tx.Rollback() }()
	var lockedID int
	if err := tx.Stmtx(m.queries.LockInbox).Get(&lockedID, id); err != nil {
		return UpdateResult{}, m.persistenceError("locking inbox", err)
	}
	var current imodels.Inbox
	if err := tx.Stmtx(m.queries.GetInbox).Get(&current, id); err != nil {
		return UpdateResult{}, m.persistenceError("fetching inbox", err)
	}
	current.Config, err = m.decryptInboxConfig(current.Config)
	if err != nil {
		return UpdateResult{}, m.persistenceError("decrypting inbox config", err)
	}
	if inbox.Channel != current.Channel {
		return UpdateResult{}, envelope.NewError(envelope.InputError, m.i18n.T("globals.messages.badRequest"), nil)
	}
	var primary string
	if current.Channel == ChannelEmail {
		if inbox.Aliases == nil {
			inbox.Aliases = current.Aliases
		}
		if primary, inbox.Aliases, err = m.normalizeEmailAddresses(inbox.From, inbox.Aliases); err != nil {
			return UpdateResult{}, err
		}
	}

	// Preserve existing passwords if update has empty password
	switch current.Channel {
	case "email":
		var currentCfg, updateCfg struct {
			AuthType              string            `json:"auth_type"`
			OAuth                 map[string]string `json:"oauth"`
			IMAP                  []map[string]any  `json:"imap"`
			SMTP                  []map[string]any  `json:"smtp"`
			ReplyTo               string            `json:"reply_to"`
			EnablePlusAddressing  bool              `json:"enable_plus_addressing"`
			AllowAutoGenerated    bool              `json:"allow_auto_generated"`
			CCOnAutomatedReplies  bool              `json:"cc_on_automated_replies"`
			OriginalSenderHeaders []string          `json:"original_sender_headers"`
		}

		if err := json.Unmarshal(current.Config, &currentCfg); err != nil {
			m.lo.Error("error unmarshalling current config", "id", id, "error", err)
			return UpdateResult{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
		}
		if len(inbox.Config) == 0 {
			return UpdateResult{}, envelope.NewError(envelope.InputError, m.i18n.Ts("globals.messages.empty", "name", "{globals.terms.config}"), nil)
		}
		if err := json.Unmarshal(inbox.Config, &updateCfg); err != nil {
			m.lo.Error("error unmarshalling update config", "id", id, "error", err)
			return UpdateResult{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
		}

		if len(updateCfg.SMTP) == 0 {
			return UpdateResult{}, envelope.NewError(envelope.InputError, m.i18n.T("inbox.emptySMTP"), nil)
		}

		// Preserve existing IMAP passwords if update has empty password
		for i := range updateCfg.IMAP {
			if updateCfg.IMAP[i]["password"] == "" && i < len(currentCfg.IMAP) {
				updateCfg.IMAP[i]["password"] = currentCfg.IMAP[i]["password"]
			}
		}

		// Preserve existing SMTP passwords if update has empty password
		for i := range updateCfg.SMTP {
			if updateCfg.SMTP[i]["password"] == "" && i < len(currentCfg.SMTP) {
				updateCfg.SMTP[i]["password"] = currentCfg.SMTP[i]["password"]
			}
		}

		// Preserve existing OAuth fields if update has empty
		if currentCfg.OAuth != nil {
			if updateCfg.OAuth == nil {
				updateCfg.OAuth = make(map[string]string)
			}
			for k, v := range currentCfg.OAuth {
				if updateCfg.OAuth[k] == "" {
					updateCfg.OAuth[k] = v
				}
			}
		}

		// App-only tokens live in memory, so blank any delegated tokens carried over from a previous auth type.
		if updateCfg.AuthType == imodels.AuthTypeOAuth2App && updateCfg.OAuth != nil {
			updateCfg.OAuth["access_token"] = ""
			updateCfg.OAuth["refresh_token"] = ""
			updateCfg.OAuth["expires_at"] = time.Time{}.Format(time.RFC3339)
		}

		updatedConfig, err := json.Marshal(updateCfg)
		if err != nil {
			m.lo.Error("error marshalling updated config", "id", id, "error", err)
			return UpdateResult{}, err
		}
		inbox.Config = updatedConfig
	case "livechat":
		// Preserve existing secret if update contains password dummy
		if inbox.Secret.Valid && strings.Contains(inbox.Secret.String, stringutil.PasswordDummy) {
			inbox.Secret = current.Secret
		} else if inbox.Secret.Valid && inbox.Secret.String != "" {
			// Encrypt new secret
			encryptedSecret, err := crypto.Encrypt(inbox.Secret.String, m.encryptionKey)
			if err != nil {
				return UpdateResult{}, fmt.Errorf("encrypting inbox secret: %w", err)
			}
			inbox.Secret = null.StringFrom(encryptedSecret)
		}
		inbox.Config, err = m.mergeCaptchaKeys(current.Config, inbox.Config)
		if err != nil {
			return UpdateResult{}, err
		}
	case ChannelWhatsApp:
		merged, err := m.MergeWhatsAppSecrets(current.Config, inbox.Config)
		if err != nil {
			return UpdateResult{}, err
		}
		inbox.Config = merged
	}

	// Encrypt sensitive fields before updating
	encryptedConfig, err := m.encryptInboxConfig(inbox.Config)
	if err != nil {
		m.lo.Error("error encrypting inbox config", "error", err)
		return UpdateResult{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}

	var updatedInbox imodels.Inbox
	if err := tx.Stmtx(m.queries.Update).Get(&updatedInbox, id, inbox.Channel, encryptedConfig, inbox.Name, inbox.From, inbox.CSATEnabled, inbox.PromptTagsOnReply, inbox.ReopenWindowHours, inbox.Enabled, inbox.Secret, inbox.LinkedEmailInboxID, inbox.FromNameTemplate); err != nil {
		m.lo.Error("error updating inbox", "error", err)
		return UpdateResult{}, m.persistenceError("updating inbox", err)
	}
	if current.Channel == ChannelEmail {
		addresses := []string{primary}
		for _, alias := range inbox.Aliases {
			addresses = append(addresses, alias.Email)
		}
		if _, err := tx.Stmtx(m.queries.DeleteAddresses).Exec(id, pq.Array(addresses), primary); err != nil {
			return UpdateResult{}, m.persistenceError("removing inbox addresses", err)
		}
		if err := m.insertEmailAddresses(tx, id, primary, inbox.Aliases); err != nil {
			return UpdateResult{}, err
		}
		var currentConfig, updatedConfig imodels.Config
		if err := json.Unmarshal(current.Config, &currentConfig); err != nil {
			return UpdateResult{}, m.persistenceError("reading current email config", err)
		}
		if err := json.Unmarshal(inbox.Config, &updatedConfig); err != nil {
			return UpdateResult{}, m.persistenceError("reading updated email config", err)
		}
		if emailSendingConfigChanged(currentConfig, updatedConfig) {
			if _, err := tx.Stmtx(m.queries.ResetAliasVerification).Exec(id); err != nil {
				return UpdateResult{}, m.persistenceError("resetting alias verification", err)
			}
		}
		var states []aliasVerificationState
		if err := tx.Stmtx(m.queries.GetAliasVerificationStates).Select(&states, id); err != nil {
			return UpdateResult{}, m.persistenceError("fetching alias verification state", err)
		}
		for i := range inbox.Aliases {
			for _, state := range states {
				if state.Email == inbox.Aliases[i].Email {
					inbox.Aliases[i].VerificationStatus = state.Status
					inbox.Aliases[i].VerifiedAt = state.VerifiedAt
					break
				}
			}
		}
		updatedInbox.Aliases = inbox.Aliases
	}
	if err := tx.Commit(); err != nil {
		return UpdateResult{}, m.persistenceError("committing inbox update", err)
	}

	// Decrypt before returning
	decryptedConfig, err := m.decryptInboxConfig(updatedInbox.Config)
	if err != nil {
		m.lo.Error("error decrypting inbox config after update", "error", err)
	} else {
		updatedInbox.Config = decryptedConfig
	}

	// Decrypt secret field
	m.decryptInboxSecret(&current)
	m.decryptInboxSecret(&updatedInbox)

	return UpdateResult{Before: current, After: updatedInbox}, nil
}

// mergeCaptchaKeys restores a masked secret only for the provider that issued it.
func (m *Manager) mergeCaptchaKeys(current, update json.RawMessage) (json.RawMessage, error) {
	var currentCfg, updateCfg map[string]any
	if err := json.Unmarshal(current, &currentCfg); err != nil {
		return nil, m.persistenceError("reading current captcha config", err)
	}
	if err := json.Unmarshal(update, &updateCfg); err != nil {
		return nil, m.persistenceError("reading updated captcha config", err)
	}

	provider, _ := updateCfg["captcha_provider"].(string)
	previous, _ := currentCfg["captcha_provider"].(string)
	secret, _ := updateCfg["captcha_secret_key"].(string)
	masked := strings.Contains(secret, stringutil.PasswordDummy)
	switch {
	case provider == previous:
		if !masked {
			return update, nil
		}
		stored, _ := currentCfg["captcha_secret_key"].(string)
		if stored == "" {
			return nil, envelope.NewError(envelope.InputError, m.i18n.T("admin.inbox.livechat.captcha.keysRequired"), nil)
		}
		updateCfg["captcha_secret_key"] = stored
	case provider == "" || provider == "none":
		delete(updateCfg, "captcha_site_key")
		delete(updateCfg, "captcha_secret_key")
	default:
		site, _ := updateCfg["captcha_site_key"].(string)
		if site == "" || site == currentCfg["captcha_site_key"] {
			return nil, envelope.NewError(envelope.InputError, m.i18n.T("admin.inbox.livechat.captcha.keysRequired"), nil)
		}
		if masked || secret == "" || secret == currentCfg["captcha_secret_key"] {
			return nil, envelope.NewError(envelope.InputError, m.i18n.T("admin.inbox.livechat.captcha.keysRequired"), nil)
		}
		return update, nil
	}
	merged, err := json.Marshal(updateCfg)
	if err != nil {
		return nil, m.persistenceError("encoding captcha config", err)
	}
	return merged, nil
}

// MergeWhatsAppSecrets restores masked or empty secret fields in an update config from the currently stored config.
func (m *Manager) MergeWhatsAppSecrets(current, update json.RawMessage) (json.RawMessage, error) {
	var currentCfg, updateCfg map[string]any
	if err := json.Unmarshal(current, &currentCfg); err != nil {
		m.lo.Error("error unmarshalling current whatsapp config", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if len(update) == 0 {
		return nil, envelope.NewError(envelope.InputError, m.i18n.Ts("globals.messages.empty", "name", "{globals.terms.config}"), nil)
	}
	if err := json.Unmarshal(update, &updateCfg); err != nil {
		m.lo.Error("error unmarshalling whatsapp update config", "error", err)
		return nil, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	for _, fieldName := range []string{"access_token", "app_secret", "webhook_verify_token"} {
		val, _ := updateCfg[fieldName].(string)
		if val == "" || strings.Contains(val, stringutil.PasswordDummy) {
			if existing, ok := currentCfg[fieldName].(string); ok {
				updateCfg[fieldName] = existing
			}
		}
	}
	merged, err := json.Marshal(updateCfg)
	if err != nil {
		m.lo.Error("error marshalling whatsapp merged config", "error", err)
		return nil, err
	}
	return merged, nil
}

// Toggle toggles the status of an inbox in the DB.
func (m *Manager) Toggle(ctx context.Context, id int) (imodels.Inbox, error) {
	var inbox imodels.Inbox
	if err := m.queries.Toggle.GetContext(ctx, &inbox, id); err != nil {
		if err == sql.ErrNoRows {
			return imodels.Inbox{}, envelope.NewError(envelope.InputError, m.i18n.T("validation.notFoundInbox"), nil)
		}
		m.lo.Error("error toggling inbox", "error", err)
		return imodels.Inbox{}, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	return m.decryptRecord(inbox)
}

// SoftDelete reports whether this request deleted the inbox.
func (m *Manager) SoftDelete(id int) (bool, error) {
	res, err := m.queries.SoftDelete.Exec(id)
	if err != nil {
		m.lo.Error("error deleting inbox", "error", err)
		return false, envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	rows, _ := res.RowsAffected()
	return rows > 0, nil
}

func (m *Manager) normalizeEmailAddresses(from string, aliases imodels.EmailAliases) (string, imodels.EmailAliases, error) {
	primary, normalized, err := ValidateEmailAddresses(from, aliases)
	switch {
	case err == nil:
		return primary, normalized, nil
	case errors.Is(err, ErrDuplicateAddress):
		return "", nil, envelope.NewError(envelope.InputError, m.i18n.T("globals.messages.errorAlreadyExists"), nil)
	case errors.Is(err, ErrInvalidAliasAddress):
		return "", nil, envelope.NewError(envelope.InputError, m.i18n.T("validation.invalidEmail"), nil)
	default:
		return "", nil, envelope.NewError(envelope.InputError, m.i18n.T("validation.invalidFromAddress"), nil)
	}
}

// StartAliasVerification emails a token from the alias to the inbox's reply-to address, else its primary address.
func (m *Manager) StartAliasVerification(ctx context.Context, id int, address string) error {
	normalized, err := NormalizeEmailAddress(address)
	if err != nil {
		return envelope.NewError(envelope.InputError, m.i18n.T("validation.invalidEmail"), nil)
	}
	inbox, err := m.GetDBRecord(id)
	if err != nil {
		return err
	}
	idx := slices.IndexFunc(inbox.Aliases, func(alias imodels.EmailAlias) bool { return strings.EqualFold(alias.Email, normalized) })
	if idx < 0 {
		return envelope.NewError(envelope.InputError, m.i18n.T("admin.inbox.aliases.saveBeforeVerify"), nil)
	}
	// Verification completes when IMAP reads back the message sent here.
	var cfg imodels.Config
	if err := json.Unmarshal(inbox.Config, &cfg); err != nil {
		return m.persistenceError("reading email config", err)
	}
	if len(cfg.IMAP) == 0 {
		return envelope.NewError(envelope.InputError, m.i18n.T("inbox.emptyIMAP"), nil)
	}
	runtimeInbox, err := m.Get(id)
	if err != nil {
		return envelope.NewError(envelope.InputError, m.i18n.T("status.disabledInbox"), nil)
	}
	emailInbox, ok := runtimeInbox.(EmailInbox)
	if !ok {
		m.lo.Error("inbox does not support alias verification", "inbox_id", id)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	token, err := stringutil.RandomAlphanumeric(48)
	if err != nil {
		m.lo.Error("error generating alias verification token", "inbox_id", id, "error", err)
		return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
	}
	if _, err := m.queries.StartAliasVerification.ExecContext(ctx, id, normalized, imodels.AliasVerificationPending, token); err != nil {
		return m.persistenceError("starting alias verification", err)
	}
	go func() {
		if err := emailInbox.StartAliasVerification(normalized, token); err != nil {
			m.lo.Error("error sending alias verification email", "inbox_id", id, "alias", normalized, "error", err)
			if _, err := m.queries.FailAliasVerification.Exec(id, normalized, imodels.AliasVerificationFailed, token); err != nil {
				m.lo.Error("error marking alias verification failed", "inbox_id", id, "alias", normalized, "error", err)
			}
		}
	}()
	return nil
}

// CompleteAliasVerification consumes a verification message received by IMAP.
func (m *Manager) CompleteAliasVerification(ctx context.Context, id int, token, from string) error {
	normalized, normalizeErr := NormalizeEmailAddress(from)
	if normalizeErr == nil {
		result, err := m.queries.CompleteAliasVerification.ExecContext(ctx, id, token, normalized, imodels.AliasVerificationVerified)
		if err != nil {
			return err
		}
		if affected, _ := result.RowsAffected(); affected > 0 {
			return nil
		}
	}
	if _, err := m.queries.FailAliasVerificationByToken.ExecContext(ctx, id, token, imodels.AliasVerificationFailed, imodels.AliasVerificationPending); err != nil {
		return err
	}
	return normalizeErr
}

// ExpireAliasVerifications marks verifications still pending from before the given time as failed.
func (m *Manager) ExpireAliasVerifications(ctx context.Context, id int, startedBefore time.Time) error {
	_, err := m.queries.ExpireAliasVerifications.ExecContext(ctx, id, imodels.AliasVerificationFailed, imodels.AliasVerificationPending, startedBefore)
	return err
}

func (m *Manager) insertEmailAddresses(tx *sqlx.Tx, inboxID int, primary string, aliases imodels.EmailAliases) error {
	if _, err := tx.Stmtx(m.queries.InsertAddress).Exec(inboxID, primary, "primary", 0 /** position **/, imodels.AliasVerificationVerified); err != nil {
		return m.persistenceError("claiming inbox address", err)
	}
	for position, alias := range aliases {
		if _, err := tx.Stmtx(m.queries.InsertAddress).Exec(inboxID, alias.Email, "alias", position+1, imodels.AliasVerificationNotVerified); err != nil {
			return m.persistenceError("claiming inbox address", err)
		}
	}
	return nil
}

func (m *Manager) persistenceError(action string, err error) error {
	m.lo.Error("inbox persistence error", "action", action, "error", err)
	return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
}

// UpdateOAuthConfig replaces delegated credentials only if the originating authentication is still current. An empty username keeps the saved logins.
func (m *Manager) UpdateOAuthConfig(id int, expectedAuthType string, previous, updated *imodels.OAuthConfig, username string) error {
	if expectedAuthType == imodels.AuthTypeOAuth2App || updated == nil {
		return ErrOAuthConfigChanged
	}
	tx, err := m.db.Beginx()
	if err != nil {
		return m.persistenceError("starting OAuth update", err)
	}
	defer func() { _ = tx.Rollback() }()
	var lockedID int
	if err := tx.Stmtx(m.queries.LockInbox).Get(&lockedID, id); err != nil {
		return m.persistenceError("locking inbox for OAuth update", err)
	}
	var current imodels.Inbox
	if err := tx.Stmtx(m.queries.GetInbox).Get(&current, id); err != nil {
		return m.persistenceError("fetching inbox for OAuth update", err)
	}
	current.Config, err = m.decryptInboxConfig(current.Config)
	if err != nil {
		return m.persistenceError("decrypting OAuth config", err)
	}
	var cfg imodels.Config
	if err := json.Unmarshal(current.Config, &cfg); err != nil {
		return m.persistenceError("reading OAuth config", err)
	}
	if current.Channel != ChannelEmail || cfg.IsAppOnly() || cfg.AuthType != expectedAuthType || !sameOAuthConfig(cfg.OAuth, previous) {
		return ErrOAuthConfigChanged
	}

	// Preserve live non-OAuth settings, including fields this version does not know about.
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(current.Config, &fields); err != nil {
		return m.persistenceError("reading inbox config fields", err)
	}
	fields["auth_type"], err = json.Marshal(imodels.AuthTypeOAuth2)
	if err != nil {
		return m.persistenceError("encoding OAuth auth type", err)
	}
	fields["oauth"], err = json.Marshal(updated)
	if err != nil {
		return m.persistenceError("encoding OAuth credentials", err)
	}
	if username != "" {
		for _, key := range []string{"imap", "smtp"} {
			if err := setLoginUsername(fields, key, username); err != nil {
				return m.persistenceError("updating OAuth login username", err)
			}
		}
	}
	configJSON, err := json.Marshal(fields)
	if err != nil {
		return m.persistenceError("encoding OAuth config", err)
	}
	encrypted, err := m.encryptInboxConfig(configJSON)
	if err != nil {
		return m.persistenceError("encrypting OAuth config", err)
	}
	if _, err := tx.Stmtx(m.queries.UpdateConfig).Exec(id, encrypted); err != nil {
		return m.persistenceError("updating OAuth config", err)
	}
	if err := tx.Commit(); err != nil {
		return m.persistenceError("committing OAuth update", err)
	}
	return nil
}

// setLoginUsername sets the username on every server entry under key and leaves the other entry fields as they are.
func setLoginUsername(fields map[string]json.RawMessage, key, username string) error {
	if len(fields[key]) == 0 {
		return nil
	}
	var servers []map[string]any
	if err := json.Unmarshal(fields[key], &servers); err != nil {
		return err
	}
	for _, server := range servers {
		server["username"] = username
	}
	raw, err := json.Marshal(servers)
	if err != nil {
		return err
	}
	fields[key] = raw
	return nil
}

func sameOAuthConfig(a, b *imodels.OAuthConfig) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Provider == b.Provider && a.ClientID == b.ClientID && a.ClientSecret == b.ClientSecret &&
		a.TenantID == b.TenantID && a.AccessToken == b.AccessToken && a.RefreshToken == b.RefreshToken &&
		a.ExpiresAt.Equal(b.ExpiresAt)
}

// UpdateConfig updates only the config field of an inbox in the DB.
func (m *Manager) UpdateConfig(id int, config json.RawMessage) error {
	// Encrypt fields before updating
	encryptedConfig, err := m.encryptInboxConfig(config)
	if err != nil {
		m.lo.Error("error encrypting inbox config", "id", id, "error", err)
		return fmt.Errorf("encrypting inbox config: %w", err)
	}

	if _, err := m.queries.UpdateConfig.Exec(id, encryptedConfig); err != nil {
		m.lo.Error("error updating inbox config", "id", id, "error", err)
		return fmt.Errorf("updating inbox config: %w", err)
	}
	return nil
}

// CloseLiveChatClients disconnects widget websocket clients and returns the number of inboxes closed.
func (m *Manager) CloseLiveChatClients() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var n int
	for _, inb := range m.inboxes {
		if inb.Channel() != ChannelLiveChat {
			continue
		}
		if err := inb.Close(); err != nil {
			m.lo.Error("error closing livechat inbox", "error", err)
			continue
		}
		n++
	}
	return n
}

// LiveChatConnections returns the total number of connected clients across all live chat inboxes.
func (m *Manager) LiveChatConnections() int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	total := 0
	for _, inb := range m.inboxes {
		if inb.Channel() != ChannelLiveChat {
			continue
		}
		if cc, ok := inb.(ClientCounter); ok {
			total += cc.ConnectedClients()
		}
	}
	return total
}

// stopInbox cancels the receiver for a single inbox, waits for its goroutine
// to exit, then closes the inbox. Caller must NOT hold m.mu.
func (m *Manager) stopInbox(id int) {
	m.mu.Lock()
	rs, hasReceiver := m.receivers[id]
	if hasReceiver {
		rs.cancel()
		delete(m.receivers, id)
	}
	m.mu.Unlock()

	// Wait outside lock so the receiver goroutine can finish.
	if hasReceiver {
		<-rs.done
	}

	m.mu.Lock()
	if inb, ok := m.inboxes[id]; ok {
		inb.Close()
		delete(m.inboxes, id)
	}
	m.mu.Unlock()
}

// startReceiver starts a receiver goroutine for the given inbox.
// Caller must hold m.mu.
func (m *Manager) startReceiver(ctx context.Context, inb Inbox) {
	done := make(chan struct{})
	receiverCtx, cancel := context.WithCancel(ctx)
	m.receivers[inb.Identifier()] = receiverState{cancel: cancel, done: done}

	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer close(done)
		if err := inb.Receive(receiverCtx); err != nil {
			m.lo.Error("error starting inbox receiver", "error", err)
		}
	}()
}

// Start starts the receiver for each inbox.
func (m *Manager) Start(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, inb := range m.inboxes {
		m.startReceiver(ctx, inb)
	}
	return nil
}

// Close closes all inboxes.
func (m *Manager) Close() {
	m.mu.Lock()

	// Cancel all receivers.
	for _, rs := range m.receivers {
		rs.cancel()
	}

	// Close all inboxes.
	for _, inb := range m.inboxes {
		inb.Close()
	}
	m.mu.Unlock()

	// Wait for all receiver goroutines to finish.
	m.wg.Wait()
}

// getActive returns all active inboxes from the DB.
func (m *Manager) getActive() ([]imodels.Inbox, error) {
	var inboxes []imodels.Inbox
	if err := m.queries.GetActive.Select(&inboxes); err != nil {
		m.lo.Error("fetching active inboxes", "error", err)
		return nil, err
	}

	// Decrypt sensitive fields in each inbox config
	for i := range inboxes {
		decryptedConfig, err := m.decryptInboxConfig(inboxes[i].Config)
		if err != nil {
			m.lo.Error("error decrypting inbox config", "id", inboxes[i].ID, "error", err)
			return nil, fmt.Errorf("decrypting inbox config for ID %d: %w", inboxes[i].ID, err)
		}
		inboxes[i].Config = decryptedConfig

		// Decrypt secret field
		m.decryptInboxSecret(&inboxes[i])
	}

	return inboxes, nil
}

// encryptInboxConfig encrypts sensitive fields in the inbox config JSON.
func (m *Manager) encryptInboxConfig(config json.RawMessage) (json.RawMessage, error) {
	if len(config) == 0 {
		return config, nil
	}

	var cfg map[string]any
	if err := json.Unmarshal(config, &cfg); err != nil {
		return nil, fmt.Errorf("unmarshalling config: %w", err)
	}

	// Encrypt SMTP passwords
	if smtpSlice, ok := cfg["smtp"].([]any); ok {
		for i, smtpItem := range smtpSlice {
			if smtpMap, ok := smtpItem.(map[string]any); ok {
				if password, ok := smtpMap["password"].(string); ok && password != "" {
					encrypted, err := crypto.Encrypt(password, m.encryptionKey)
					if err != nil {
						return nil, fmt.Errorf("encrypting SMTP password at index %d: %w", i, err)
					}
					smtpMap["password"] = encrypted
				}
			}
		}
	}

	// Encrypt IMAP passwords
	if imapSlice, ok := cfg["imap"].([]any); ok {
		for i, imapItem := range imapSlice {
			if imapMap, ok := imapItem.(map[string]any); ok {
				if password, ok := imapMap["password"].(string); ok && password != "" {
					encrypted, err := crypto.Encrypt(password, m.encryptionKey)
					if err != nil {
						return nil, fmt.Errorf("encrypting IMAP password at index %d: %w", i, err)
					}
					imapMap["password"] = encrypted
				}
			}
		}
	}

	// Encrypt OAuth fields if present
	if oauthMap, ok := cfg["oauth"].(map[string]any); ok {
		fields := []string{"client_secret", "access_token", "refresh_token"}
		for _, fieldName := range fields {
			if fieldValue, ok := oauthMap[fieldName].(string); ok && fieldValue != "" {
				encrypted, err := crypto.Encrypt(fieldValue, m.encryptionKey)
				if err != nil {
					return nil, fmt.Errorf("encrypting OAuth %s: %w", fieldName, err)
				}
				oauthMap[fieldName] = encrypted
			}
		}
	}

	for _, fieldName := range []string{"access_token", "app_secret", "webhook_verify_token", "captcha_secret_key"} {
		if value, ok := cfg[fieldName].(string); ok && value != "" && !crypto.IsEncrypted(value) {
			encrypted, err := crypto.Encrypt(value, m.encryptionKey)
			if err != nil {
				return nil, fmt.Errorf("encrypting %s: %w", fieldName, err)
			}
			cfg[fieldName] = encrypted
		}
	}

	encrypted, err := json.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("marshalling encrypted config: %w", err)
	}

	return encrypted, nil
}

// Decrypt failures clear the field so the app stays usable across encryption_key rotation.
func (m *Manager) decryptInboxConfig(config json.RawMessage) (json.RawMessage, error) {
	if len(config) == 0 {
		return config, nil
	}

	var cfg map[string]any
	if err := json.Unmarshal(config, &cfg); err != nil {
		return nil, fmt.Errorf("unmarshalling config: %w", err)
	}

	if smtpSlice, ok := cfg["smtp"].([]any); ok {
		for i, smtpItem := range smtpSlice {
			if smtpMap, ok := smtpItem.(map[string]any); ok {
				if password, ok := smtpMap["password"].(string); ok && password != "" {
					decrypted, err := crypto.Decrypt(password, m.encryptionKey)
					if err != nil {
						m.lo.Error("error decrypting SMTP password, clearing field", "index", i, "error", err)
						smtpMap["password"] = ""
						continue
					}
					smtpMap["password"] = decrypted
				}
			}
		}
	}

	if imapSlice, ok := cfg["imap"].([]any); ok {
		for i, imapItem := range imapSlice {
			if imapMap, ok := imapItem.(map[string]any); ok {
				if password, ok := imapMap["password"].(string); ok && password != "" {
					decrypted, err := crypto.Decrypt(password, m.encryptionKey)
					if err != nil {
						m.lo.Error("error decrypting IMAP password, clearing field", "index", i, "error", err)
						imapMap["password"] = ""
						continue
					}
					imapMap["password"] = decrypted
				}
			}
		}
	}

	if oauthMap, ok := cfg["oauth"].(map[string]any); ok {
		fields := []string{"client_secret", "access_token", "refresh_token"}
		for _, fieldName := range fields {
			if fieldValue, ok := oauthMap[fieldName].(string); ok && fieldValue != "" {
				decrypted, err := crypto.Decrypt(fieldValue, m.encryptionKey)
				if err != nil {
					m.lo.Error("error decrypting OAuth field, clearing field", "field", fieldName, "error", err)
					oauthMap[fieldName] = ""
					continue
				}
				oauthMap[fieldName] = decrypted
			}
		}
	}

	for _, fieldName := range []string{"access_token", "app_secret", "webhook_verify_token", "captcha_secret_key"} {
		if value, ok := cfg[fieldName].(string); ok && crypto.IsEncrypted(value) {
			decrypted, err := crypto.Decrypt(value, m.encryptionKey)
			if err != nil {
				m.lo.Error("error decrypting inbox credential, clearing field", "field", fieldName, "error", err)
				cfg[fieldName] = ""
				continue
			}
			cfg[fieldName] = decrypted
		}
	}

	decrypted, err := json.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("marshalling decrypted config: %w", err)
	}

	return decrypted, nil
}

// decryptInboxSecret decrypts the inbox secret field if present.
func (m *Manager) decryptInboxSecret(inbox *imodels.Inbox) {
	if inbox.Secret.Valid && inbox.Secret.String != "" {
		decrypted, err := crypto.Decrypt(inbox.Secret.String, m.encryptionKey)
		if err != nil {
			m.lo.Error("error decrypting inbox secret", "inbox_id", inbox.ID, "error", err)
			return
		}
		inbox.Secret = null.StringFrom(decrypted)
	}
}

func emailSendingConfigChanged(current, updated imodels.Config) bool {
	if normalizedAuthType(current.AuthType) != normalizedAuthType(updated.AuthType) {
		return true
	}
	if !slices.EqualFunc(current.SMTP, updated.SMTP, func(a, b imodels.SMTPConfig) bool {
		return strings.EqualFold(a.Host, b.Host) && a.Port == b.Port &&
			a.Username == b.Username && a.Password == b.Password && a.AuthProtocol == b.AuthProtocol
	}) {
		return true
	}
	if updated.AuthType != imodels.AuthTypeOAuth2 && updated.AuthType != imodels.AuthTypeOAuth2App {
		return false
	}
	if current.OAuth == nil || updated.OAuth == nil {
		return current.OAuth != updated.OAuth
	}
	a, b := current.OAuth, updated.OAuth
	return a.Provider != b.Provider || a.ClientID != b.ClientID || a.ClientSecret != b.ClientSecret ||
		a.TenantID != b.TenantID || a.RefreshToken != b.RefreshToken
}

// normalizedAuthType treats an unset auth type as password auth.
func normalizedAuthType(authType string) string {
	if authType == "" {
		return imodels.AuthTypePassword
	}
	return authType
}
