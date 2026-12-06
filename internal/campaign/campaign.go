// Package campaign sends an approved WhatsApp template to the contacts of a segment: it keeps
// the campaigns, takes a snapshot of the audience when a campaign starts, hands out recipients
// to the send worker at the campaign's pace and reports what happened to each message.
package campaign

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/abhinavxd/libredesk/internal/audience"
	amodels "github.com/abhinavxd/libredesk/internal/audience/models"
	"github.com/abhinavxd/libredesk/internal/campaign/models"
	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/envelope"
	wtmodels "github.com/abhinavxd/libredesk/internal/whatsapp/template/models"
	"github.com/jmoiron/sqlx"
	"github.com/knadh/go-i18n"
	"github.com/volatiletech/null/v9"
	"github.com/zerodha/logf"
)

//go:embed queries.sql
var efs embed.FS

const (
	// audienceTimeout bounds the snapshot of a segment into recipients.
	audienceTimeout = 5 * time.Minute
	// queryTimeout bounds report queries.
	queryTimeout = 30 * time.Second
	// DefaultRate is the default number of messages per minute.
	DefaultRate = 60
	// MaxRate is the fastest pace a campaign may have.
	MaxRate = 600
)

// TemplateStore reads WhatsApp templates.
type TemplateStore interface {
	GetByID(id int) (wtmodels.Template, error)
}

// Manager handles campaigns and their recipients.
type Manager struct {
	db        *sqlx.DB
	q         queries
	lo        *logf.Logger
	i18n      *i18n.I18n
	templates TemplateStore
}

// Opts holds the dependencies of the Manager.
type Opts struct {
	DB        *sqlx.DB
	Lo        *logf.Logger
	I18n      *i18n.I18n
	Templates TemplateStore
}

type queries struct {
	GetCampaigns                *sqlx.Stmt `query:"get-campaigns"`
	InsertCampaign              *sqlx.Stmt `query:"insert-campaign"`
	UpdateCampaign              *sqlx.Stmt `query:"update-campaign"`
	DeleteCampaign              *sqlx.Stmt `query:"delete-campaign"`
	ScheduleCampaign            *sqlx.Stmt `query:"schedule-campaign"`
	UnscheduleCampaign          *sqlx.Stmt `query:"unschedule-campaign"`
	PauseCampaign               *sqlx.Stmt `query:"pause-campaign"`
	ResumeCampaign              *sqlx.Stmt `query:"resume-campaign"`
	CancelCampaign              string     `query:"cancel-campaign"`
	SkipPendingRecipients       string     `query:"skip-pending-recipients"`
	StartDueCampaigns           *sqlx.Stmt `query:"start-due-campaigns"`
	GetCampaignsWithoutAudience *sqlx.Stmt `query:"get-campaigns-without-audience"`
	SetAudienceReady            *sqlx.Stmt `query:"set-audience-ready"`
	GetDueCampaigns             *sqlx.Stmt `query:"get-due-campaigns"`
	ClaimSendSlot               *sqlx.Stmt `query:"claim-send-slot"`
	ClaimRecipients             *sqlx.Stmt `query:"claim-recipients"`
	MarkRecipientQueued         *sqlx.Stmt `query:"mark-recipient-queued"`
	MarkRecipient               *sqlx.Stmt `query:"mark-recipient"`
	ReleaseRecipient            *sqlx.Stmt `query:"release-recipient"`
	FinishCampaignIfDone        *sqlx.Stmt `query:"finish-campaign-if-done"`
	FailStaleSends              *sqlx.Stmt `query:"fail-stale-sends"`
	GetContact                  *sqlx.Stmt `query:"get-contact"`
	GetRecentConversation       *sqlx.Stmt `query:"get-recent-conversation"`
}

// New returns a Manager.
func New(opts Opts) (*Manager, error) {
	var q queries
	if err := dbutil.ScanSQLFile("queries.sql", &q, opts.DB, efs); err != nil {
		return nil, err
	}
	return &Manager{db: opts.DB, q: q, lo: opts.Lo, i18n: opts.I18n, templates: opts.Templates}, nil
}

func (m *Manager) internalError(msg string, err error, kv ...any) error {
	m.lo.Error(msg, append(kv, "error", err)...)
	return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
}

func (m *Manager) inputError(key string, kv ...string) error {
	if len(kv) > 0 {
		return envelope.NewError(envelope.InputError, m.i18n.Ts(key, kv...), nil)
	}
	return envelope.NewError(envelope.InputError, m.i18n.T(key), nil)
}

func (m *Manager) notFound() error {
	return envelope.NewError(envelope.NotFoundError, m.i18n.T("campaign.error.notFound"), nil)
}

func (m *Manager) wrongStatus() error {
	return envelope.NewError(envelope.ConflictError, m.i18n.T("campaign.error.wrongStatus"), nil)
}

// GetAll returns every campaign, newest first.
func (m *Manager) GetAll() ([]models.Campaign, error) {
	out := []models.Campaign{}
	if err := m.q.GetCampaigns.Select(&out, 0); err != nil {
		return nil, m.internalError("error fetching campaigns", err)
	}
	return out, nil
}

// Get returns one campaign.
func (m *Manager) Get(id int) (models.Campaign, error) {
	var out []models.Campaign
	if err := m.q.GetCampaigns.Select(&out, id); err != nil {
		return models.Campaign{}, m.internalError("error fetching campaign", err, "id", id)
	}
	if len(out) == 0 || id <= 0 {
		return models.Campaign{}, m.notFound()
	}
	return out[0], nil
}

// validate checks a campaign's fields and its template, and keeps only the template's
// parameters.
func (m *Manager) validate(c *models.Campaign) error {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" || utf8.RuneCountInString(c.Name) > 140 {
		return m.inputError("campaign.error.nameRequired")
	}
	if c.InboxID <= 0 {
		return m.inputError("campaign.error.inboxRequired")
	}
	if c.SegmentID.Int <= 0 {
		return m.inputError("campaign.error.segmentRequired")
	}
	if c.TemplateID.Int <= 0 {
		return m.inputError("campaign.error.templateRequired")
	}
	switch c.ConsentMode {
	case "":
		c.ConsentMode = models.ConsentModeGranted
	case models.ConsentModeGranted, models.ConsentModeNotRevoked:
	default:
		return m.inputError("campaign.error.invalidConsentMode")
	}
	if c.RatePerMinute == 0 {
		c.RatePerMinute = DefaultRate
	}
	if c.RatePerMinute < 1 || c.RatePerMinute > MaxRate {
		return m.inputError("campaign.error.invalidRate", "max", "600")
	}
	t, err := m.templates.GetByID(c.TemplateID.Int)
	if err != nil {
		return err
	}
	if t.InboxID != c.InboxID {
		return m.inputError("conversation.whatsapp.error.templateWrongInbox")
	}
	params, err := ValidateParams(t, c.TemplateParams)
	if err != nil {
		var pe ParamError
		if errors.As(err, &pe) && pe.Kind == "unknown_variable" {
			return m.inputError("campaign.error.unknownVariable", "variable", pe.Variable)
		}
		if errors.As(err, &pe) && pe.Kind == "too_long" {
			return m.inputError("campaign.error.paramTooLong", "param", pe.Key)
		}
		return m.inputError("campaign.error.paramRequired", "param", pe.Key)
	}
	c.TemplateParams = params
	return nil
}

func (m *Manager) saveError(err error, msg string) error {
	if dbutil.IsForeignKeyError(err) {
		return m.inputError("campaign.error.missingReference")
	}
	return m.internalError(msg, err)
}

// Create stores a draft campaign.
func (m *Manager) Create(c models.Campaign, actorID int) (models.Campaign, error) {
	if err := m.validate(&c); err != nil {
		return models.Campaign{}, err
	}
	var id int
	if err := m.q.InsertCampaign.Get(&id, c.Name, c.InboxID, c.SegmentID, c.TemplateID, c.TemplateParams,
		c.ConsentMode, c.RatePerMinute, null.NewInt(actorID, actorID > 0)); err != nil {
		return models.Campaign{}, m.saveError(err, "error inserting campaign")
	}
	return m.Get(id)
}

// Update changes a draft campaign.
func (m *Manager) Update(id int, c models.Campaign) (models.Campaign, error) {
	if err := m.validate(&c); err != nil {
		return models.Campaign{}, err
	}
	res, err := m.q.UpdateCampaign.Exec(id, c.Name, c.InboxID, c.SegmentID, c.TemplateID, c.TemplateParams,
		c.ConsentMode, c.RatePerMinute)
	if err != nil {
		return models.Campaign{}, m.saveError(err, "error updating campaign")
	}
	if err := m.changed(id, res); err != nil {
		return models.Campaign{}, err
	}
	return m.Get(id)
}

// changed turns an UPDATE that touched no row into not found or wrong status.
func (m *Manager) changed(id int, res sql.Result) error {
	if n, err := res.RowsAffected(); err == nil && n > 0 {
		return nil
	}
	if _, err := m.Get(id); err != nil {
		return err
	}
	return m.wrongStatus()
}

// Delete removes a campaign that is a draft or has finished.
func (m *Manager) Delete(id int) error {
	res, err := m.q.DeleteCampaign.Exec(id)
	if err != nil {
		return m.internalError("error deleting campaign", err, "id", id)
	}
	return m.changed(id, res)
}

// Schedule queues a draft to start at "at", or right away when at is zero. Its template must
// be approved.
func (m *Manager) Schedule(id int, at time.Time) (models.Campaign, error) {
	c, err := m.Get(id)
	if err != nil {
		return c, err
	}
	if c.Status != models.StatusDraft {
		return c, m.wrongStatus()
	}
	if err := m.checkSendable(c); err != nil {
		return c, err
	}
	if at.IsZero() {
		at = time.Now()
	} else if at.Before(time.Now().Add(-time.Minute)) {
		return c, m.inputError("campaign.error.scheduleInPast")
	}
	res, err := m.q.ScheduleCampaign.Exec(id, at)
	if err != nil {
		return c, m.internalError("error scheduling campaign", err, "id", id)
	}
	if err := m.changed(id, res); err != nil {
		return c, err
	}
	return m.Get(id)
}

// checkSendable checks what can change after a campaign is saved: its segment and its
// template, which Meta may pause or reject.
func (m *Manager) checkSendable(c models.Campaign) error {
	if !c.SegmentID.Valid {
		return m.inputError("campaign.error.segmentRequired")
	}
	if !c.TemplateID.Valid {
		return m.inputError("campaign.error.templateRequired")
	}
	t, err := m.templates.GetByID(c.TemplateID.Int)
	if err != nil {
		return err
	}
	if !strings.EqualFold(t.Status, wtmodels.StatusApproved) {
		return m.inputError("conversation.whatsapp.error.templateNotApproved", "status", t.Status)
	}
	if _, err := ValidateParams(t, c.TemplateParams); err != nil {
		return m.inputError("campaign.error.templateChanged")
	}
	return nil
}

// Unschedule turns a scheduled campaign back into a draft.
func (m *Manager) Unschedule(id int) (models.Campaign, error) {
	return m.transition(id, m.q.UnscheduleCampaign, "error unscheduling campaign")
}

// Pause stops a running campaign until it is resumed.
func (m *Manager) Pause(id int) (models.Campaign, error) {
	return m.transition(id, m.q.PauseCampaign, "error pausing campaign", "")
}

// Resume restarts a paused campaign, checking its template again.
func (m *Manager) Resume(id int) (models.Campaign, error) {
	c, err := m.Get(id)
	if err != nil {
		return c, err
	}
	if c.Status != models.StatusPaused {
		return c, m.wrongStatus()
	}
	if err := m.checkSendable(c); err != nil {
		return c, err
	}
	return m.transition(id, m.q.ResumeCampaign, "error resuming campaign")
}

func (m *Manager) transition(id int, stmt *sqlx.Stmt, msg string, args ...any) (models.Campaign, error) {
	res, err := stmt.Exec(append([]any{id}, args...)...)
	if err != nil {
		return models.Campaign{}, m.internalError(msg, err, "id", id)
	}
	if err := m.changed(id, res); err != nil {
		return models.Campaign{}, err
	}
	return m.Get(id)
}

// Cancel stops a campaign for good. Recipients not sent yet are skipped.
func (m *Manager) Cancel(id int) (models.Campaign, error) {
	tx, err := m.db.Beginx()
	if err != nil {
		return models.Campaign{}, m.internalError("error cancelling campaign", err, "id", id)
	}
	defer tx.Rollback()
	res, err := tx.Exec(m.q.CancelCampaign, id)
	if err != nil {
		return models.Campaign{}, m.internalError("error cancelling campaign", err, "id", id)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		tx.Rollback()
		return models.Campaign{}, m.changed(id, res)
	}
	if _, err := tx.Exec(m.q.SkipPendingRecipients, id, models.ReasonCancelled); err != nil {
		return models.Campaign{}, m.internalError("error cancelling campaign recipients", err, "id", id)
	}
	if err := tx.Commit(); err != nil {
		return models.Campaign{}, m.internalError("error cancelling campaign", err, "id", id)
	}
	return m.Get(id)
}

// PauseWithError pauses a running campaign that cannot go on, such as one whose template was
// rejected, and keeps the reason for the UI.
func (m *Manager) PauseWithError(id int, reason string) error {
	if utf8.RuneCountInString(reason) > 1000 {
		reason = string([]rune(reason)[:1000])
	}
	if _, err := m.q.PauseCampaign.Exec(id, reason); err != nil {
		return m.internalError("error pausing campaign", err, "id", id)
	}
	return nil
}

// ---- Audience ----

// audienceSQL selects a segment's contacts with their WhatsApp number, whether the campaign
// may send to them and, if not, why. The segment's arguments come after args.
func audienceSQL(rules amodels.Rules, consentMode string, args []any) (string, []any, error) {
	where, args, err := audience.FilterSQL(rules, args)
	if err != nil {
		return "", nil, err
	}
	noConsent := "u.marketing_consent <> 'granted'"
	if consentMode == models.ConsentModeNotRevoked {
		noConsent = "u.marketing_consent = 'revoked'"
	}
	query := `SELECT u.id AS contact_id, COALESCE(wa.identifier, '') AS wa_id,
		CASE WHEN wa.identifier IS NULL THEN '` + models.ReasonNoWhatsApp + `'
			WHEN u.marketing_consent = 'revoked' THEN '` + models.ReasonRevoked + `'
			WHEN ` + noConsent + ` THEN '` + models.ReasonNoConsent + `'
			ELSE '' END AS reason
		FROM users u
		LEFT JOIN LATERAL (SELECT ci.identifier FROM contact_channel_identities ci
			WHERE ci.contact_id = u.id AND ci.channel = 'whatsapp' ORDER BY ci.id LIMIT 1) wa ON TRUE
		WHERE ` + where
	return query, args, nil
}

// Reach counts who a campaign over rules would reach.
func (m *Manager) Reach(ctx context.Context, rules amodels.Rules, consentMode string) (models.Reach, error) {
	query, args, err := audienceSQL(rules, consentMode, nil)
	if err != nil {
		return models.Reach{}, envelope.NewError(envelope.InputError, err.Error(), nil)
	}
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	var out models.Reach
	if err := m.db.GetContext(ctx, &out, `SELECT count(*) AS total,
		count(*) FILTER (WHERE a.wa_id <> '') AS with_whatsapp,
		count(*) FILTER (WHERE a.reason = '') AS eligible
		FROM (`+query+`) a`, args...); err != nil {
		return out, m.internalError("error counting campaign reach", err)
	}
	return out, nil
}

// StartDue moves the scheduled campaigns whose time has come to running.
func (m *Manager) StartDue() ([]int, error) {
	var ids []int
	if err := m.q.StartDueCampaigns.Select(&ids); err != nil {
		return nil, err
	}
	return ids, nil
}

// BuildAudiences takes the snapshot of the recipients of every running campaign that has none
// yet. Contacts that cannot get the message are stored as skipped, with the reason, so the
// report accounts for the whole segment. It is safe to run on several instances at once.
func (m *Manager) BuildAudiences(ctx context.Context) error {
	var rows []struct {
		ID          int            `db:"id"`
		Rules       *amodels.Rules `db:"rules"`
		ConsentMode string         `db:"consent_mode"`
	}
	if err := m.q.GetCampaignsWithoutAudience.Select(&rows); err != nil {
		return err
	}
	for _, r := range rows {
		if r.Rules == nil {
			if err := m.PauseWithError(r.ID, m.i18n.T("campaign.error.segmentRequired")); err != nil {
				return err
			}
			continue
		}
		query, args, err := audienceSQL(*r.Rules, r.ConsentMode, []any{r.ID})
		if err != nil {
			if err := m.PauseWithError(r.ID, err.Error()); err != nil {
				return err
			}
			continue
		}
		qctx, cancel := context.WithTimeout(ctx, audienceTimeout)
		_, err = m.db.ExecContext(qctx, `INSERT INTO campaign_recipients (campaign_id, contact_id, wa_id, status, reason)
			SELECT $1, a.contact_id, a.wa_id,
				(CASE WHEN a.reason = '' THEN 'pending' ELSE 'skipped' END)::campaign_recipient_status, a.reason
			FROM (`+query+`) a
			ON CONFLICT (campaign_id, contact_id) DO NOTHING`, args...)
		cancel()
		if err != nil {
			m.lo.Error("error building campaign audience", "campaign_id", r.ID, "error", err)
			continue
		}
		if _, err := m.q.SetAudienceReady.Exec(r.ID); err != nil {
			return err
		}
		m.lo.Info("campaign audience ready", "campaign_id", r.ID)
	}
	return nil
}

// ---- Sending ----

// DueCampaigns returns the running campaigns whose next batch is due.
func (m *Manager) DueCampaigns() ([]int, error) {
	var ids []int
	if err := m.q.GetDueCampaigns.Select(&ids); err != nil {
		return nil, err
	}
	return ids, nil
}

// ClaimBatch takes the campaign's next send slot and the recipients for it. It returns none
// when the slot belongs to another instance or nothing is left to send.
func (m *Manager) ClaimBatch(id int) ([]models.Claim, error) {
	var batch int
	if err := m.q.ClaimSendSlot.Get(&batch, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	var out []models.Claim
	if err := m.q.ClaimRecipients.Select(&out, id, batch); err != nil {
		return nil, err
	}
	return out, nil
}

// MarkQueued records that a recipient's message is in the outbound queue.
func (m *Manager) MarkQueued(recipientID int64, conversationID, messageID int) error {
	_, err := m.q.MarkRecipientQueued.Exec(recipientID, conversationID, messageID)
	return err
}

// MarkSkipped records why a recipient got no message.
func (m *Manager) MarkSkipped(recipientID int64, reason string) error {
	_, err := m.q.MarkRecipient.Exec(recipientID, models.RecipientSkipped, reason)
	return err
}

// MarkFailed records why a recipient's message could not be queued.
func (m *Manager) MarkFailed(recipientID int64, reason string) error {
	_, err := m.q.MarkRecipient.Exec(recipientID, models.RecipientFailed, reason)
	return err
}

// Release puts a claimed recipient back, for a campaign paused before its turn.
func (m *Manager) Release(recipientID int64) error {
	_, err := m.q.ReleaseRecipient.Exec(recipientID)
	return err
}

// FinishIfDone completes a running campaign with nothing left to send.
func (m *Manager) FinishIfDone(id int) (bool, error) {
	res, err := m.q.FinishCampaignIfDone.Exec(id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// FailStaleSends marks failed the recipients an instance claimed and never finished.
func (m *Manager) FailStaleSends() (int64, error) {
	res, err := m.q.FailStaleSends.Exec()
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// GetContact returns what a send needs to know about a contact.
func (m *Manager) GetContact(id int) (models.Contact, error) {
	var c models.Contact
	err := m.q.GetContact.Get(&c, id)
	return c, err
}

// RecentConversation returns the conversation a campaign message went to in the last 7 days.
func (m *Manager) RecentConversation(contactID, inboxID int) (int, string, error) {
	var row struct {
		ID   int    `db:"id"`
		UUID string `db:"uuid"`
	}
	if err := m.q.GetRecentConversation.Get(&row, contactID, inboxID); err != nil {
		return 0, "", err
	}
	return row.ID, row.UUID, nil
}

// SendBlocked tells whether a recipient must be skipped given its consent, and why.
func SendBlocked(consentMode string, c models.Contact) string {
	switch {
	case !c.Available:
		return models.ReasonUnavailable
	case c.Consent == amodels.ConsentRevoked:
		return models.ReasonRevoked
	case consentMode != models.ConsentModeNotRevoked && c.Consent != amodels.ConsentGranted:
		return models.ReasonNoConsent
	}
	return ""
}
