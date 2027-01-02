package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/inbox/channel/livechat"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/stretchr/testify/require"
	"github.com/zerodha/logf"
	"golang.org/x/oauth2"
)

type appOnlyTokenCall struct{ clientID, clientSecret, tenantID string }

func TestTrimInboxFieldsPreservesEmailOptions(t *testing.T) {
	for _, tt := range []struct {
		name, config, want string
	}{
		{name: "omitted", config: `{}`, want: "false"},
		{name: "enabled", config: `{"allow_auto_generated":true,"cc_on_automated_replies":true}`, want: "true"},
		{name: "disabled", config: `{"allow_auto_generated":false,"cc_on_automated_replies":false}`, want: "false"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			inb := imodels.Inbox{Channel: "email", Config: json.RawMessage(tt.config)}
			require.NoError(t, trimInboxFields(&inb, "" /** root **/))

			var trimmed map[string]json.RawMessage
			require.NoError(t, json.Unmarshal(inb.Config, &trimmed))
			require.Equal(t, tt.want, string(trimmed["allow_auto_generated"]))
			require.Equal(t, tt.want, string(trimmed["cc_on_automated_replies"]))
		})
	}
}

func TestTrimInboxFieldsPreservesWidgetLinks(t *testing.T) {
	root := "https://support.example.com"
	inb := imodels.Inbox{Channel: "livechat", Config: json.RawMessage(`{
		"branding": {"light": {"logo_url": "https://support.example.com/uploads/logo"}},
		"home_apps": [{"type":"announcement","image_url":"https://support.example.com/uploads/cover","url":"https://support.example.com/uploads/file"}]
	}`)}
	require.NoError(t, trimInboxFields(&inb, root))
	var cfg livechat.Config
	require.NoError(t, json.Unmarshal(inb.Config, &cfg))
	require.Equal(t, "/uploads/logo", cfg.Branding.Light.LogoURL)
	require.Equal(t, "/uploads/cover", cfg.HomeApps[0].ImageURL)
	require.Equal(t, root+"/uploads/file", cfg.HomeApps[0].URL)
}

func TestValidateQuickReplies(t *testing.T) {
	app := newValidatorTestApp(t)
	tests := []struct {
		name    string
		replies []string
		wantErr bool
	}{
		{name: "unicode limit", replies: []string{strings.Repeat("界", 120)}},
		{name: "unicode over limit", replies: []string{strings.Repeat("界", 121)}, wantErr: true},
		{name: "blank", replies: []string{"  "}, wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateQuickReplies(app, tc.replies)
			if (err != nil) != tc.wantErr {
				t.Fatalf("got error %v, want error %v", err, tc.wantErr)
			}
		})
	}
}

func TestValidateLiveChatSessionDuration(t *testing.T) {
	app := newValidatorTestApp(t)
	tests := []struct {
		name    string
		value   string
		wantErr bool
	}{
		{name: "legacy empty"},
		{name: "one hour", value: "1h"},
		{name: "one hour in minutes", value: "60m"},
		{name: "one hour in seconds", value: "3600s"},
		{name: "combined duration", value: "1h30m"},
		{name: "zero", value: "0", wantErr: true},
		{name: "below one hour", value: "59m59s", wantErr: true},
		{name: "below one hour in seconds", value: "3599s", wantErr: true},
		{name: "negative", value: "-1h", wantErr: true},
		{name: "invalid", value: "soon", wantErr: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := validateLiveChatSessionDuration(app, tc.value)
			if (err != nil) != tc.wantErr {
				t.Fatalf("got error %v, want error %v", err, tc.wantErr)
			}
		})
	}
}

func TestCheckAppOnlyCredentials(t *testing.T) {
	app := newValidatorTestApp(t)
	stored := appOnlyConfigJSON(t, imodels.AuthTypeOAuth2App, "tenant", "client", "stored-secret")

	t.Run("create checks the credentials", func(t *testing.T) {
		calls := stubAppOnlyTokenRequest(t, nil)
		require.NoError(t, checkAppOnlyCredentials(app, appOnlyConfigJSON(t, imodels.AuthTypeOAuth2App, "tenant", "client", "secret"), nil))
		require.Equal(t, []appOnlyTokenCall{{"client", "secret", "tenant"}}, *calls)
	})
	t.Run("rejected credentials fail the save", func(t *testing.T) {
		stubAppOnlyTokenRequest(t, &oauth2.RetrieveError{ErrorCode: "invalid_client", ErrorDescription: "AADSTS7000215: Invalid client secret provided.\r\nTrace ID: abc"})
		err := checkAppOnlyCredentials(app, appOnlyConfigJSON(t, imodels.AuthTypeOAuth2App, "tenant", "client", "wrong"), nil)
		require.ErrorContains(t, err, "AADSTS7000215: Invalid client secret.")
		require.NotContains(t, err.Error(), "Trace ID")
		require.NotContains(t, err.Error(), "wrong")
	})
	t.Run("unchanged update skips the check", func(t *testing.T) {
		calls := stubAppOnlyTokenRequest(t, errors.New("must not be called"))
		require.NoError(t, checkAppOnlyCredentials(app, appOnlyConfigJSON(t, imodels.AuthTypeOAuth2App, "tenant", "client", ""), stored))
		require.Empty(t, *calls)
	})
	t.Run("changed client uses the stored secret", func(t *testing.T) {
		calls := stubAppOnlyTokenRequest(t, nil)
		require.NoError(t, checkAppOnlyCredentials(app, appOnlyConfigJSON(t, imodels.AuthTypeOAuth2App, "tenant", "new-client", ""), stored))
		require.Equal(t, []appOnlyTokenCall{{"new-client", "stored-secret", "tenant"}}, *calls)
	})
	t.Run("switch from delegated is checked", func(t *testing.T) {
		calls := stubAppOnlyTokenRequest(t, nil)
		delegated := appOnlyConfigJSON(t, imodels.AuthTypeOAuth2, "tenant", "client", "stored-secret")
		require.NoError(t, checkAppOnlyCredentials(app, appOnlyConfigJSON(t, imodels.AuthTypeOAuth2App, "tenant", "client", ""), delegated))
		require.Len(t, *calls, 1)
	})
	t.Run("other auth types are not checked", func(t *testing.T) {
		calls := stubAppOnlyTokenRequest(t, errors.New("must not be called"))
		require.NoError(t, checkAppOnlyCredentials(app, appOnlyConfigJSON(t, imodels.AuthTypeOAuth2, "tenant", "client", "secret"), nil))
		require.NoError(t, checkAppOnlyCredentials(app, json.RawMessage(`{"auth_type":"password"}`), nil))
		require.Empty(t, *calls)
	})
}

func TestAppOnlyCredentialErrorsAreSafe(t *testing.T) {
	for _, providerErr := range []error{
		&oauth2.RetrieveError{ErrorCode: "invalid_client", ErrorDescription: "AADSTS7000215: reflected-secret", Body: []byte(`{"access_token":"reflected-token"}`)},
		&oauth2.RetrieveError{ErrorCode: "reflected-secret", ErrorDescription: "reflected-token"},
		&oauth2.RetrieveError{Body: []byte(`{"access_token":"reflected-token"}`)},
		fmt.Errorf("wrapped: %w", &oauth2.RetrieveError{ErrorDescription: "AADSTS90002: reflected-secret"}),
		errors.New("reflected-secret%2B and reflected-token"),
	} {
		app := newValidatorTestApp(t)
		var logs bytes.Buffer
		lo := logf.New(logf.Opts{Writer: &logs})
		app.lo = &lo
		stubAppOnlyTokenRequest(t, providerErr)
		err := checkAppOnlyCredentials(app, appOnlyConfigJSON(t, imodels.AuthTypeOAuth2App, "tenant", "client", "reflected-secret"), nil)
		require.Error(t, err)
		require.NotEmpty(t, logs.String())
		require.NotContains(t, err.Error()+logs.String(), "reflected-")
	}
}

func TestIsAppOnlyInbox(t *testing.T) {
	email := func(cfg string) imodels.Inbox { return imodels.Inbox{Channel: "email", Config: json.RawMessage(cfg)} }
	require.True(t, isAppOnlyInbox(email(`{"auth_type":"oauth2_app"}`)))
	require.False(t, isAppOnlyInbox(email(`{"auth_type":"oauth2"}`)))
	require.False(t, isAppOnlyInbox(email(`not json`)))
	require.False(t, isAppOnlyInbox(imodels.Inbox{Channel: "livechat", Config: json.RawMessage(`{"auth_type":"oauth2_app"}`)}))
}

func stubAppOnlyTokenRequest(t *testing.T, err error) *[]appOnlyTokenCall {
	t.Helper()
	var calls []appOnlyTokenCall
	original := requestAppOnlyToken
	requestAppOnlyToken = func(_ context.Context, clientID, clientSecret, tenantID string) (*oauth2.Token, error) {
		calls = append(calls, appOnlyTokenCall{clientID, clientSecret, tenantID})
		if err != nil {
			return nil, err
		}
		return &oauth2.Token{AccessToken: "token"}, nil
	}
	t.Cleanup(func() { requestAppOnlyToken = original })
	return &calls
}

func appOnlyConfigJSON(t *testing.T, authType, tenantID, clientID, secret string) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(imodels.Config{
		AuthType: authType,
		OAuth:    &imodels.OAuthConfig{Provider: "microsoft", TenantID: tenantID, ClientID: clientID, ClientSecret: secret},
	})
	require.NoError(t, err)
	return b
}
