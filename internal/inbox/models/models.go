package models

import (
	"crypto/tls"
	"database/sql/driver"
	"encoding/json"
	"net/smtp"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/stringutil"
	"github.com/volatiletech/null/v9"
)

// Authentication type constants.
const (
	AuthTypePassword = "password"
	AuthTypeOAuth2   = "oauth2"
	// AuthTypeOAuth2App authenticates as the app itself (OAuth 2.0 client credentials), with no signed-in user.
	AuthTypeOAuth2App = "oauth2_app"
)

// Alias send verification states.
const (
	AliasVerificationNotVerified = "not_verified"
	AliasVerificationPending     = "pending"
	AliasVerificationVerified    = "verified"
	AliasVerificationFailed      = "failed"
)

// Inbox represents a inbox record in DB.
type Inbox struct {
	ID                 int             `db:"id" json:"id"`
	UUID               string          `db:"uuid" json:"uuid"`
	CreatedAt          time.Time       `db:"created_at" json:"created_at"`
	UpdatedAt          time.Time       `db:"updated_at" json:"updated_at"`
	Name               string          `db:"name" json:"name"`
	DeletedAt          *time.Time      `db:"deleted_at" json:"-"`
	Channel            string          `db:"channel" json:"channel"`
	Enabled            bool            `db:"enabled" json:"enabled"`
	CSATEnabled        bool            `db:"csat_enabled" json:"csat_enabled"`
	PromptTagsOnReply  bool            `db:"prompt_tags_on_reply" json:"prompt_tags_on_reply"`
	ReopenWindowHours  int             `db:"reopen_window_hours" json:"reopen_window_hours"`
	From               string          `db:"from" json:"from"`
	Aliases            EmailAliases    `db:"aliases" json:"aliases"`
	FromNameTemplate   string          `db:"from_name_template" json:"from_name_template"`
	Config             json.RawMessage `db:"config" json:"config"`
	Secret             null.String     `db:"secret" json:"secret"`
	LinkedEmailInboxID null.Int        `db:"linked_email_inbox_id" json:"linked_email_inbox_id"`
	// Computed, not persisted. The URL the admin pastes into Meta's webhook config.
	WebhookURL string `db:"-" json:"webhook_url,omitempty"`
	// Computed, not persisted. True when Meta recently rejected this inbox's access token.
	TokenInvalid bool `db:"-" json:"token_invalid,omitempty"`
}

// EmailAlias is an owned non-primary inbox address.
type EmailAlias struct {
	Email              string     `json:"email"`
	VerificationStatus string     `json:"verification_status"`
	VerifiedAt         *time.Time `json:"verified_at,omitempty"`
}

type EmailAliases []EmailAlias

func (a *EmailAliases) Scan(value any) error {
	if value == nil {
		*a = EmailAliases{}
		return nil
	}
	var data []byte
	switch v := value.(type) {
	case []byte:
		data = v
	case string:
		data = []byte(v)
	default:
		return nil
	}
	return json.Unmarshal(data, a)
}

func (a EmailAliases) Value() (driver.Value, error) {
	data, err := json.Marshal(a)
	return data, err
}

// Config holds the email inbox configuration with multiple SMTP servers and IMAP clients.
type Config struct {
	AuthType             string       `json:"auth_type"` // AuthTypePassword, AuthTypeOAuth2 or AuthTypeOAuth2App
	OAuth                *OAuthConfig `json:"oauth"`     // OAuth config when auth_type is "oauth2" or "oauth2_app"
	SMTP                 []SMTPConfig `json:"smtp"`
	IMAP                 []IMAPConfig `json:"imap"`
	From                 string       `json:"from"`
	FromNameTemplate     string       `json:"from_name_template"`
	ReplyTo              string       `json:"reply_to"`
	EnablePlusAddressing bool         `json:"enable_plus_addressing"`
}

// UsesXOAUTH2 reports whether IMAP and SMTP authenticate with SASL XOAUTH2.
func (c Config) UsesXOAUTH2() bool {
	return (c.AuthType == AuthTypeOAuth2 || c.AuthType == AuthTypeOAuth2App) && c.OAuth != nil
}

// IsAppOnly reports whether the inbox authenticates with the client credentials grant.
func (c Config) IsAppOnly() bool {
	return c.AuthType == AuthTypeOAuth2App
}

// OAuthConfig holds OAuth 2.0 authentication details.
type OAuthConfig struct {
	Provider     string    `json:"provider"`      // "microsoft" or "google"
	AccessToken  string    `json:"access_token"`  // Current access token
	RefreshToken string    `json:"refresh_token"` // Refresh token for getting new access tokens
	ExpiresAt    time.Time `json:"expires_at"`    // When the access token expires
	ClientID     string    `json:"client_id"`     // OAuth client ID
	ClientSecret string    `json:"client_secret"` // OAuth client secret
	TenantID     string    `json:"tenant_id"`     // Microsoft tenant ID
}

// SMTPConfig represents an SMTP server's credentials with the smtppool options.
type SMTPConfig struct {
	Username      string `json:"username"`
	Password      string `json:"password"`
	AuthProtocol  string `json:"auth_protocol"`
	TLSType       string `json:"tls_type"`
	TLSSkipVerify bool   `json:"tls_skip_verify"`

	// SMTP pool options (from embedded smtppool.Opt)
	Host              string `json:"host"`
	Port              int    `json:"port"`
	HelloHostname     string `json:"hello_hostname"`
	MaxConns          int    `json:"max_conns"`
	MaxMessageRetries int    `json:"max_msg_retries"`
	IdleTimeout       string `json:"idle_timeout"`
	PoolWaitTimeout   string `json:"pool_wait_timeout"`
	SSL               bool   `json:"ssl"`
	// Auth is the smtp.Auth authentication scheme.
	Auth smtp.Auth `json:"-"`
	// TLSConfig is the optional TLS configuration.
	TLSConfig *tls.Config `json:"-"`
}

// IMAPConfig holds IMAP client credentials and configuration.
type IMAPConfig struct {
	Host           string `json:"host"`
	Port           int    `json:"port"`
	Username       string `json:"username"`
	Password       string `json:"password"`
	Mailbox        string `json:"mailbox"`
	ReadInterval   string `json:"read_interval"`
	ScanInboxSince string `json:"scan_inbox_since"`
	TLSType        string `json:"tls_type"`
	TLSSkipVerify  bool   `json:"tls_skip_verify"`
}

// ClearPasswords masks all config passwords
func (m *Inbox) ClearPasswords() error {
	switch m.Channel {
	case "email":
		var cfg map[string]interface{}
		if err := json.Unmarshal(m.Config, &cfg); err != nil {
			return err
		}

		dummyPassword := strings.Repeat(stringutil.PasswordDummy, 10)

		// Clear IMAP passwords
		if imapSlice, ok := cfg["imap"].([]interface{}); ok {
			for _, imapItem := range imapSlice {
				if imapMap, ok := imapItem.(map[string]interface{}); ok {
					imapMap["password"] = dummyPassword
				}
			}
		}

		// Clear SMTP passwords
		if smtpSlice, ok := cfg["smtp"].([]interface{}); ok {
			for _, smtpItem := range smtpSlice {
				if smtpMap, ok := smtpItem.(map[string]interface{}); ok {
					smtpMap["password"] = dummyPassword
				}
			}
		}

		// Clear OAuth sensitive fields if present
		if oauthMap, ok := cfg["oauth"].(map[string]interface{}); ok {
			oauthMap["access_token"] = dummyPassword
			oauthMap["refresh_token"] = dummyPassword
			oauthMap["client_secret"] = dummyPassword
		}

		clearedConfig, err := json.Marshal(cfg)
		if err != nil {
			return err
		}

		m.Config = clearedConfig
	case "livechat":
		// Mask the secret field for livechat
		if m.Secret.Valid && m.Secret.String != "" {
			m.Secret = null.StringFrom(strings.Repeat(stringutil.PasswordDummy, 10))
		}
		var cfg map[string]any
		if err := json.Unmarshal(m.Config, &cfg); err != nil {
			return err
		}
		if v, ok := cfg["turnstile_secret_key"].(string); ok && v != "" {
			cfg["turnstile_secret_key"] = strings.Repeat(stringutil.PasswordDummy, 10)
			cleared, err := json.Marshal(cfg)
			if err != nil {
				return err
			}
			m.Config = cleared
		}
	case "whatsapp":
		var cfg map[string]any
		if err := json.Unmarshal(m.Config, &cfg); err != nil {
			return err
		}
		dummy := strings.Repeat(stringutil.PasswordDummy, 10)
		for _, field := range []string{"access_token", "app_secret", "webhook_verify_token"} {
			if v, ok := cfg[field].(string); ok && v != "" {
				cfg[field] = dummy
			}
		}
		cleared, err := json.Marshal(cfg)
		if err != nil {
			return err
		}
		m.Config = cleared
	default:
		return nil
	}

	return nil
}
