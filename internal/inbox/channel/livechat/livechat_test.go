package livechat

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/conversation/models"
	camodels "github.com/abhinavxd/libredesk/internal/custom_attribute/models"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

func TestResolvePreChatFormFallsBackToLegacyValues(t *testing.T) {
	var config Config
	if err := json.Unmarshal([]byte(`{
		"prechat_form":{
			"enabled":true,
			"title":"Before we start",
			"fields":[{"key":"email","label":"Email"}]
		}
	}`), &config); err != nil {
		t.Fatal(err)
	}

	for _, isVisitor := range []bool{true, false} {
		resolved := config.ResolvePreChatForm(isVisitor)
		if !resolved.PreChatForm.Enabled || resolved.PreChatForm.Title != "Before we start" {
			t.Fatalf("resolved pre-chat form = %+v", resolved.PreChatForm)
		}
		if len(resolved.PreChatForm.Fields) != 1 || resolved.PreChatForm.Fields[0].Key != "email" {
			t.Fatalf("resolved fields = %+v", resolved.PreChatForm.Fields)
		}
	}
}

func TestResolvePreChatFormUsesAudienceValues(t *testing.T) {
	var config Config
	if err := json.Unmarshal([]byte(`{
		"prechat_form":{
			"enabled":true,
			"title":"Legacy title",
			"fields":[{"key":"email"}],
			"visitors":{"enabled":true,"title":"Choose a plan","fields":[{"key":"plan"}]},
			"users":{"enabled":false,"title":"What is the issue?","fields":[]}
		}
	}`), &config); err != nil {
		t.Fatal(err)
	}

	visitor := config.ResolvePreChatForm(true)
	if !visitor.PreChatForm.Enabled || visitor.PreChatForm.Title != "Choose a plan" {
		t.Fatalf("visitor pre-chat form = %+v", visitor.PreChatForm)
	}
	if len(visitor.PreChatForm.Fields) != 1 || visitor.PreChatForm.Fields[0].Key != "plan" {
		t.Fatalf("visitor fields = %+v", visitor.PreChatForm.Fields)
	}
	user := config.ResolvePreChatForm(false)
	if user.PreChatForm.Enabled || user.PreChatForm.Title != "What is the issue?" {
		t.Fatalf("user pre-chat form = %+v", user.PreChatForm)
	}
	if user.PreChatForm.Fields == nil || len(user.PreChatForm.Fields) != 0 {
		t.Fatalf("user fields = %+v", user.PreChatForm.Fields)
	}
}

func TestResolveHandoffFormNameAndEmail(t *testing.T) {
	config := Config{PreChatForm: PreChatFormConfig{
		Enabled: true, HandoffOnly: true,
		Fields: []PreChatFormField{
			{Key: "name", Enabled: true, IsDefault: true},
			{Key: "email", Enabled: true, IsDefault: true},
		},
	}}
	for _, tc := range []struct{ kind, first, last, externalID, email, want string }{
		{"visitor", "Visitor", "", "", "", "name,email"},
		{"visitor", "Known", "", "", "", "email"},
		{"visitor", "Sam", "", "", "sam@example.com", "name"},
		{"contact", "Visitor", "", "", "sam@example.com", "name"},
		{"contact", "Sam", "", "", "sam@example.com", "name"},
		{"contact", "Sam", "Smith", "", "sam@example.com", ""},
		{"contact", "Sam", "", "customer", "sam@example.com", ""},
		{"contact", "Known", "", "customer", "", ""},
	} {
		conv := models.Conversation{Contact: models.ConversationContact{
			Type: tc.kind, FirstName: tc.first, LastName: tc.last,
			Email: null.NewString(tc.email, tc.email != ""), ExternalUserID: null.NewString(tc.externalID, tc.externalID != ""),
		}}
		var keys []string
		for _, field := range config.ResolveHandoffForm(conv, nil /** getAttribute **/).PreChatForm.Fields {
			keys = append(keys, field.Key)
		}
		if got := strings.Join(keys, ","); got != tc.want {
			t.Errorf("%+v got %q", tc, got)
		}
	}
}

func TestResolveHandoffFormCustomAttributes(t *testing.T) {
	config := Config{PreChatForm: PreChatFormConfig{
		Enabled: true, HandoffOnly: true,
		Fields: []PreChatFormField{
			{Key: "plan", Enabled: true, CustomAttributeID: 1},
			{Key: "count", Enabled: true, CustomAttributeID: 2},
			{Key: "consent", Enabled: true, CustomAttributeID: 3},
			{Key: "topic", Enabled: true, CustomAttributeID: 4},
			{Key: "disabled", Enabled: false, CustomAttributeID: 5},
		},
	}}
	getAttribute := func(id int) (camodels.CustomAttribute, error) {
		if id == 4 {
			return camodels.CustomAttribute{AppliesTo: "conversation", Name: "Topic", DataType: "text"}, nil
		}
		return camodels.CustomAttribute{AppliesTo: "contact"}, nil
	}
	conv := models.Conversation{CustomAttributes: json.RawMessage(`{"topic":"  "}`)}
	conv.Contact.Type = "visitor"
	conv.Contact.CustomAttributes = json.RawMessage(`{"plan":"pro","count":0,"consent":false,"topic":"old"}`)
	fields := config.ResolveHandoffForm(conv, getAttribute).PreChatForm.Fields
	if len(fields) != 1 || fields[0].Key != "topic" || fields[0].Label != "Topic" {
		t.Fatalf("missing conversation field = %+v", fields)
	}
	conv.CustomAttributes = json.RawMessage(`{"topic":"billing"}`)
	if got := config.ResolveHandoffForm(conv, getAttribute).PreChatForm.Fields; len(got) != 0 {
		t.Fatalf("all fields filled, got %+v", got)
	}
}

func TestUnmarshalFillsBrandingFromLegacyConfig(t *testing.T) {
	legacy := []byte(`{
		"dark_mode":true,
		"colors":{"primary":"#2563eb"},
		"logo_url":"https://example.com/a.png",
		"launcher":{"position":"right","logo_url":"https://example.com/l.png","color":"#000000","spacing":{"side":20,"bottom":20}},
		"home_screen":{"header_text_color":"black","background":{"type":"solid","color":"#ffffff"},"fade_background":true}
	}`)

	var config Config
	if err := json.Unmarshal(legacy, &config); err != nil {
		t.Fatal(err)
	}

	if config.Theme != ThemeDark {
		t.Fatalf("theme = %q, want %q", config.Theme, ThemeDark)
	}
	if config.Launcher.Position != "right" || config.Launcher.Spacing.Side != 20 {
		t.Fatalf("launcher layout = %+v", config.Launcher)
	}
	for name, branding := range map[string]Branding{"light": config.Branding.Light, "dark": config.Branding.Dark} {
		if branding.Colors.Primary != "#2563eb" {
			t.Fatalf("%s primary = %q", name, branding.Colors.Primary)
		}
		if branding.LogoURL != "https://example.com/a.png" {
			t.Fatalf("%s logo = %q", name, branding.LogoURL)
		}
		if branding.Launcher.LogoURL != "https://example.com/l.png" || branding.Launcher.Color != "#000000" {
			t.Fatalf("%s launcher branding = %+v", name, branding.Launcher)
		}
		if branding.HomeScreen.Background.Color != "#ffffff" || !branding.HomeScreen.FadeBackground {
			t.Fatalf("%s home screen = %+v", name, branding.HomeScreen)
		}
	}

	normalized, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	var response struct {
		Branding BrandingSet `json:"branding"`
	}
	if err := json.Unmarshal(normalized, &response); err != nil {
		t.Fatal(err)
	}
	if response.Branding.Light.LogoURL != "https://example.com/a.png" || response.Branding.Dark.LogoURL != "https://example.com/a.png" {
		t.Fatalf("response branding = %+v", response.Branding)
	}
}

func TestUnmarshalLegacyLightModeSetsLightTheme(t *testing.T) {
	var config Config
	if err := json.Unmarshal([]byte(`{"dark_mode":false,"colors":{"primary":"#2563eb"}}`), &config); err != nil {
		t.Fatal(err)
	}
	if config.Theme != ThemeLight {
		t.Fatalf("theme = %q, want %q", config.Theme, ThemeLight)
	}
}

func TestUnmarshalKeepsExplicitBranding(t *testing.T) {
	var config Config
	if err := json.Unmarshal([]byte(`{
		"theme":"system",
		"launcher":{"position":"left","spacing":{"side":10,"bottom":10}},
		"colors":{"primary":"#111111"},
		"branding":{
			"light":{"colors":{"primary":"#2563eb"}},
			"dark":{"colors":{"primary":"#60a5fa"}}
		}
	}`), &config); err != nil {
		t.Fatal(err)
	}
	if config.Theme != ThemeSystem {
		t.Fatalf("theme = %q, want %q", config.Theme, ThemeSystem)
	}
	if config.Branding.Light.Colors.Primary != "#2563eb" || config.Branding.Dark.Colors.Primary != "#60a5fa" {
		t.Fatalf("branding = %+v", config.Branding)
	}
}

func TestUnmarshalFillsEmptyListsAndCooldown(t *testing.T) {
	var config Config
	if err := json.Unmarshal([]byte(`{"brand_name":"Acme"}`), &config); err != nil {
		t.Fatal(err)
	}

	encoded, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"campaigns", "home_apps", "trusted_domains", "blocked_ips"} {
		if decoded[key] == nil {
			t.Fatalf("%s encoded as null", key)
		}
	}
	if config.Help.FeaturedIDs == nil || config.PreChatForm.Fields == nil {
		t.Fatalf("help featured ids = %v, prechat fields = %v", config.Help.FeaturedIDs, config.PreChatForm.Fields)
	}
	if config.Users.QuickReplies == nil || config.Visitors.QuickReplies == nil {
		t.Fatalf("audience quick replies = %v, %v", config.Users.QuickReplies, config.Visitors.QuickReplies)
	}
	if config.CampaignCooldown != DefaultCampaignCooldown {
		t.Fatalf("campaign cooldown = %q", config.CampaignCooldown)
	}
}

func TestUnmarshalLegacyCampaignCooldown(t *testing.T) {
	var config Config
	if err := json.Unmarshal([]byte(`{"campaign_cooldown_hours":12}`), &config); err != nil {
		t.Fatal(err)
	}
	if config.CampaignCooldown != "12h" {
		t.Fatalf("campaign cooldown = %q", config.CampaignCooldown)
	}

	if err := json.Unmarshal([]byte(`{"campaign_cooldown":"30m","campaign_cooldown_hours":12}`), &config); err != nil {
		t.Fatal(err)
	}
	if config.CampaignCooldown != "30m" {
		t.Fatalf("campaign cooldown = %q", config.CampaignCooldown)
	}
}

func TestUnmarshalFillsValuesAConfigWrittenOutsideTheFormLacks(t *testing.T) {
	var config Config
	if err := json.Unmarshal([]byte(`{"brand_name":"Acme","colors":{"primary":"#112233"},"launcher":{"position":"right"}}`), &config); err != nil {
		t.Fatal(err)
	}

	if config.SessionDuration != DefaultSessionDuration {
		t.Fatalf("session duration = %q", config.SessionDuration)
	}
	if config.Language != DefaultLanguage || config.FallbackLanguage != DefaultLanguage {
		t.Fatalf("language = %q, fallback = %q", config.Language, config.FallbackLanguage)
	}
	for theme, branding := range map[string]Branding{ThemeLight: config.Branding.Light, ThemeDark: config.Branding.Dark} {
		if branding.Launcher.Color != DefaultLauncherColor {
			t.Fatalf("%s launcher color = %q", theme, branding.Launcher.Color)
		}
		if branding.HomeScreen.Background.Type != BackgroundSolid {
			t.Fatalf("%s background type = %q", theme, branding.HomeScreen.Background.Type)
		}
		if branding.Colors.Primary != "#112233" {
			t.Fatalf("%s primary = %q", theme, branding.Colors.Primary)
		}
	}
	if config.Branding.Light.HomeScreen.HeaderTextColor != "black" {
		t.Fatalf("light header text = %q", config.Branding.Light.HomeScreen.HeaderTextColor)
	}
	if config.Branding.Dark.HomeScreen.HeaderTextColor != "white" {
		t.Fatalf("dark header text = %q", config.Branding.Dark.HomeScreen.HeaderTextColor)
	}
}

func TestLiveChatConnectedClients(t *testing.T) {
	lo := logf.New(logf.Opts{})
	lc, err := New(nil, nil, Opts{Lo: &lo})
	if err != nil {
		t.Fatal(err)
	}

	c1, err := lc.AddClient("u1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lc.AddClient("u1", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := lc.AddClient("u2", nil); err != nil {
		t.Fatal(err)
	}

	if got := lc.ConnectedClients(); got != 3 {
		t.Fatalf("ConnectedClients() = %d, want 3", got)
	}

	lc.RemoveClient(c1)
	if got := lc.ConnectedClients(); got != 2 {
		t.Fatalf("ConnectedClients() after remove = %d, want 2", got)
	}
}
