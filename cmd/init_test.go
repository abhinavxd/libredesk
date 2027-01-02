package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	hcmodels "github.com/abhinavxd/libredesk/internal/helpcenter/models"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/knadh/koanf/v2"
	"github.com/knadh/stuffbin"
	"github.com/stretchr/testify/require"
)

func TestInboxConfigCannotChangeAppPolicy(t *testing.T) {
	original := ko
	t.Cleanup(func() { ko = original })
	for _, channel := range []string{"livechat", "email"} {
		for _, allow := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/allow=%v", channel, allow), func(t *testing.T) {
				ko = koanf.New(".")
				for key, value := range map[string]any{
					"app.log_level": "error", "app.env": "dev", hcAppDomainCustomCodeKey: allow,
				} {
					if err := ko.Set(key, value); err != nil {
						t.Fatal(err)
					}
				}
				before := ko.Raw()
				for _, payload := range []string{
					`{"help_center":{"dangerously_allow_custom_code_on_app_domain":true}}`,
					`{"help_center":{"dangerously_allow_custom_code_on_app_domain":false}}`,
					`{"help_center.dangerously_allow_custom_code_on_app_domain":true}`,
					`{}`,
					`{`,
				} {
					record := imodels.Inbox{ID: 1, Channel: channel, Name: "Test", From: "support@example.com", Config: json.RawMessage(payload)}
					var err error
					if channel == "livechat" {
						_, err = initLiveChatInbox(record, nil /** msgStore **/, nil /** usrStore **/, nil /** signAvatarURL **/)
					} else {
						_, err = initEmailInbox(record, nil /** msgStore **/, nil /** usrStore **/, nil /** mgr **/, nil /** authStatusHook **/)
					}
					if (err != nil) != (payload == "{") {
						t.Fatalf("config %q: unexpected error %v", payload, err)
					}
					if !reflect.DeepEqual(ko.Raw(), before) {
						t.Fatalf("config %q changed application settings", payload)
					}
					app := newValidatorTestApp(t)
					if got := helpCenterCustomCodeAllowed(app, request(testAppBaseURL+"/hc/docs/en"), hcmodels.HelpCenter{Slug: "docs"}); got != allow {
						t.Fatalf("custom code allowed = %v, want startup policy %v", got, allow)
					}
				}
			})
		}
	}
}

func TestUnmarshalInboxConfigIsolatesInboxes(t *testing.T) {
	var delegated imodels.Config
	require.NoError(t, unmarshalInboxConfig(json.RawMessage(`{"auth_type":"oauth2","oauth":{"provider":"microsoft","access_token":"delegated-token","expires_at":"2099-01-01T00:00:00Z"},"smtp":[{"host":"smtp.office365.com","port":587}]}`), &delegated))
	require.Equal(t, "delegated-token", delegated.OAuth.AccessToken)

	var appOnly imodels.Config
	require.NoError(t, unmarshalInboxConfig(json.RawMessage(`{"auth_type":"oauth2_app","oauth":{"provider":"microsoft","client_id":"app"}}`), &appOnly))
	require.Equal(t, "app", appOnly.OAuth.ClientID)
	require.Empty(t, appOnly.OAuth.AccessToken, "keys missing from one inbox must not inherit another inbox's values")
	require.True(t, appOnly.OAuth.ExpiresAt.IsZero())
	require.Empty(t, appOnly.SMTP)

	require.False(t, ko.Exists("oauth"), "inbox config must not leak into app config")
}

func TestEmailLogoURL(t *testing.T) {
	fs, err := stuffbin.NewLocalFS("/", "../static:static")
	require.NoError(t, err)
	consts := &constants{AppBaseURL: "https://desk.example.com/"}
	funcs := getTmplFuncs(consts, nil /** i18n **/, fs)
	layout, err := stuffbin.ParseTemplates(funcs, fs, "/static/email-templates/base.html")
	require.NoError(t, err)
	for _, tt := range []struct{ logo, want string }{
		{"/uploads/logo", "https://desk.example.com/uploads/logo"},
		{"https://cdn.example.com/logo.png", "https://cdn.example.com/logo.png"},
	} {
		consts.LogoURL = tt.logo
		var header bytes.Buffer
		require.NoError(t, layout.ExecuteTemplate(&header, "header", nil /** data **/))
		require.Contains(t, header.String(), `src="`+tt.want+`"`)
		require.Equal(t, tt.logo, funcs["LogoURL"].(func() string)())
	}
}
