package inbox

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/crypto"
	"github.com/abhinavxd/libredesk/internal/envelope"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/stretchr/testify/require"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

type aliasVerificationTestInbox struct {
	EmailInbox
	send func(string, string) error
}

func (inb *aliasVerificationTestInbox) StartAliasVerification(alias, token string) error {
	return inb.send(alias, token)
}

func TestInboxEmailAddresses(t *testing.T) {
	db := testutil.NewDB(t, "inbox_email_addresses")
	ctx := context.Background()
	lo := logf.New(logf.Opts{})
	mgr, err := New(&lo, db, testutil.NewI18n(t), "01234567890123456789012345678901")
	require.NoError(t, err)

	config, err := json.Marshal(imodels.Config{
		IMAP: []imodels.IMAPConfig{{Host: "imap.example.com"}},
		SMTP: []imodels.SMTPConfig{{Host: "smtp.example.com"}},
	})
	require.NoError(t, err)
	makeInbox := func(name, from string, aliases ...string) imodels.Inbox {
		aliasValues := make(imodels.EmailAliases, len(aliases))
		for i, alias := range aliases {
			aliasValues[i] = imodels.EmailAlias{Email: alias}
		}
		return imodels.Inbox{Name: name, Channel: ChannelEmail, From: from, Aliases: aliasValues, Enabled: true, Config: config}
	}

	first, err := mgr.Create(makeInbox("Support", "support@example.com", "billing@example.com"))
	require.NoError(t, err)
	_, err = mgr.Create(makeInbox("Shared primary", "SUPPORT@example.com", "billing@example.com"))
	require.NoError(t, err)
	_, err = mgr.Create(makeInbox("Alias repeats own primary", "sales@example.com", "SALES@example.com"))
	require.Error(t, err)
	_, err = mgr.Create(makeInbox("Alias listed twice", "help@example.com", "desk@example.com", "DESK@example.com"))
	require.Error(t, err)

	updated, err := mgr.Update(first.ID, makeInbox("Support", "support@example.com", "accounts@example.com"))
	require.NoError(t, err)
	require.Equal(t, "billing@example.com", updated.Before.Aliases[0].Email)
	require.Equal(t, "accounts@example.com", updated.After.Aliases[0].Email)
	var status string
	_, err = db.ExecContext(ctx, `UPDATE inbox_email_addresses SET verification_status = 'verified' WHERE inbox_id = $1 AND email = 'accounts@example.com'`, first.ID)
	require.NoError(t, err)
	_, err = mgr.Update(first.ID, makeInbox("Support updated", "support@example.com", "accounts@example.com"))
	require.NoError(t, err)
	require.NoError(t, db.QueryRowContext(ctx, `SELECT verification_status FROM inbox_email_addresses WHERE inbox_id = $1 AND email = 'accounts@example.com'`, first.ID).Scan(&status))
	require.Equal(t, "verified", status)
	_, err = db.ExecContext(ctx, `UPDATE inbox_email_addresses SET verification_status = 'pending', verification_token = 'pending-token', verification_started_at = '2025-01-01 12:00:00+00' WHERE inbox_id = $1 AND email = 'accounts@example.com'`, first.ID)
	require.NoError(t, err)
	_, err = mgr.Update(first.ID, makeInbox("Support pending", "support@example.com", "accounts@example.com"))
	require.NoError(t, err)
	var verificationToken string
	var verificationStartedAt string
	require.NoError(t, db.QueryRowContext(ctx, `SELECT verification_token, verification_started_at::text FROM inbox_email_addresses WHERE inbox_id = $1 AND email = 'accounts@example.com'`, first.ID).Scan(&verificationToken, &verificationStartedAt))
	require.Equal(t, "pending-token", verificationToken)
	require.Contains(t, verificationStartedAt, "2025-01-01 12:00:00")
	_, err = db.ExecContext(ctx, `UPDATE inbox_email_addresses SET verification_status = 'pending', verification_token = 'old-token' WHERE inbox_id = $1 AND email = 'accounts@example.com'`, first.ID)
	require.NoError(t, err)
	require.NoError(t, mgr.CompleteAliasVerification(context.Background(), first.ID, "old-token", "accounts@example.com"))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT verification_status FROM inbox_email_addresses WHERE inbox_id = $1 AND email = 'accounts@example.com'`, first.ID).Scan(&status))
	require.Equal(t, "verified", status)
	_, err = db.ExecContext(ctx, `UPDATE inbox_email_addresses SET verification_status = 'pending', verification_token = 'actual-token' WHERE inbox_id = $1 AND email = 'accounts@example.com'`, first.ID)
	require.NoError(t, err)
	require.NoError(t, mgr.CompleteAliasVerification(context.Background(), first.ID, "bad-token", "accounts@example.com"))
	require.NoError(t, db.QueryRowContext(ctx, `SELECT verification_status FROM inbox_email_addresses WHERE inbox_id = $1 AND email = 'accounts@example.com'`, first.ID).Scan(&status))
	require.Equal(t, "pending", status)

	var addressID int
	require.NoError(t, db.Get(&addressID, `SELECT id FROM inbox_email_addresses WHERE inbox_id = $1 AND email = 'accounts@example.com'`, first.ID))
	for range 5 {
		_, err = mgr.queries.StartAliasVerification.Exec(first.ID, "accounts@example.com", imodels.AliasVerificationPending, "concurrent-token")
		require.NoError(t, err)
		start := make(chan struct{})
		results := make(chan error, 3)
		for range 2 {
			go func() {
				<-start
				_, err := mgr.Update(first.ID, makeInbox("Concurrent save", "support@example.com", "accounts@example.com"))
				results <- err
			}()
		}
		go func() {
			<-start
			results <- mgr.CompleteAliasVerification(ctx, first.ID, "concurrent-token", "accounts@example.com")
		}()
		close(start)
		for range 3 {
			require.NoError(t, <-results)
		}
		record, err := mgr.GetDBRecord(first.ID)
		require.NoError(t, err)
		require.Equal(t, imodels.AliasVerificationVerified, record.Aliases[0].VerificationStatus)
		var savedID int
		require.NoError(t, db.Get(&savedID, `SELECT id FROM inbox_email_addresses WHERE inbox_id = $1 AND email = 'accounts@example.com'`, first.ID))
		require.Equal(t, addressID, savedID)
	}

	omitted := makeInbox("Omitted aliases", "support@example.com")
	omitted.Aliases = nil
	updated, err = mgr.Update(first.ID, omitted)
	require.NoError(t, err)
	require.Len(t, updated.After.Aliases, 1)
	require.Equal(t, imodels.AliasVerificationVerified, updated.After.Aliases[0].VerificationStatus)

	mgr.inboxes[first.ID] = &aliasVerificationTestInbox{send: func(alias, token string) error {
		return errors.New("SMTP rejected sender")
	}}
	require.NoError(t, mgr.StartAliasVerification(ctx, first.ID, "accounts@example.com"))
	var record imodels.Inbox
	require.Eventually(t, func() bool {
		record, err = mgr.GetDBRecord(first.ID)
		return err == nil && record.Aliases[0].VerificationStatus == imodels.AliasVerificationFailed
	}, 5*time.Second, 20*time.Millisecond)
	sendable, err := SendableEmailAddresses(record.From, record.Aliases)
	require.NoError(t, err)
	require.Contains(t, sendable, "accounts@example.com")

	mgr.inboxes[first.ID] = &aliasVerificationTestInbox{send: func(alias, token string) error {
		return mgr.CompleteAliasVerification(ctx, first.ID, token, alias)
	}}
	require.NoError(t, mgr.StartAliasVerification(ctx, first.ID, "accounts@example.com"))
	require.Eventually(t, func() bool {
		record, err = mgr.GetDBRecord(first.ID)
		return err == nil && record.Aliases[0].VerificationStatus == imodels.AliasVerificationVerified
	}, 5*time.Second, 20*time.Millisecond)

	_, err = mgr.queries.StartAliasVerification.Exec(first.ID, "accounts@example.com", imodels.AliasVerificationPending, "latest-token")
	require.NoError(t, err)
	_, err = mgr.queries.FailAliasVerification.Exec(first.ID, "accounts@example.com", imodels.AliasVerificationFailed, "obsolete-token")
	require.NoError(t, err)
	require.NoError(t, mgr.CompleteAliasVerification(ctx, first.ID, "latest-token", "accounts@example.com"))
	record, err = mgr.GetDBRecord(first.ID)
	require.NoError(t, err)
	require.Equal(t, imodels.AliasVerificationVerified, record.Aliases[0].VerificationStatus)

	_, err = mgr.queries.StartAliasVerification.Exec(first.ID, "accounts@example.com", imodels.AliasVerificationPending, "stale-token")
	require.NoError(t, err)
	require.NoError(t, mgr.ExpireAliasVerifications(ctx, first.ID, time.Now().Add(-time.Minute)))
	record, err = mgr.GetDBRecord(first.ID)
	require.NoError(t, err)
	require.Equal(t, imodels.AliasVerificationPending, record.Aliases[0].VerificationStatus)
	require.NoError(t, mgr.ExpireAliasVerifications(ctx, first.ID, time.Now().Add(time.Minute)))
	record, err = mgr.GetDBRecord(first.ID)
	require.NoError(t, err)
	require.Equal(t, imodels.AliasVerificationFailed, record.Aliases[0].VerificationStatus)
	require.NotNil(t, record.Aliases[0].VerifiedAt)

	var newConfig imodels.Config
	require.NoError(t, json.Unmarshal(record.Config, &newConfig))
	newConfig.SMTP[0].Host = "replacement.example.com"
	record.Config, err = json.Marshal(newConfig)
	require.NoError(t, err)
	updated, err = mgr.Update(first.ID, record)
	require.NoError(t, err)
	require.Equal(t, imodels.AliasVerificationNotVerified, updated.After.Aliases[0].VerificationStatus)
	require.Nil(t, updated.After.Aliases[0].VerifiedAt)

	record, err = mgr.GetDBRecord(first.ID)
	require.NoError(t, err)
	require.NoError(t, json.Unmarshal(record.Config, &newConfig))
	newConfig.IMAP = nil
	record.Config, err = json.Marshal(newConfig)
	require.NoError(t, err)
	updated, err = mgr.Update(first.ID, record)
	require.NoError(t, err)
	require.Error(t, mgr.StartAliasVerification(ctx, first.ID, "accounts@example.com"))

	updated.After.Aliases = imodels.EmailAliases{}
	updated, err = mgr.Update(first.ID, updated.After)
	require.NoError(t, err)
	require.Empty(t, updated.After.Aliases)

}

func TestLivechatSecretStaysEncryptedOnUpdate(t *testing.T) {
	db := testutil.NewDB(t, "inbox_livechat_secret")
	lo := logf.New(logf.Opts{})
	mgr, err := New(&lo, db, testutil.NewI18n(t), "01234567890123456789012345678901")
	require.NoError(t, err)

	created, err := mgr.Create(imodels.Inbox{Name: "Chat", Channel: ChannelLiveChat, Enabled: true, Config: json.RawMessage(`{}`), Secret: null.StringFrom("widget-secret")})
	require.NoError(t, err)
	created.Secret = null.StringFrom(strings.Repeat(stringutil.PasswordDummy, 10))
	result, err := mgr.Update(created.ID, created)
	require.NoError(t, err)
	require.Equal(t, "widget-secret", result.Before.Secret.String)
	require.Equal(t, result.Before.Secret, result.After.Secret)

	var stored string
	require.NoError(t, db.Get(&stored, `SELECT secret FROM inboxes WHERE id = $1`, created.ID))
	require.True(t, crypto.IsEncrypted(stored))
	record, err := mgr.GetDBRecord(created.ID)
	require.NoError(t, err)
	require.Equal(t, "widget-secret", record.Secret.String)
}

func TestCaptchaSecretOnUpdate(t *testing.T) {
	db := testutil.NewDB(t, "inbox_captcha_secret")
	lo := logf.New(logf.Opts{})
	mgr, err := New(&lo, db, testutil.NewI18n(t), "01234567890123456789012345678901")
	require.NoError(t, err)

	created, err := mgr.Create(imodels.Inbox{Name: "Chat", Channel: ChannelLiveChat, Enabled: true, Config: json.RawMessage(`{"captcha_provider":"turnstile","captcha_site_key":"site","captcha_secret_key":"cf-secret"}`)})
	require.NoError(t, err)

	storedSecret := func() string {
		var stored string
		require.NoError(t, db.Get(&stored, `SELECT config->>'captcha_secret_key' FROM inboxes WHERE id = $1`, created.ID))
		return stored
	}
	require.True(t, crypto.IsEncrypted(storedSecret()))

	// The admin API returns the secret masked, and saving the mask keeps the stored secret.
	require.NoError(t, created.ClearPasswords())
	require.NotContains(t, string(created.Config), "cf-secret")
	_, err = mgr.Update(created.ID, created)
	require.NoError(t, err)
	record, err := mgr.GetDBRecord(created.ID)
	require.NoError(t, err)
	require.JSONEq(t, `{"captcha_provider":"turnstile","captcha_site_key":"site","captcha_secret_key":"cf-secret"}`, string(record.Config))

	for _, config := range []string{
		`{"captcha_provider":"hcaptcha","captcha_site_key":"new-site","captcha_secret_key":"` + strings.Repeat(stringutil.PasswordDummy, 10) + `"}`,
		`{"captcha_provider":"hcaptcha","captcha_site_key":"site","captcha_secret_key":"new-secret"}`,
		`{"captcha_provider":"hcaptcha","captcha_site_key":"new-site","captcha_secret_key":"cf-secret"}`,
	} {
		created.Config = json.RawMessage(config)
		_, err = mgr.Update(created.ID, created)
		var inputErr envelope.Error
		require.ErrorAs(t, err, &inputErr)
		require.Equal(t, envelope.InputError, inputErr.ErrorType)
	}
	created.Config = json.RawMessage(`{"captcha_provider":"hcaptcha","captcha_site_key":"new-site","captcha_secret_key":"new-secret"}`)
	result, err := mgr.Update(created.ID, created)
	require.NoError(t, err)
	require.JSONEq(t, string(created.Config), string(result.After.Config))
	require.True(t, crypto.IsEncrypted(storedSecret()))

	record = result.After
	require.NoError(t, record.ClearPasswords())
	record.Config = json.RawMessage(strings.Replace(string(record.Config), "hcaptcha", "none", 1))
	result, err = mgr.Update(created.ID, record)
	require.NoError(t, err)
	require.JSONEq(t, `{"captcha_provider":"none"}`, string(result.After.Config))
}

func TestEmailSendingConfigChanged(t *testing.T) {
	base := imodels.Config{
		AuthType: imodels.AuthTypeOAuth2,
		SMTP:     []imodels.SMTPConfig{{Host: "smtp.example.com", Port: 587, Username: "support@example.com", Password: "old", AuthProtocol: "plain"}},
		OAuth:    &imodels.OAuthConfig{Provider: "google", ClientID: "client", RefreshToken: "refresh"},
	}
	for _, tt := range []struct {
		name   string
		change func(*imodels.Config)
		want   bool
	}{
		{"unchanged", func(c *imodels.Config) {}, false},
		{"host", func(c *imodels.Config) { c.SMTP[0].Host = "other.example.com" }, true},
		{"port", func(c *imodels.Config) { c.SMTP[0].Port = 465 }, true},
		{"username", func(c *imodels.Config) { c.SMTP[0].Username = "other@example.com" }, true},
		{"password", func(c *imodels.Config) { c.SMTP[0].Password = "new" }, true},
		{"auth protocol", func(c *imodels.Config) { c.SMTP[0].AuthProtocol = "login" }, true},
		{"auth type", func(c *imodels.Config) { c.AuthType = imodels.AuthTypePassword }, true},
		{"app-only auth type", func(c *imodels.Config) { c.AuthType = imodels.AuthTypeOAuth2App }, true},
		{"OAuth tenant", func(c *imodels.Config) { c.OAuth.TenantID = "other-tenant" }, true},
		{"additional server", func(c *imodels.Config) { c.SMTP = append(c.SMTP, imodels.SMTPConfig{Host: "extra.example.com"}) }, true},
		{"OAuth account", func(c *imodels.Config) { c.OAuth.RefreshToken = "other-refresh" }, true},
		{"OAuth client", func(c *imodels.Config) { c.OAuth.ClientID = "other-client" }, true},
		{"OAuth token refresh", func(c *imodels.Config) { c.OAuth.AccessToken = "new-access" }, false},
		{"pool timeout", func(c *imodels.Config) { c.SMTP[0].PoolWaitTimeout = "30s" }, false},
		{"IMAP change", func(c *imodels.Config) { c.IMAP = []imodels.IMAPConfig{{Host: "other.example.com"}} }, false},
		{"display name", func(c *imodels.Config) { c.FromNameTemplate = "New name" }, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			updated := base
			updated.SMTP = slices.Clone(base.SMTP)
			oauth := *base.OAuth
			updated.OAuth = &oauth
			tt.change(&updated)
			require.Equal(t, tt.want, emailSendingConfigChanged(base, updated))
		})
	}

	password := imodels.Config{SMTP: base.SMTP}
	explicit := password
	explicit.AuthType = imodels.AuthTypePassword
	require.False(t, emailSendingConfigChanged(password, explicit), "unset and password auth types are equivalent")

	appOnly := base
	appOnly.AuthType = imodels.AuthTypeOAuth2App
	appOnly.OAuth = &imodels.OAuthConfig{Provider: "microsoft", TenantID: "tenant", ClientID: "client", ClientSecret: "secret"}
	rotated := appOnly
	rotatedOAuth := *appOnly.OAuth
	rotatedOAuth.ClientSecret = "rotated"
	rotated.OAuth = &rotatedOAuth
	require.True(t, emailSendingConfigChanged(appOnly, rotated), "app-only secret rotation")
	require.False(t, emailSendingConfigChanged(appOnly, appOnly))
}

func TestAppOnlyConfigSecrets(t *testing.T) {
	db := testutil.NewDB(t, "inbox_app_only_secrets")
	lo := logf.New(logf.Opts{})
	mgr, err := New(&lo, db, testutil.NewI18n(t), "01234567890123456789012345678901")
	require.NoError(t, err)

	appOnly := func(secret string) json.RawMessage {
		cfg, err := json.Marshal(imodels.Config{
			AuthType: imodels.AuthTypeOAuth2App,
			OAuth:    &imodels.OAuthConfig{Provider: "microsoft", TenantID: "contoso.onmicrosoft.com", ClientID: "app-id", ClientSecret: secret},
			IMAP:     []imodels.IMAPConfig{{Host: "outlook.office365.com", Username: "shared@contoso.com"}},
			SMTP:     []imodels.SMTPConfig{{Host: "smtp.office365.com", Username: "shared@contoso.com"}},
		})
		require.NoError(t, err)
		return cfg
	}
	storedOAuth := func(id int) map[string]any {
		var raw json.RawMessage
		require.NoError(t, db.Get(&raw, `SELECT config FROM inboxes WHERE id = $1`, id))
		var cfg struct {
			OAuth map[string]any `json:"oauth"`
		}
		require.NoError(t, json.Unmarshal(raw, &cfg))
		return cfg.OAuth
	}
	decryptedOAuth := func(id int) imodels.OAuthConfig {
		record, err := mgr.GetDBRecord(id)
		require.NoError(t, err)
		var cfg imodels.Config
		require.NoError(t, json.Unmarshal(record.Config, &cfg))
		return *cfg.OAuth
	}

	created, err := mgr.Create(imodels.Inbox{Name: "Shared", Channel: ChannelEmail, From: "shared@contoso.com", Enabled: true, Config: appOnly("s3cret")})
	require.NoError(t, err)

	stored := storedOAuth(created.ID)
	require.True(t, crypto.IsEncrypted(stored["client_secret"].(string)))
	require.Equal(t, "contoso.onmicrosoft.com", stored["tenant_id"])
	require.Equal(t, "app-id", stored["client_id"])
	require.Equal(t, "s3cret", decryptedOAuth(created.ID).ClientSecret)

	created.Config = appOnly("")
	_, err = mgr.Update(created.ID, created)
	require.NoError(t, err)
	require.Equal(t, "s3cret", decryptedOAuth(created.ID).ClientSecret)

	delegated, err := json.Marshal(imodels.Config{
		AuthType: imodels.AuthTypeOAuth2,
		OAuth:    &imodels.OAuthConfig{Provider: "microsoft", TenantID: "contoso.onmicrosoft.com", ClientID: "app-id", ClientSecret: "s3cret", AccessToken: "access", RefreshToken: "refresh", ExpiresAt: time.Now().Add(time.Hour)},
		IMAP:     []imodels.IMAPConfig{{Host: "outlook.office365.com", Username: "agent@contoso.com"}},
		SMTP:     []imodels.SMTPConfig{{Host: "smtp.office365.com", Username: "agent@contoso.com"}},
	})
	require.NoError(t, err)
	converted, err := mgr.Create(imodels.Inbox{Name: "Converted", Channel: ChannelEmail, From: "agent@contoso.com", Enabled: true, Config: delegated})
	require.NoError(t, err)
	converted.Config = appOnly("")
	_, err = mgr.Update(converted.ID, converted)
	require.NoError(t, err)

	stored = storedOAuth(converted.ID)
	require.Contains(t, stored, "access_token", "token keys stay present so config loaders overwrite earlier values")
	require.Contains(t, stored, "expires_at")
	oauth := decryptedOAuth(converted.ID)
	require.Empty(t, oauth.AccessToken)
	require.Empty(t, oauth.RefreshToken)
	require.True(t, oauth.ExpiresAt.IsZero())
	require.Equal(t, "s3cret", oauth.ClientSecret)
}

func TestUpdateOAuthConfig(t *testing.T) {
	db := testutil.NewDB(t, "inbox_oauth_updates")
	lo := logf.New(logf.Opts{})
	mgr, err := New(&lo, db, testutil.NewI18n(t), "01234567890123456789012345678901")
	require.NoError(t, err)
	base := imodels.Config{
		AuthType: imodels.AuthTypeOAuth2,
		OAuth: &imodels.OAuthConfig{
			Provider: "microsoft", TenantID: "tenant", ClientID: "client", ClientSecret: "delegated-secret",
			AccessToken: "old-token", RefreshToken: "old-refresh", ExpiresAt: time.Now().UTC().Add(time.Hour),
		},
		IMAP: []imodels.IMAPConfig{{Host: "imap.example.com"}},
		SMTP: []imodels.SMTPConfig{{Host: "smtp.example.com"}},
	}
	create := func(t *testing.T) imodels.Inbox {
		t.Helper()
		raw, err := json.Marshal(base)
		require.NoError(t, err)
		record, err := mgr.Create(imodels.Inbox{Name: "Shared", Channel: ChannelEmail, From: "shared@example.com", Config: raw, Enabled: true})
		require.NoError(t, err)
		return record
	}
	read := func(t *testing.T, id int) imodels.Config {
		t.Helper()
		record, err := mgr.GetDBRecord(id)
		require.NoError(t, err)
		var cfg imodels.Config
		require.NoError(t, json.Unmarshal(record.Config, &cfg))
		return cfg
	}
	marshal := func(t *testing.T, v any) string {
		t.Helper()
		raw, err := json.Marshal(v)
		require.NoError(t, err)
		return string(raw)
	}
	refreshed := *base.OAuth
	refreshed.AccessToken, refreshed.RefreshToken = "new-token", "new-refresh"

	t.Run("refresh preserves live non-OAuth fields and encrypts tokens", func(t *testing.T) {
		record := create(t)
		var fields map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(record.Config, &fields))
		fields["reply_to"] = json.RawMessage(`"changed@example.com"`)
		fields["future_setting"] = json.RawMessage(`{"enabled":true}`)
		raw, err := json.Marshal(fields)
		require.NoError(t, err)
		require.NoError(t, mgr.UpdateConfig(record.ID, raw))
		require.NoError(t, mgr.UpdateOAuthConfig(record.ID, base.AuthType, base.OAuth, &refreshed, ""))
		cfg := read(t, record.ID)
		require.Equal(t, "changed@example.com", cfg.ReplyTo)
		require.Equal(t, &refreshed, cfg.OAuth)
		require.Equal(t, imodels.AuthTypeOAuth2, cfg.AuthType)
		record, err = mgr.GetDBRecord(record.ID)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(record.Config, &fields))
		require.JSONEq(t, `{"enabled":true}`, string(fields["future_setting"]))
		var encrypted json.RawMessage
		require.NoError(t, db.Get(&encrypted, "SELECT config FROM inboxes WHERE id = $1", record.ID))
		var stored imodels.Config
		require.NoError(t, json.Unmarshal(encrypted, &stored))
		require.True(t, crypto.IsEncrypted(stored.OAuth.ClientSecret))
		require.True(t, crypto.IsEncrypted(stored.OAuth.AccessToken))
		require.True(t, crypto.IsEncrypted(stored.OAuth.RefreshToken))
		require.ErrorIs(t, mgr.UpdateOAuthConfig(record.ID, base.AuthType, base.OAuth, &refreshed, ""), ErrOAuthConfigChanged)
	})

	t.Run("username replaces every login and keeps other server fields", func(t *testing.T) {
		record := create(t)
		raw := json.RawMessage(`{"auth_type":"oauth2","oauth":` + marshal(t, base.OAuth) + `,
			"imap":[{"host":"imap.example.com","username":"desk@example.com","port":993,"future_setting":true}],
			"smtp":[{"host":"smtp1.example.com","username":"desk@example.com"},{"host":"smtp2.example.com","username":"other@example.com"}]}`)
		require.NoError(t, mgr.UpdateConfig(record.ID, raw))
		require.NoError(t, mgr.UpdateOAuthConfig(record.ID, base.AuthType, base.OAuth, &refreshed, "login@example.com"))
		record, err := mgr.GetDBRecord(record.ID)
		require.NoError(t, err)
		var fields map[string]json.RawMessage
		require.NoError(t, json.Unmarshal(record.Config, &fields))
		require.JSONEq(t, `[{"host":"imap.example.com","username":"login@example.com","port":993,"future_setting":true}]`, string(fields["imap"]))
		require.JSONEq(t, `[{"host":"smtp1.example.com","username":"login@example.com"},{"host":"smtp2.example.com","username":"login@example.com"}]`, string(fields["smtp"]))
	})

	t.Run("empty username keeps saved logins", func(t *testing.T) {
		record := create(t)
		saved := base
		saved.IMAP = []imodels.IMAPConfig{{Host: "imap.example.com", Username: "login@example.com"}}
		saved.SMTP = []imodels.SMTPConfig{{Host: "smtp.example.com", Username: "login@example.com"}}
		require.NoError(t, mgr.UpdateConfig(record.ID, json.RawMessage(marshal(t, saved))))
		require.NoError(t, mgr.UpdateOAuthConfig(record.ID, base.AuthType, base.OAuth, &refreshed, ""))
		cfg := read(t, record.ID)
		require.Equal(t, "login@example.com", cfg.IMAP[0].Username)
		require.Equal(t, "login@example.com", cfg.SMTP[0].Username)
	})

	for _, writer := range []string{"refresh", "reconnect"} {
		t.Run("stale "+writer+" cannot overwrite app-only conversion", func(t *testing.T) {
			record := create(t)
			appOnly := base
			appOnly.AuthType = imodels.AuthTypeOAuth2App
			appOnly.OAuth = &imodels.OAuthConfig{
				Provider: "microsoft", TenantID: "new-tenant", ClientID: "new-client", ClientSecret: "app-secret",
			}
			raw, err := json.Marshal(appOnly)
			require.NoError(t, err)
			encrypted, err := mgr.encryptInboxConfig(raw)
			require.NoError(t, err)
			tx, err := db.Beginx()
			require.NoError(t, err)
			defer func() { _ = tx.Rollback() }()
			var id int
			require.NoError(t, tx.Stmtx(mgr.queries.LockInbox).Get(&id, record.ID))
			_, err = tx.Stmtx(mgr.queries.UpdateConfig).Exec(record.ID, encrypted)
			require.NoError(t, err)

			incoming := refreshed
			if writer == "reconnect" {
				incoming.ClientSecret = "reconnected-secret"
			}
			done := make(chan error, 1)
			go func() {
				done <- mgr.UpdateOAuthConfig(record.ID, base.AuthType, base.OAuth, &incoming, "")
			}()
			require.Eventually(t, func() bool {
				var waiting bool
				err := db.Get(&waiting, `SELECT EXISTS (
					SELECT 1 FROM pg_stat_activity WHERE datname = current_database()
					AND wait_event_type = 'Lock' AND query LIKE 'SELECT id FROM inboxes%'
				)`)
				require.NoError(t, err)
				return waiting
			}, 5*time.Second, 10*time.Millisecond, "stale writer must wait on the conversion's row lock")
			require.NoError(t, tx.Commit())
			select {
			case err := <-done:
				require.ErrorIs(t, err, ErrOAuthConfigChanged)
			case <-time.After(5 * time.Second):
				t.Fatal("stale writer did not finish after the conversion committed")
			}
			cfg := read(t, record.ID)
			require.True(t, cfg.IsAppOnly())
			require.Equal(t, appOnly.OAuth, cfg.OAuth)
			require.Empty(t, cfg.OAuth.AccessToken)
			require.Empty(t, cfg.OAuth.RefreshToken)
			require.True(t, cfg.OAuth.ExpiresAt.IsZero())
			require.ErrorIs(t, mgr.UpdateOAuthConfig(record.ID, appOnly.AuthType, appOnly.OAuth, &incoming, ""), ErrOAuthConfigChanged)
		})
	}

	t.Run("secret rotation rejects the old writer", func(t *testing.T) {
		record := create(t)
		rotated := refreshed
		rotated.ClientSecret = "rotated-secret"
		require.NoError(t, mgr.UpdateOAuthConfig(record.ID, base.AuthType, base.OAuth, &rotated, ""))
		require.ErrorIs(t, mgr.UpdateOAuthConfig(record.ID, base.AuthType, base.OAuth, &refreshed, ""), ErrOAuthConfigChanged)
		require.Equal(t, &rotated, read(t, record.ID).OAuth)
	})
}
