// Package audience manages who campaigns can reach: contact tags, marketing consent with its
// history and the opt-out keywords, and segments of contacts defined by rules.
package audience

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/abhinavxd/libredesk/internal/audience/models"
	"github.com/abhinavxd/libredesk/internal/dbutil"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/jmoiron/sqlx"
	"github.com/knadh/go-i18n"
	"github.com/lib/pq"
	"github.com/zerodha/logf"
)

//go:embed queries.sql
var efs embed.FS

// queryTimeout bounds the dynamic segment queries.
const queryTimeout = 30 * time.Second

// Manager handles segments, contact tags and consent.
type Manager struct {
	db   *sqlx.DB
	q    queries
	lo   *logf.Logger
	i18n *i18n.I18n

	mu       sync.RWMutex
	keywords models.KeywordSettings
}

// Opts holds the dependencies of the Manager.
type Opts struct {
	DB   *sqlx.DB
	Lo   *logf.Logger
	I18n *i18n.I18n
}

type queries struct {
	GetSegments              *sqlx.Stmt `query:"get-segments"`
	GetSegment               *sqlx.Stmt `query:"get-segment"`
	InsertSegment            *sqlx.Stmt `query:"insert-segment"`
	UpdateSegment            *sqlx.Stmt `query:"update-segment"`
	DeleteSegment            *sqlx.Stmt `query:"delete-segment"`
	GetContactTags           *sqlx.Stmt `query:"get-contact-tags"`
	SetContactTags           *sqlx.Stmt `query:"set-contact-tags"`
	AddContactTagsByName     *sqlx.Stmt `query:"add-contact-tags-by-name"`
	GetConsent               *sqlx.Stmt `query:"get-consent"`
	GetConsentHistory        *sqlx.Stmt `query:"get-consent-history"`
	SetConsent               *sqlx.Stmt `query:"set-consent"`
	SetContactEmailIfMissing *sqlx.Stmt `query:"set-contact-email-if-missing"`
	SetContactCountry        *sqlx.Stmt `query:"set-contact-country"`
}

// New returns a Manager.
func New(opts Opts) (*Manager, error) {
	var q queries
	if err := dbutil.ScanSQLFile("queries.sql", &q, opts.DB, efs); err != nil {
		return nil, err
	}
	return &Manager{db: opts.DB, q: q, lo: opts.Lo, i18n: opts.I18n}, nil
}

func (m *Manager) internalError(msg string, err error, kv ...any) error {
	m.lo.Error(msg, append(kv, "error", err)...)
	return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
}

// ---- Keywords ----

// SetKeywords replaces the opt-out and opt-in keyword settings.
func (m *Manager) SetKeywords(k models.KeywordSettings) {
	m.mu.Lock()
	m.keywords = k
	m.mu.Unlock()
}

// Keywords returns the keyword settings.
func (m *Manager) Keywords() models.KeywordSettings {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.keywords
}

// KeywordConsent returns the consent a message asks for, or "" when it is not a keyword,
// with the reply to send back ("" for none).
func (m *Manager) KeywordConsent(text string) (status, reply string) {
	k := m.Keywords()
	switch status = MatchKeyword(text, k.OptOutKeywords, k.OptInKeywords); status {
	case models.ConsentRevoked:
		reply = k.OptOutReply
	case models.ConsentGranted:
		reply = k.OptInReply
	}
	return status, strings.TrimSpace(reply)
}

// ---- Consent ----

// SetConsent changes a contact's consent and records who did it. It returns false when the
// consent already had that value.
func (m *Manager) SetConsent(contactID int, status, source string, actorID int, note string) (bool, error) {
	if !models.ValidConsent(status) {
		return false, envelope.NewError(envelope.InputError, m.i18n.T("audience.invalidConsent"), nil)
	}
	if len(note) > 1000 {
		note = note[:1000]
	}
	var id int
	if err := m.q.SetConsent.Get(&id, contactID, status, source, actorID, note); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, m.internalError("error setting consent", err, "contact_id", contactID)
	}
	return true, nil
}

// GetConsent returns a contact's consent and its recent history.
func (m *Manager) GetConsent(contactID int) (models.Consent, error) {
	var c models.Consent
	if err := m.q.GetConsent.Get(&c, contactID); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return c, envelope.NewError(envelope.NotFoundError, m.i18n.T("validation.notFoundUser"), nil)
		}
		return c, m.internalError("error fetching consent", err, "contact_id", contactID)
	}
	c.History = []models.ConsentEvent{}
	if err := m.q.GetConsentHistory.Select(&c.History, contactID); err != nil {
		return c, m.internalError("error fetching consent history", err, "contact_id", contactID)
	}
	return c, nil
}

// ---- Contact tags ----

// GetContactTags returns a contact's tags.
func (m *Manager) GetContactTags(contactID int) ([]models.Tag, error) {
	tags := []models.Tag{}
	if err := m.q.GetContactTags.Select(&tags, contactID); err != nil {
		return nil, m.internalError("error fetching contact tags", err, "contact_id", contactID)
	}
	return tags, nil
}

// SetContactTags replaces a contact's tags.
func (m *Manager) SetContactTags(contactID int, tagIDs []int) error {
	if tagIDs == nil {
		tagIDs = []int{}
	}
	if _, err := m.q.SetContactTags.Exec(contactID, pq.Array(tagIDs)); err != nil {
		return m.internalError("error setting contact tags", err, "contact_id", contactID)
	}
	return nil
}

// AddContactTagsByName adds tags to a contact by name, creating missing tags.
func (m *Manager) AddContactTagsByName(contactID int, names []string) error {
	if len(names) == 0 {
		return nil
	}
	if _, err := m.q.AddContactTagsByName.Exec(contactID, pq.Array(names)); err != nil {
		return m.internalError("error adding contact tags", err, "contact_id", contactID)
	}
	return nil
}

// SetContactEmailIfMissing sets the email of a contact that has none and that no other
// contact uses.
func (m *Manager) SetContactEmailIfMissing(contactID int, email string) error {
	if _, err := m.q.SetContactEmailIfMissing.Exec(contactID, email); err != nil {
		return m.internalError("error setting contact email", err, "contact_id", contactID)
	}
	return nil
}

// SetContactCountry sets a contact's country.
func (m *Manager) SetContactCountry(contactID int, country string) error {
	if _, err := m.q.SetContactCountry.Exec(contactID, country); err != nil {
		return m.internalError("error setting contact country", err, "contact_id", contactID)
	}
	return nil
}

// ---- Segments ----

// GetSegments returns all segments.
func (m *Manager) GetSegments() ([]models.Segment, error) {
	out := []models.Segment{}
	if err := m.q.GetSegments.Select(&out); err != nil {
		return nil, m.internalError("error fetching segments", err)
	}
	return out, nil
}

// GetSegment returns a segment.
func (m *Manager) GetSegment(id int) (models.Segment, error) {
	var s models.Segment
	if err := m.q.GetSegment.Get(&s, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return s, envelope.NewError(envelope.NotFoundError, m.i18n.T("audience.segmentNotFound"), nil)
		}
		return s, m.internalError("error fetching segment", err, "id", id)
	}
	return s, nil
}

func (m *Manager) validateSegment(s *models.Segment) error {
	s.Name = strings.TrimSpace(s.Name)
	s.Description = strings.TrimSpace(s.Description)
	if s.Name == "" || len([]rune(s.Name)) > 140 {
		return envelope.NewError(envelope.InputError, m.i18n.Ts("globals.messages.required", "name", "{globals.terms.name}"), nil)
	}
	if len([]rune(s.Description)) > 1000 {
		return envelope.NewError(envelope.InputError, m.i18n.T("audience.descriptionTooLong"), nil)
	}
	rules, err := NormalizeRules(s.Rules)
	if err != nil {
		return envelope.NewError(envelope.InputError, err.Error(), nil)
	}
	s.Rules = rules
	return nil
}

// CreateSegment saves a new segment.
func (m *Manager) CreateSegment(s models.Segment) (models.Segment, error) {
	if err := m.validateSegment(&s); err != nil {
		return s, err
	}
	var out models.Segment
	if err := m.q.InsertSegment.Get(&out, s.Name, s.Description, s.Rules); err != nil {
		if dbutil.IsUniqueViolationError(err) {
			return out, envelope.NewError(envelope.ConflictError, m.i18n.T("audience.segmentExists"), nil)
		}
		return out, m.internalError("error creating segment", err)
	}
	return out, nil
}

// UpdateSegment changes a segment.
func (m *Manager) UpdateSegment(id int, s models.Segment) (models.Segment, error) {
	if err := m.validateSegment(&s); err != nil {
		return s, err
	}
	var out models.Segment
	if err := m.q.UpdateSegment.Get(&out, id, s.Name, s.Description, s.Rules); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return out, envelope.NewError(envelope.NotFoundError, m.i18n.T("audience.segmentNotFound"), nil)
		}
		if dbutil.IsUniqueViolationError(err) {
			return out, envelope.NewError(envelope.ConflictError, m.i18n.T("audience.segmentExists"), nil)
		}
		return out, m.internalError("error updating segment", err, "id", id)
	}
	return out, nil
}

// DeleteSegment deletes a segment.
func (m *Manager) DeleteSegment(id int) error {
	if _, err := m.q.DeleteSegment.Exec(id); err != nil {
		if dbutil.IsForeignKeyError(err) {
			return envelope.NewError(envelope.ConflictError, m.i18n.T("audience.segmentInUse"), nil)
		}
		return m.internalError("error deleting segment", err, "id", id)
	}
	return nil
}

// CountMembers returns how many contacts match rules.
func (m *Manager) CountMembers(ctx context.Context, rules models.Rules) (int, error) {
	rules, err := NormalizeRules(rules)
	if err != nil {
		return 0, envelope.NewError(envelope.InputError, err.Error(), nil)
	}
	var b sqlBuilder
	where := b.whereSQL(rules)
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	var n int
	if err := m.db.GetContext(ctx, &n, "SELECT count(*) FROM users u WHERE "+where, b.args...); err != nil {
		return 0, m.internalError("error counting segment", err)
	}
	return n, nil
}

const memberColumns = `u.id, u.created_at, u.first_name, COALESCE(u.last_name, '') AS last_name, u.email,
	u.phone_number, u.phone_number_country_code, u.country, u.marketing_consent,
	(SELECT ci.identifier FROM contact_channel_identities ci
		WHERE ci.contact_id = u.id AND ci.channel = 'whatsapp' ORDER BY ci.id LIMIT 1) AS whatsapp,
	COALESCE((SELECT json_agg(t.name ORDER BY t.name) FROM contact_tags ct JOIN tags t ON t.id = ct.tag_id
		WHERE ct.contact_id = u.id), '[]') AS tags`

func decodeTags(members []models.Member) {
	for i := range members {
		members[i].Tags = []string{}
		_ = json.Unmarshal(members[i].TagsRaw, &members[i].Tags)
	}
}

// ListMembers returns one page of the contacts that match rules, oldest first, and the total.
func (m *Manager) ListMembers(ctx context.Context, rules models.Rules, page, pageSize int) ([]models.Member, int, error) {
	rules, err := NormalizeRules(rules)
	if err != nil {
		return nil, 0, envelope.NewError(envelope.InputError, err.Error(), nil)
	}
	page, pageSize = max(page, 1), min(max(pageSize, 1), 100)
	var b sqlBuilder
	where := b.whereSQL(rules)
	query := "SELECT " + memberColumns + ", COUNT(*) OVER() AS total FROM users u WHERE " + where +
		" ORDER BY u.id LIMIT " + b.arg(pageSize) + " OFFSET " + b.arg((page-1)*pageSize)
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	out := []models.Member{}
	if err := m.db.SelectContext(ctx, &out, query, b.args...); err != nil {
		return nil, 0, m.internalError("error listing segment", err)
	}
	decodeTags(out)
	total := 0
	if len(out) > 0 {
		total = out[0].Total
	} else if page > 1 {
		total, err = m.CountMembers(ctx, rules)
	}
	return out, total, err
}

// EachMember calls fn with the contacts that match rules in batches, in id order, until fn
// returns an error or no contacts are left.
func (m *Manager) EachMember(ctx context.Context, rules models.Rules, batch int, fn func([]models.Member) error) error {
	rules, err := NormalizeRules(rules)
	if err != nil {
		return envelope.NewError(envelope.InputError, err.Error(), nil)
	}
	batch = min(max(batch, 1), 5000)
	lastID := 0
	for {
		var b sqlBuilder
		where := b.whereSQL(rules)
		query := "SELECT " + memberColumns + ", 0 AS total FROM users u WHERE " + where +
			" AND u.id > " + b.arg(lastID) + " ORDER BY u.id LIMIT " + b.arg(batch)
		qctx, cancel := context.WithTimeout(ctx, queryTimeout)
		out := []models.Member{}
		err := m.db.SelectContext(qctx, &out, query, b.args...)
		cancel()
		if err != nil {
			return m.internalError("error reading segment", err)
		}
		if len(out) == 0 {
			return nil
		}
		decodeTags(out)
		if err := fn(out); err != nil {
			return err
		}
		lastID = out[len(out)-1].ID
		if len(out) < batch {
			return nil
		}
	}
}
