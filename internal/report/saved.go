package report

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	authzmodels "github.com/abhinavxd/libredesk/internal/authz/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/report/models"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/lib/pq"
	"github.com/volatiletech/null/v9"
)

const (
	maxNameLength  = 140
	maxCards       = 24
	maxCardMetrics = 12
	maxLineMetrics = 2
	maxFilterSize  = 10000
)

var filterNames = []string{
	"range", "from", "to", "compare", "business_hours", "statistic",
	"agents", "teams", "inboxes", "tags", "priorities", "channels", "words",
}

var rangeNames = []string{"today", "yesterday", "last7", "last30", "last90", "last365", "thisWeek", "lastWeek", "thisMonth", "lastMonth"}

// SavedReports returns the saved reports a person may open.
func (m *Manager) SavedReports(ctx context.Context, user umodels.User) ([]models.SavedReport, error) {
	return m.savedReports(ctx, user, 0 /** id **/)
}

// SavedReport returns one saved report, with its schedule for people who can edit it.
func (m *Manager) SavedReport(ctx context.Context, id int, user umodels.User) (models.SavedReport, error) {
	reports, err := m.savedReports(ctx, user, id)
	if err != nil {
		return models.SavedReport{}, err
	}
	if len(reports) == 0 {
		return models.SavedReport{}, envelope.NewError(envelope.NotFoundError, m.i18n.T("report.notFound"), nil)
	}
	report := reports[0]
	if report.CanEdit && report.Frequency != "" {
		var schedule models.Schedule
		if err := m.db.GetContext(ctx, &schedule, m.q.GetReportSchedule, id); err != nil {
			return report, m.queryError(err, "error fetching report schedule")
		}
		report.Schedule = &schedule
	}
	return report, nil
}

// SaveReport creates a report, or updates the one with the given ID, and returns it.
func (m *Manager) SaveReport(ctx context.Context, report models.SavedReport, user umodels.User) (models.SavedReport, error) {
	if report.ID > 0 {
		current, err := m.editableReport(ctx, report.ID, user)
		if err != nil {
			return report, err
		}
		report.UserID = current.UserID
	} else {
		report.UserID = user.ID
	}
	report.Name = strings.TrimSpace(report.Name)
	if err := m.validateReport(report, user); err != nil {
		return report, err
	}
	if report.Visibility != models.VisibilityTeam {
		report.TeamID = null.Int{}
	}
	if report.ID > 0 {
		if _, err := m.db.ExecContext(ctx, m.q.UpdateSavedReport, report.ID, report.Name, report.Filters, report.Cards, report.Visibility, report.TeamID); err != nil {
			return report, m.queryError(err, "error updating saved report")
		}
	} else if err := m.db.GetContext(ctx, &report.ID, m.q.InsertSavedReport, report.Name, report.Filters, report.Cards, report.Visibility, report.UserID, report.TeamID); err != nil {
		return report, m.queryError(err, "error inserting saved report")
	}
	return m.SavedReport(ctx, report.ID, user)
}

func (m *Manager) DeleteReport(ctx context.Context, id int, user umodels.User) error {
	if _, err := m.editableReport(ctx, id, user); err != nil {
		return err
	}
	if _, err := m.db.ExecContext(ctx, m.q.DeleteSavedReport, id); err != nil {
		return m.queryError(err, "error deleting saved report")
	}
	return nil
}

// ValidateCard returns what is wrong with a card, or nothing when it can be drawn.
func (m *Manager) ValidateCard(card models.Card) error {
	invalid := envelope.NewError(envelope.InputError, m.i18n.T("report.invalidCard"), nil)
	limit := map[string]int{
		models.CardNumbers: maxCardMetrics, models.CardLine: maxLineMetrics, models.CardTable: maxCardMetrics,
		models.CardBars: 1, models.CardHeatmap: 1, models.CardList: 1,
	}[card.Type]
	if len(card.Metrics) == 0 || len(card.Metrics) > limit || utf8.RuneCountInString(card.Title) > maxNameLength || !validFilters(card.Filters) {
		return invalid
	}
	q := FilterQuery(card.Filters, m.settings.GetAppTimezone(), time.Now())
	q.Metrics, q.Group = card.Metrics, card.Group
	if _, err := m.plan(q); err != nil {
		return invalid
	}
	hourly := card.Group == groupHour || card.Group == groupHourAsked
	isNow := func(name string) bool { return catalog[name].fact == unresolvedFact }
	// Online time and work per hour exist only as totals and by agent.
	hasTrend := func(name string) bool { return catalog[name].fact != nil && !isNow(name) }
	var ok bool
	switch card.Type {
	case models.CardNumbers:
		ok = card.Group == ""
	case models.CardLine:
		ok = card.Group == "" && hasTrend(card.Metrics[0]) && hasTrend(card.Metrics[len(card.Metrics)-1]) && catalog[card.Metrics[0]].kind == catalog[card.Metrics[len(card.Metrics)-1]].kind
	case models.CardTable:
		ok = card.Group != "" && !hourly && card.Group != groupDuration && card.Group != groupRating
	case models.CardBars:
		ok = card.Group != "" && !hourly
	case models.CardHeatmap:
		ok = hourly && !isNow(card.Metrics[0])
	case models.CardList:
		ok = card.Group == "" && catalog[card.Metrics[0]].fact != nil
	}
	if !ok {
		return invalid
	}
	return nil
}

// FilterQuery turns saved filters into a query. Relative ranges such as last7 are counted from now in the timezone.
func FilterQuery(filters models.Filters, timezone string, now time.Time) models.Query {
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		loc = time.UTC
	}
	list := func(name string) []string {
		var out []string
		for _, value := range strings.Split(filters[name], ",") {
			if value = strings.TrimSpace(value); value != "" {
				out = append(out, value)
			}
		}
		return out
	}
	ids := func(name string) []int {
		var out []int
		for _, value := range list(name) {
			if id, err := strconv.Atoi(value); err == nil && id >= 0 {
				out = append(out, id)
			}
		}
		return out
	}
	q := models.Query{
		Timezone: timezone, Compare: filters["compare"] != "0", BusinessHours: filters["business_hours"] == "1", Statistic: filters["statistic"],
		AgentIDs: ids("agents"), TeamIDs: ids("teams"), InboxIDs: ids("inboxes"), TagIDs: ids("tags"), PriorityIDs: ids("priorities"),
		Channels: list("channels"), Words: list("words"),
	}
	from, to := filters["from"], filters["to"]
	if from == "" || to == "" {
		start, end := rangeDates(filters["range"], now.In(loc))
		from, to = start.Format(time.DateOnly), end.Format(time.DateOnly)
	}
	q.From, q.To = from, to
	return q
}

// IsRange reports whether name is a range that saved filters can use.
func IsRange(name string) bool {
	return slices.Contains(rangeNames, name)
}

// savedReports returns the reports a person may open, or only the one with the given ID.
func (m *Manager) savedReports(ctx context.Context, user umodels.User, id int) ([]models.SavedReport, error) {
	manages := slices.Contains(user.Permissions, authzmodels.PermReportsManage)
	reports := []models.SavedReport{}
	if err := m.db.SelectContext(ctx, &reports, m.q.GetSavedReports, user.ID, pq.Array(user.Teams.IDs()), manages, id); err != nil {
		return nil, m.queryError(err, "error fetching saved reports")
	}
	for i, report := range reports {
		reports[i].CanEdit = report.UserID == user.ID || manages && report.Visibility != models.VisibilityUser
	}
	return reports, nil
}

// editableReport returns a saved report the person may change.
func (m *Manager) editableReport(ctx context.Context, id int, user umodels.User) (models.SavedReport, error) {
	report, err := m.SavedReport(ctx, id, user)
	if err != nil {
		return report, err
	}
	if !report.CanEdit {
		return report, envelope.NewError(envelope.PermissionError, m.i18n.T("status.deniedPermission"), nil)
	}
	return report, nil
}

// validateReport checks a report's content and that the person may share it this way.
func (m *Manager) validateReport(report models.SavedReport, user umodels.User) error {
	denied := envelope.NewError(envelope.PermissionError, m.i18n.T("status.deniedPermission"), nil)
	if report.Name == "" {
		return envelope.NewError(envelope.InputError, m.i18n.Ts("globals.messages.empty", "name", m.i18n.T("globals.terms.name")), nil)
	}
	if utf8.RuneCountInString(report.Name) > maxNameLength || len(report.Cards) > maxCards || !validFilters(report.Filters) {
		return envelope.NewError(envelope.InputError, m.i18n.T("globals.messages.invalidFilters"), nil)
	}
	for _, card := range report.Cards {
		if err := m.ValidateCard(card); err != nil {
			return err
		}
		// The dates usually come from the report, and a period that is too long would fail in every email.
		q := FilterQuery(cardFilters(report, card), m.settings.GetAppTimezone(), time.Now())
		q.Metrics, q.Group = card.Metrics, card.Group
		if _, err := m.plan(q); err != nil {
			return err
		}
	}
	manages := slices.Contains(user.Permissions, authzmodels.PermReportsManage)
	switch report.Visibility {
	case models.VisibilityUser:
		// Someone else's report would disappear for the person making it private.
		if report.UserID == user.ID {
			return nil
		}
	case models.VisibilityAll:
		if manages {
			return nil
		}
	case models.VisibilityTeam:
		if report.TeamID.Int > 0 && (manages || slices.Contains(user.Teams.IDs(), report.TeamID.Int)) {
			return nil
		}
	}
	return denied
}

// cardFilters returns a report's filters with the card's own on top.
func cardFilters(report models.SavedReport, card models.Card) models.Filters {
	filters := maps.Clone(report.Filters)
	if filters == nil {
		filters = models.Filters{}
	}
	maps.Copy(filters, card.Filters)
	return filters
}

// validFilters reports whether every filter is a known one, and the dates are real.
func validFilters(filters models.Filters) bool {
	for name := range filters {
		if !slices.Contains(filterNames, name) {
			return false
		}
	}
	for _, name := range []string{"from", "to"} {
		if _, err := time.Parse(time.DateOnly, filters[name]); filters[name] != "" && err != nil {
			return false
		}
	}
	raw, err := json.Marshal(filters)
	return err == nil && len(raw) <= maxFilterSize
}

// rangeDates returns the first and last day of a named range. Weeks start on Monday.
func rangeDates(name string, now time.Time) (from, to time.Time) {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	monday := today.AddDate(0, 0, -(int(today.Weekday())+6)%7)
	month := today.AddDate(0, 0, 1-today.Day())
	switch name {
	case "today":
		return today, today
	case "yesterday":
		return today.AddDate(0, 0, -1), today.AddDate(0, 0, -1)
	case "last7":
		return today.AddDate(0, 0, -6), today
	case "last90":
		return today.AddDate(0, 0, -89), today
	case "last365":
		return today.AddDate(0, 0, -364), today
	case "thisWeek":
		return monday, today
	case "lastWeek":
		return monday.AddDate(0, 0, -7), monday.AddDate(0, 0, -1)
	case "thisMonth":
		return month, today
	case "lastMonth":
		return month.AddDate(0, -1, 0), month.AddDate(0, 0, -1)
	}
	return today.AddDate(0, 0, -29), today
}
