package activitylog

import (
	"fmt"
	"strings"
	"testing"

	"github.com/abhinavxd/libredesk/internal/activity_log/models"
	"github.com/abhinavxd/libredesk/internal/migrations"
	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zerodha/logf"
)

func newTestChanges(t *testing.T) *Changes {
	m := &Manager{i18n: testutil.NewI18n(t)}
	return m.NewChanges()
}

func TestChangesSkipsUnchangedFields(t *testing.T) {
	c := newTestChanges(t)
	c.Value("Host", "imap.gmail.com", "imap.gmail.com")
	c.Int("Port", 993, 993)
	c.Bool("Enabled", true, true)
	c.Secret("Password", "hunter2", "hunter2")
	c.List("Roles", []string{"Agent", "Admin"}, []string{"Admin", "Agent"})
	assert.True(t, c.Empty())
	assert.Equal(t, "", c.String())
}

func TestChangesValue(t *testing.T) {
	c := newTestChanges(t)
	c.Value("IMAP host", "imap.gmail.com", "outlook.office365.com")
	c.Value("Root URL", "", "https://help.example.com")
	assert.Equal(t, "IMAP host imap.gmail.com -> outlook.office365.com; Root URL None -> https://help.example.com", c.String())
}

func TestChangesBool(t *testing.T) {
	c := newTestChanges(t)
	c.Bool("CSAT", true, false)
	c.Bool("Enabled", false, true)
	assert.Equal(t, "CSAT turned off; Enabled turned on", c.String())
}

func TestChangesSecretNeverWritesValues(t *testing.T) {
	c := newTestChanges(t)
	c.Secret("SMTP password", "old-secret-value", "new-secret-value")
	c.SecretChanged("API key", false)
	assert.Equal(t, "SMTP password changed", c.String())
	assert.NotContains(t, c.String(), "secret-value")
}

func TestChangesList(t *testing.T) {
	cases := []struct {
		name   string
		before []string
		after  []string
		want   string
	}{
		{"added and removed", []string{"Agent"}, []string{"Admin"}, "Roles added Admin, removed Agent"},
		{"added only", []string{"Agent"}, []string{"Agent", "Admin", "Admin"}, "Roles added Admin"},
		{"removed only", []string{"Agent", "Admin"}, nil, "Roles removed Agent, Admin"},
		{"duplicates in old list", []string{"Agent", "Agent"}, []string{}, "Roles removed Agent"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newTestChanges(t)
			c.List("Roles", tc.before, tc.after)
			assert.Equal(t, tc.want, c.String())
		})
	}
}

func TestRedactURL(t *testing.T) {
	assert.Equal(t, "https://hooks.slack.com", RedactURL("https://user:pass@hooks.slack.com/services/T0/B0/secret?token=abc"))
	assert.Equal(t, "", RedactURL("not a url"))
}

func TestChangesURL(t *testing.T) {
	c := newTestChanges(t)
	c.URL("URL", "https://a.example.com/x?token=1", "https://b.example.com/y?token=2")
	c.URL("Base URL", "https://a.example.com/x?token=1", "https://a.example.com/x?token=2")
	c.URL("Provider URL", "https://same.example.com", "https://same.example.com")
	assert.Equal(t, "URL https://a.example.com -> https://b.example.com; Base URL changed", c.String())
	assert.NotContains(t, c.String(), "token")
}

func TestChangesTruncatesLongValues(t *testing.T) {
	c := newTestChanges(t)
	long := strings.Repeat("é", maxChangeValueLen+20)
	c.Value("Action", "short", long)
	c.List("Actions", nil, []string{long})
	want := strings.Repeat("é", maxChangeValueLen) + "..."
	assert.Equal(t, "Action short -> "+want+"; Actions added "+want, c.String())
}

func TestRecordStoresEveryNewActivityType(t *testing.T) {
	db := testutil.NewDB(t, "activity_log_record")
	// The migration must also run cleanly on a database that already has every value.
	require.NoError(t, migrations.V2_11_0_RC2(db, nil /** fs **/, nil /** ko **/))

	lo := logf.New(logf.Opts{})
	m, err := New(Opts{DB: db, Lo: &lo, I18n: testutil.NewI18n(t)})
	require.NoError(t, err)

	types := []string{
		models.AgentCreated, models.AgentsImported, models.AgentUpdated, models.AgentDeleted,
		models.AgentAPIKeyGenerated, models.AgentAPIKeyRevoked, models.RoleDeleted, models.OIDCUpdated,
		models.InboxUpdated, models.InboxDeleted, models.AutomationRuleUpdated, models.AutomationRuleDeleted,
		models.SLAUpdated, models.SLADeleted, models.BusinessHoursUpdated, models.SettingsUpdated,
		models.WebhookCreated, models.WebhookUpdated, models.AISettingsUpdated, models.AIToolCreated,
		models.AIToolUpdated, models.PrivateNoteDeleted, models.ContactBlocked,
	}
	var actorID int
	require.NoError(t, db.Get(&actorID, `INSERT INTO users (type, first_name, email) VALUES ('agent', 'Admin', 'admin@example.com') RETURNING id`))
	actor := Actor{ID: actorID, Email: "admin@example.com", IP: "127.0.0.1"}
	for _, typ := range types {
		m.Record(typ, actor, models.TargetInbox, 3, "activityLog.inboxUpdated", "name", "Support", "id", "#3", "changes", "Name Old -> Support")
	}

	var count int
	require.NoError(t, db.Get(&count, `SELECT COUNT(DISTINCT activity_type) FROM activity_logs`))
	assert.Equal(t, len(types), count)

	var description string
	require.NoError(t, db.Get(&description, `SELECT activity_description FROM activity_logs LIMIT 1`))
	assert.Equal(t, fmt.Sprintf("admin@example.com (#%d) changed inbox Support (#3): Name Old -> Support", actorID), description)
}

func TestGetAllCountsEveryMatchingActivity(t *testing.T) {
	db := testutil.NewDB(t, "activity_log_count")
	lo := logf.New(logf.Opts{})
	m, err := New(Opts{DB: db, Lo: &lo, I18n: testutil.NewI18n(t)})
	require.NoError(t, err)

	var actorID int
	require.NoError(t, db.Get(&actorID, `INSERT INTO users (type, first_name, email) VALUES ('agent', 'Admin', 'admin@example.com') RETURNING id`))
	db.MustExec(`INSERT INTO activity_logs (activity_type, activity_description, actor_id, target_model_type, target_model_id, ip)
		SELECT 'agent_login', 'login', $1::int, 'user', $1::bigint, '127.0.0.1' FROM generate_series(1, 25000)`, actorID)
	db.MustExec(`INSERT INTO activity_logs (activity_type, activity_description, actor_id, target_model_type, target_model_id, ip)
		SELECT 'inbox_updated', 'inbox', $1::int, 'inbox', 3, '127.0.0.1' FROM generate_series(1, 3)`, actorID)

	logs, total, err := m.GetAll("desc", "activity_logs.created_at", "" /** filters **/, 501, 50, "UTC")
	require.NoError(t, err)
	assert.Len(t, logs, 3)
	assert.Equal(t, 25003, total)

	filter := `[{"model":"activity_logs","field":"activity_type","operator":"equals","value":"agent_login"}]`
	logs, total, err = m.GetAll("asc", "activity_logs.created_at", filter, 251, 50, "UTC")
	require.NoError(t, err)
	assert.Len(t, logs, 50)
	assert.Equal(t, 25000, total)

	filter = `[{"model":"activity_logs","field":"activity_type","operator":"equals","value":"inbox_updated"}]`
	logs, total, err = m.GetAll("desc", "activity_logs.created_at", filter, 1, 2, "UTC")
	require.NoError(t, err)
	assert.Len(t, logs, 2)
	assert.Equal(t, 3, total)
}

func TestActivityPreservesLiteralPlaceholders(t *testing.T) {
	c := newTestChanges(t)
	c.Value("Template", "{{name}}", "{actorEmail} {field} {old}")
	description := formatActivity(c.i18n, "activityLog.inboxUpdated", "actorEmail", "admin@example.com", "name", "Help", "id", "#1", "actorId", "#2", "changes", c.String())
	assert.Contains(t, description, "{{name}}")
	assert.Contains(t, description, "{actorEmail} {field} {old}")
	assert.Contains(t, description, "admin@example.com")
}
