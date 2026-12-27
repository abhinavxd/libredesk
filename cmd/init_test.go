package main

import (
	"encoding/json"
	"fmt"
	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"reflect"
	"testing"

	hcmodels "github.com/abhinavxd/libredesk/internal/helpcenter/models"
	imodels "github.com/abhinavxd/libredesk/internal/inbox/models"
	"github.com/knadh/koanf/v2"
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

func TestPortalAuthRateOverrideKeepsDefaultEnabled(t *testing.T) {
	original := ko
	t.Cleanup(func() { ko = original })
	mr := miniredis.RunT(t)
	rd := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { rd.Close() })
	for _, tc := range []struct {
		name    string
		enabled *bool
		limited bool
	}{
		{"rate only", nil, true}, {"explicit enabled", new(true), true}, {"explicit disabled", new(false), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mr.FlushAll()
			ko = koanf.New(".")
			for key, value := range map[string]any{"app.log_level": "error", "app.env": "test"} {
				if err := ko.Set(key, value); err != nil {
					t.Fatal(err)
				}
			}
			if err := ko.Set("rate_limit.portal_auth.requests_per_minute", 1); err != nil {
				t.Fatal(err)
			}
			if tc.enabled != nil {
				if err := ko.Set("rate_limit.portal_auth.enabled", *tc.enabled); err != nil {
					t.Fatal(err)
				}
			}
			limiter := initRateLimit(rd, "" /** client_ip_header **/)
			r := request("http://localhost/portal/code")
			r.RequestCtx.Init2(nil /** conn **/, nil /** logger **/, false /** reduce_memory_usage **/)
			if err := limiter.Check(r.RequestCtx, "portal_auth"); err != nil {
				t.Fatalf("first request: %v", err)
			}
			if err := limiter.Check(r.RequestCtx, "portal_auth"); (err != nil) != tc.limited {
				t.Fatalf("second request error = %v, want limited %v", err, tc.limited)
			}
		})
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
