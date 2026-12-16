package email

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/stretchr/testify/require"
	"github.com/zerodha/logf"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

// stubAppOnlyTokens replaces the client credentials request for one test.
type stubAppOnlyTokens struct {
	mu     sync.Mutex
	calls  int
	token  string
	expiry time.Duration
	err    error
}

func (s *stubAppOnlyTokens) install(t *testing.T) {
	t.Helper()
	original := clientCredentialsToken
	clientCredentialsToken = func(_ context.Context, clientID, clientSecret, tenantID string) (*oauth2.Token, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.calls++
		if clientID != "app-id" || clientSecret != "s3cret" || tenantID != "contoso.onmicrosoft.com" {
			return nil, errors.New("unexpected credentials")
		}
		if s.err != nil {
			return nil, s.err
		}
		return &oauth2.Token{AccessToken: s.token, Expiry: time.Now().Add(s.expiry)}, nil
	}
	t.Cleanup(func() { clientCredentialsToken = original })
}

func (s *stubAppOnlyTokens) set(token string, expiry time.Duration, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token, s.expiry, s.err = token, expiry, err
}

func (s *stubAppOnlyTokens) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

type authStatusRecorder struct {
	mu       sync.Mutex
	statuses []bool
}

func (r *authStatusRecorder) record(_ int, ok bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.statuses = append(r.statuses, ok)
}

func (r *authStatusRecorder) last() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.statuses[len(r.statuses)-1]
}

func newAppOnlyEmail(t *testing.T, smtpCfg []imodels.SMTPConfig, status *authStatusRecorder) *Email {
	t.Helper()
	logger := logf.New(logf.Opts{Writer: io.Discard})
	e, err := New(nil, nil, Opts{
		ID: 7,
		Lo: &logger,
		Config: imodels.Config{
			AuthType: imodels.AuthTypeOAuth2App,
			From:     "shared@contoso.com",
			OAuth: &imodels.OAuthConfig{
				Provider: "microsoft", TenantID: "contoso.onmicrosoft.com", ClientID: "app-id", ClientSecret: "s3cret",
				AccessToken: "another-mailbox-token", RefreshToken: "stale-delegated-refresh-token", ExpiresAt: time.Now().Add(time.Hour),
			},
			SMTP: smtpCfg,
		},
		TokenRefreshCallback: func(int, *imodels.OAuthConfig, *imodels.OAuthConfig) error {
			t.Error("app-only tokens must not be persisted")
			return nil
		},
		AuthStatusCallback: status.record,
	})
	require.NoError(t, err)
	t.Cleanup(func() { e.Close() })
	return e
}

func TestDelegatedRefreshRecoversAfterFailedSave(t *testing.T) {
	// Short expiries force each call to refresh using the latest token from the provider.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next := map[string]string{"A": "B", "B": "C", "C": "D"}[r.FormValue("refresh_token")]
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"access_token":%q,"refresh_token":%q,"expires_in":60}`, next, next)
	}))
	t.Cleanup(server.Close)
	original := google.Endpoint.TokenURL
	google.Endpoint.TokenURL = server.URL
	t.Cleanup(func() { google.Endpoint.TokenURL = original })

	logger := logf.New(logf.Opts{Writer: io.Discard})
	saved := &imodels.OAuthConfig{Provider: "google", ClientID: "client", ClientSecret: "secret", RefreshToken: "A"}
	e, err := New(nil /** store **/, nil /** userStore **/, Opts{
		Lo:     &logger,
		Config: imodels.Config{AuthType: imodels.AuthTypeOAuth2, OAuth: saved},
		TokenRefreshCallback: func(_ int, previous, updated *imodels.OAuthConfig) error {
			require.Equal(t, saved, previous)
			if updated.RefreshToken == "B" {
				return errors.New("database unavailable")
			}
			saved = updated
			return nil
		},
	})
	require.NoError(t, err)
	t.Cleanup(func() { e.Close() })

	for _, want := range []struct{ active, stored string }{{"B", "A"}, {"C", "C"}, {"D", "D"}} {
		current, refreshed, err := e.refreshOAuthIfNeeded()
		require.NoError(t, err)
		require.True(t, refreshed)
		require.Equal(t, want.active, current.AccessToken)
		require.Equal(t, want.stored, saved.RefreshToken)
	}
}

func TestAppOnlyTokenLifecycle(t *testing.T) {
	tokens := &stubAppOnlyTokens{}
	tokens.install(t)
	tokens.set("first", time.Hour, nil)
	status := &authStatusRecorder{}
	smtpCfg := []imodels.SMTPConfig{{Host: "smtp.office365.com", Port: 587, TLSType: "starttls", Username: "shared@contoso.com", MaxConns: 1}}

	e := newAppOnlyEmail(t, smtpCfg, status)
	require.Zero(t, tokens.count(), "initializing an inbox must not contact Microsoft")
	require.Empty(t, e.smtpPools)

	cfg, refreshed, err := e.refreshOAuthIfNeeded()
	require.NoError(t, err)
	require.True(t, refreshed)
	require.Equal(t, "first", cfg.AccessToken)
	require.True(t, status.last())

	cfg, refreshed, err = e.refreshOAuthIfNeeded()
	require.NoError(t, err)
	require.False(t, refreshed)
	require.Equal(t, "first", cfg.AccessToken)
	require.Equal(t, 1, tokens.count(), "valid token reused")

	e.oauthMu.Lock()
	e.oauth.ExpiresAt = time.Now().Add(2 * time.Minute)
	e.oauthMu.Unlock()
	tokens.set("second", time.Hour, nil)
	cfg, refreshed, err = e.refreshOAuthIfNeeded()
	require.NoError(t, err)
	require.True(t, refreshed)
	require.Equal(t, "second", cfg.AccessToken)
	require.Empty(t, cfg.RefreshToken)
	require.Equal(t, 2, tokens.count(), "token renewed inside the expiry window")

	e.oauthMu.Lock()
	e.oauth.ExpiresAt = time.Now()
	e.oauthMu.Unlock()
	tokens.set("", 0, &oauth2.RetrieveError{ErrorCode: "invalid_client", ErrorDescription: "AADSTS7000215: Invalid client secret provided."})
	_, _, err = e.refreshOAuthIfNeeded()
	require.ErrorContains(t, err, "AADSTS7000215")
	require.False(t, status.last())

	tokens.set("third", time.Hour, nil)
	cfg, _, err = e.refreshOAuthIfNeeded()
	require.NoError(t, err)
	require.Equal(t, "third", cfg.AccessToken)
	require.True(t, status.last())
}

func TestAppOnlyFirstTokenFailure(t *testing.T) {
	tokens := &stubAppOnlyTokens{}
	tokens.install(t)
	tokens.set("", 0, errors.New("network unreachable"))
	status := &authStatusRecorder{}
	smtpCfg := []imodels.SMTPConfig{{Host: "smtp.office365.com", Port: 587, TLSType: "starttls", Username: "shared@contoso.com", MaxConns: 1}}

	e := newAppOnlyEmail(t, smtpCfg, status)
	_, _, err := e.refreshOAuthIfNeeded()
	require.Error(t, err)
	require.Equal(t, 1, tokens.count())
	require.Empty(t, e.smtpPools, "no pool without a token")
	require.False(t, status.last())
}

func TestAppOnlyRuntimeErrorsAreSafe(t *testing.T) {
	tokens := &stubAppOnlyTokens{}
	tokens.install(t)
	e := newAppOnlyEmail(t, nil, &authStatusRecorder{})
	var logs bytes.Buffer
	logger := logf.New(logf.Opts{Writer: &logs})
	e.lo = &logger
	tokens.set("", 0, &oauth2.RetrieveError{
		ErrorCode: "invalid_client", ErrorDescription: "AADSTS7000215: reflected-secret",
		Body: []byte(`{"access_token":"reflected-token"}`),
	})
	_, _, err := e.refreshOAuthIfNeeded()
	require.ErrorContains(t, err, "AADSTS7000215")
	require.NotEmpty(t, logs.String())
	require.NotContains(t, err.Error()+logs.String(), "reflected-")
}

func TestRefreshOAuthConfigRejectsAppOnly(t *testing.T) {
	_, err := RefreshOAuthConfig(imodels.Config{
		AuthType: imodels.AuthTypeOAuth2App,
		OAuth:    &imodels.OAuthConfig{Provider: "microsoft", RefreshToken: "stale-delegated-token"},
	})
	require.ErrorContains(t, err, "delegated OAuth config required")
	_, err = RefreshOAuthConfig(imodels.Config{AuthType: imodels.AuthTypeOAuth2})
	require.ErrorContains(t, err, "delegated OAuth config required")
}
