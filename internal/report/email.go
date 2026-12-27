package report

import (
	"bytes"
	"cmp"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/attachment"
	"github.com/abhinavxd/libredesk/internal/report/models"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
)

const (
	// MaxExportRows is how many conversations a downloaded CSV file holds. An emailed one is smaller, since mail servers refuse large messages.
	MaxExportRows   = 100000
	maxAttachedRows = 10000

	// minHeatItems keeps one slow reply from setting the scale for the whole week.
	minHeatItems = 3

	maxEmailRows    = 15
	maxEmailColumns = 5
	maxEmailList    = 10
	maxStripHeight  = 56
	maxSubjectWidth = 80
)

// heatShades go from no value to the largest one.
var heatShades = []string{"#f4f4f5", "#d4d4d8", "#a1a1aa", "#71717a", "#3f3f46", "#18181b"}

// emailReport is what the report email shows.
type emailReport struct {
	ID       int
	Name     string
	Dates    string
	Earlier  string
	Summary  []string
	Cards    []emailCard
	HasFiles bool
}

// emailCard holds one card. Only the fields for its type are set.
type emailCard struct {
	Title   string
	Error   string
	Numbers []emailNumber
	Strips  []emailStrip
	Columns []string
	Rows    []emailRow
	// Limit says which rows the attached file leaves out.
	Limit string
	Bars  []emailBar
	Heat  []emailHeatRow
	List  []emailConversation
}

type emailNumber struct{ Label, Value, Change string }

// emailStrip is a trend drawn as columns whose heights are in pixels.
type emailStrip struct {
	Label, Value, First, Last string
	Heights                   []int
}

type emailRow struct {
	Name  string
	Cells []emailNumber
}

type emailBar struct {
	Label, Value string
	Percent      int
}

type emailHeatRow struct {
	Day    string
	Shades []string
}

type emailConversation struct{ UUID, Reference, Subject, Detail, Value string }

// reportEmail is a report computed for one person. text is the same data for the AI summary.
type reportEmail struct {
	content emailReport
	files   []attachment.Attachment
	text    string
}

// CardTitle returns a card's own title, or one made from what it shows.
func (m *Manager) CardTitle(card models.Card) string {
	if title := strings.TrimSpace(card.Title); title != "" {
		return title
	}
	labels := make([]string, 0, len(card.Metrics))
	for _, name := range card.Metrics {
		labels = append(labels, m.i18n.T("report.metric."+name))
	}
	title := strings.Join(labels, ", ")
	if card.Group == "" || card.Type == models.CardHeatmap || card.Group == groupDuration || card.Group == groupRating {
		return title
	}
	return m.i18n.Ts("report.metricByGroup", "metric", title, "group", strings.ToLower(m.GroupLabel(card.Group)))
}

// CSVText stops spreadsheets from running customer text as a formula.
func CSVText(value string) string {
	if value != "" && strings.ContainsRune("=+-@\t\r", rune(value[0])) {
		return "'" + value
	}
	return value
}

// ConversationRows returns a conversation list as the rows of a CSV file, with times in the timezone.
func ConversationRows(list models.ConversationList, timezone string) [][]string {
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		loc = time.UTC
	}
	value := "value"
	if list.Unit == kindDuration {
		value = "seconds"
	} else if list.Unit != "" {
		value = list.Unit
	}
	rows := [][]string{{"reference_number", "subject", "contact", "agent", "team", "inbox", "channel", "status", "time", value, "detail"}}
	for _, c := range list.Results {
		measured := ""
		if c.Value.Valid {
			measured = strconv.Itoa(c.Value.Int)
		}
		row := []string{c.ReferenceNumber, c.Subject, c.Contact, c.Agent, c.Team, c.Inbox, c.Channel, c.Status, c.At.In(loc).Format(time.DateTime), measured, c.Detail.String}
		for i := range row {
			row[i] = CSVText(row[i])
		}
		rows = append(rows, row)
	}
	return rows
}

func WriteCSV(rows [][]string) ([]byte, error) {
	var out bytes.Buffer
	w := csv.NewWriter(&out)
	err := w.WriteAll(rows)
	return out.Bytes(), err
}

// buildEmail computes a saved report with one person's access. Relative dates count from at. known keeps results that people with the same access share.
func (m *Manager) buildEmail(ctx context.Context, report models.SavedReport, user umodels.User, at time.Time, known map[string]models.Report) (reportEmail, error) {
	var (
		timezone = m.settings.GetAppTimezone()
		base     = FilterQuery(report.Filters, timezone, at)
		out      = reportEmail{content: emailReport{ID: report.ID, Name: report.Name, Dates: formatDates(base.From, base.To)}}
		text     strings.Builder
	)
	for i, card := range report.Cards {
		filters := cardFilters(report, card)
		q := FilterQuery(filters, timezone, at)
		q.Metrics, q.Group = card.Metrics, card.Group
		title := m.CardTitle(card)
		view := emailCard{Title: title}
		// The numbers are listed with their names, so a heading made from the same names adds nothing.
		if card.Type == models.CardNumbers && card.Title == "" {
			view.Title = ""
		}

		q, err := m.Limit(q, user)
		if err != nil {
			view.Error = err.Error()
			out.content.Cards = append(out.content.Cards, view)
			continue
		}
		var rows [][]string
		if card.Type == models.CardList {
			q.Page, q.PageSize = 1, maxAttachedRows
			list, err := m.Conversations(ctx, q, user)
			if err != nil {
				return out, err
			}
			rows = ConversationRows(list, timezone)
			if len(list.Results) < list.Total {
				view.Limit = m.i18n.Ts("report.exportLimit", "count", strconv.Itoa(len(list.Results)))
			}
			list.Results = list.Results[:min(len(list.Results), maxEmailList)]
			view.List = m.listRows(list, q.BusinessHours)
		} else {
			result, err := m.knownMetrics(ctx, q, known)
			if err != nil {
				return out, err
			}
			if out.content.Earlier == "" && result.PreviousFrom != "" {
				out.content.Earlier = formatDates(result.PreviousFrom, result.PreviousTo)
			}
			rows = m.fillCard(&view, card, q, result, filters["statistic"])
			if result.HasMoreGroups {
				view.Limit = m.i18n.Ts("report.largestGroups", "count", strconv.Itoa(maxOpenGroups))
			}
			fmt.Fprintf(&text, "## %s\n%s\n", title, m.Describe(q, result, false /** lowestFirst **/))
		}
		out.content.Cards = append(out.content.Cards, view)
		if len(rows) > 1 {
			file, err := csvFile(fmt.Sprintf("%d-%s.csv", i+1, stringutil.SanitizeFilename(strings.ReplaceAll(title, ",", ""))), rows)
			if err != nil {
				return out, err
			}
			out.files = append(out.files, file)
		}
	}
	out.text, out.content.HasFiles = text.String(), len(out.files) > 0
	return out, nil
}

// knownMetrics computes a query once per run. The query includes the teams it is limited to, so only people with the same access share it.
func (m *Manager) knownMetrics(ctx context.Context, q models.Query, known map[string]models.Report) (models.Report, error) {
	raw, err := json.Marshal(q)
	if err != nil {
		return models.Report{}, err
	}
	if result, ok := known[string(raw)]; ok {
		return result, nil
	}
	result, err := m.Metrics(ctx, q)
	if err == nil {
		known[string(raw)] = result
	}
	return result, err
}

// fillCard adds a report's numbers to the card and returns the rows of its CSV file.
func (m *Manager) fillCard(view *emailCard, card models.Card, q models.Query, r models.Report, statistic string) [][]string {
	write := func(name string, stat models.Stat) string {
		return FormatValue(name, StatValue(stat, statistic), q.BusinessHours)
	}
	number := func(name string, stat models.Stat, previous *models.Stat) emailNumber {
		out := emailNumber{Label: m.i18n.T("report.metric." + name), Value: write(name, stat)}
		if previous != nil {
			out.Change = changeText(name, StatValue(stat, statistic), StatValue(*previous, statistic))
		}
		return out
	}

	// Brackets, ratings and hours have an order of their own. Other groups arrive largest first.
	r.Groups = slices.Clone(r.Groups)
	if slices.Contains([]string{groupDuration, groupRating, groupHour, groupHourAsked}, card.Group) {
		slices.SortFunc(r.Groups, func(a, b models.Group) int {
			first, _ := strconv.Atoi(a.ID)
			second, _ := strconv.Atoi(b.ID)
			return first - second
		})
	}

	switch card.Type {
	case models.CardNumbers:
		rows := [][]string{append([]string{m.i18n.T("globals.terms.metric")}, m.valueHeaders()...)}
		for _, name := range card.Metrics {
			metric := r.Metrics[name]
			view.Numbers = append(view.Numbers, number(name, metric.Stat, metric.Previous))
			rows = append(rows, append([]string{m.columnName(name)}, statCells(metric.Stat)...))
		}
		return rows

	case models.CardLine:
		header := []string{m.i18n.T("globals.terms.date")}
		for _, name := range card.Metrics {
			metric := r.Metrics[name]
			strip := emailStrip{Label: m.i18n.T("report.metric." + name), Value: write(name, metric.Stat), Heights: heights(metric.Series, statistic)}
			if len(r.Buckets) > 0 {
				strip.First, strip.Last = bucketText(r.Buckets[0], r.Bucket), bucketText(r.Buckets[len(r.Buckets)-1], r.Bucket)
			}
			view.Strips = append(view.Strips, strip)
			header = append(header, m.metricHeaders(name)...)
		}
		rows := [][]string{header}
		for i, bucket := range r.Buckets {
			row := []string{strings.Replace(strings.TrimSuffix(bucket, "T00:00"), "T", " ", 1)}
			for _, name := range card.Metrics {
				var stat models.Stat
				if series := r.Metrics[name].Series; i < len(series) {
					stat = series[i]
				}
				row = append(row, metricCells(name, stat)...)
			}
			rows = append(rows, row)
		}
		return rows

	case models.CardHeatmap:
		view.Heat = heatRows(card.Metrics[0], r.Groups, statistic)
	case models.CardBars:
		length := func(group models.Group) float64 {
			if value := barValue(card, group.Values[card.Metrics[0]], statistic); value != nil {
				return *value
			}
			return -1
		}
		if card.Group != groupDuration && card.Group != groupRating {
			slices.SortStableFunc(r.Groups, func(a, b models.Group) int { return cmp.Compare(length(b), length(a)) })
		}
		largest := 0.0
		for _, group := range r.Groups {
			largest = max(largest, length(group))
		}
		for _, group := range r.Groups {
			value := length(group)
			if value < 0 {
				continue
			}
			if len(view.Bars) == maxEmailRows {
				break
			}
			bar := emailBar{Label: m.RowLabel(card.Group, group, r.Brackets), Value: write(card.Metrics[0], group.Values[card.Metrics[0]])}
			if card.Group == groupDuration {
				bar.Value = strconv.FormatFloat(value, 'f', 0, 64)
			}
			if largest > 0 {
				bar.Percent = int(math.Round(value / largest * 100))
			}
			view.Bars = append(view.Bars, bar)
		}
	case models.CardTable:
		shown := card.Metrics[:min(len(card.Metrics), maxEmailColumns)]
		view.Columns = []string{m.GroupLabel(card.Group)}
		for _, name := range shown {
			view.Columns = append(view.Columns, m.i18n.T("report.metric."+name))
		}
		for _, group := range r.Groups[:min(len(r.Groups), maxEmailRows)] {
			row := emailRow{Name: m.RowLabel(card.Group, group, r.Brackets)}
			for _, name := range shown {
				var previous *models.Stat
				if stat, ok := group.Previous[name]; ok {
					previous = &stat
				}
				row.Cells = append(row.Cells, number(name, group.Values[name], previous))
			}
			view.Rows = append(view.Rows, row)
		}
	}

	header := []string{m.GroupLabel(card.Group)}
	for _, name := range card.Metrics {
		header = append(header, m.metricHeaders(name)...)
	}
	if card.Group == groupDuration {
		header = []string{header[0], m.i18n.T("globals.terms.amount")}
	}
	rows := [][]string{header}
	for _, group := range r.Groups {
		row := []string{m.RowLabel(card.Group, group, r.Brackets)}
		if card.Group == groupDuration {
			rows = append(rows, append(row, plainNumber(barValue(card, group.Values[card.Metrics[0]], statistic))))
			continue
		}
		for _, name := range card.Metrics {
			row = append(row, metricCells(name, group.Values[name])...)
		}
		rows = append(rows, row)
	}
	return rows
}

// listRows shortens conversations for the email.
func (m *Manager) listRows(list models.ConversationList, businessHours bool) []emailConversation {
	out := make([]emailConversation, 0, len(list.Results))
	for _, c := range list.Results {
		row := emailConversation{UUID: c.UUID, Reference: "#" + c.ReferenceNumber, Subject: c.Subject, Value: c.Status}
		if row.Subject == "" {
			row.Subject = c.Contact
		}
		if runes := []rune(row.Subject); len(runes) > maxSubjectWidth {
			row.Subject = string(runes[:maxSubjectWidth]) + "..."
		}
		switch {
		case list.Unit == groupRating && c.Value.Valid:
			row.Value, row.Detail = strconv.Itoa(c.Value.Int)+"/5", c.Detail.String
		case list.Unit == kindDuration && c.Value.Valid:
			row.Value = formatSpan(float64(c.Value.Int), businessHours)
		}
		out = append(out, row)
	}
	return out
}

// valueHeaders names the columns that statCells fills.
func (m *Manager) valueHeaders() []string {
	headers := []string{m.i18n.T("globals.terms.value")}
	for _, statistic := range statistics[1:] {
		headers = append(headers, m.i18n.T("report.statistic."+statistic))
	}
	return headers
}

// columnName is a metric's name with the unit its CSV values are in.
func (m *Manager) columnName(name string) string {
	label := m.i18n.T("report.metric." + name)
	switch catalog[name].kind {
	case kindDuration, kindMax:
		return label + " (s)"
	case kindRate:
		return label + " (%)"
	}
	return label
}

// metricHeaders names the CSV columns of a metric. Times have one column for each statistic.
func (m *Manager) metricHeaders(name string) []string {
	if !isTime(name) {
		return []string{m.columnName(name)}
	}
	headers := make([]string, 0, len(statistics))
	for _, statistic := range statistics {
		headers = append(headers, fmt.Sprintf("%s (%s, s)", m.i18n.T("report.metric."+name), m.i18n.T("report.statistic."+statistic)))
	}
	return headers
}

// metricCells returns the values for the columns of metricHeaders.
func metricCells(name string, stat models.Stat) []string {
	if !isTime(name) {
		return []string{plainNumber(stat.Value)}
	}
	return statCells(stat)
}

// statCells returns a value with its average and 90th percentile.
func statCells(stat models.Stat) []string {
	return []string{plainNumber(stat.Value), plainNumber(stat.Average), plainNumber(stat.P90)}
}

// plainNumber writes a value for a spreadsheet.
func plainNumber(value *float64) string {
	if value == nil {
		return ""
	}
	return strconv.FormatFloat(math.Round(*value*10)/10, 'f', -1, 64)
}

// changeText writes a change with an arrow, or nothing when the values cannot be compared.
func changeText(name string, current, previous *float64) string {
	diff, ok := change(name, current, previous)
	if !ok {
		return ""
	}
	arrow := "→"
	if diff > 0 {
		arrow = "▲"
	} else if diff < 0 {
		arrow = "▼"
	}
	unit := "%"
	if catalog[name].kind == kindRate {
		unit = " pts"
	}
	return fmt.Sprintf("%s %s%s", arrow, strconv.FormatFloat(math.Abs(diff), 'f', -1, 64), unit)
}

// barValue is what a bar's length shows. Time brackets count the items in them.
func barValue(card models.Card, stat models.Stat, statistic string) *float64 {
	if card.Group == groupDuration && stat.Count != nil {
		count := float64(*stat.Count)
		return &count
	}
	return StatValue(stat, statistic)
}

// heights scales a trend to the height of the email's columns.
func heights(series []models.Stat, statistic string) []int {
	largest := 0.0
	for _, stat := range series {
		if value := StatValue(stat, statistic); value != nil {
			largest = max(largest, *value)
		}
	}
	out := make([]int, 0, len(series))
	for _, stat := range series {
		height := 0
		if value := StatValue(stat, statistic); value != nil && largest > 0 {
			height = int(math.Ceil(*value / largest * maxStripHeight))
		}
		out = append(out, height)
	}
	return out
}

// heatRows shades each weekday and hour by its share of the largest value. Like the page, it leaves out times measured on too few items.
func heatRows(name string, groups []models.Group, statistic string) []emailHeatRow {
	values, largest := map[string]float64{}, 0.0
	for _, group := range groups {
		stat := group.Values[name]
		if catalog[name].kind == kindDuration && (stat.Count == nil || *stat.Count < minHeatItems) {
			continue
		}
		if value := StatValue(stat, statistic); value != nil {
			values[group.ID] = *value
			largest = max(largest, *value)
		}
	}
	rows := make([]emailHeatRow, 0, 7)
	for day := 1; day <= 7; day++ {
		row := emailHeatRow{Day: weekday(day)}
		for hour := range 24 {
			shade := 0
			if value := values[strconv.Itoa(day*24+hour)]; value > 0 {
				shade = min(len(heatShades)-1, 1+int(value/largest*float64(len(heatShades)-1)))
			}
			row.Shades = append(row.Shades, heatShades[shade])
		}
		rows = append(rows, row)
	}
	return rows
}

// bucketText writes the date or hour a trend's point starts at.
func bucketText(key, size string) string {
	at, err := time.Parse(bucketKeyLayout, key)
	if err != nil {
		return key
	}
	switch size {
	case bucketHour:
		return at.Format("15:04")
	case bucketMonth:
		return at.Format("Jan 2006")
	}
	return at.Format("2 Jan")
}

func csvFile(name string, rows [][]string) (attachment.Attachment, error) {
	safe := make([][]string, 0, len(rows))
	for _, row := range rows {
		// Only the first column holds names.
		safe = append(safe, append([]string{CSVText(row[0])}, row[1:]...))
	}
	content, err := WriteCSV(safe)
	return attachment.Attachment{
		Name: name, Content: content, Size: len(content), ContentType: "text/csv",
		Header: attachment.MakeHeader("text/csv; charset=utf-8", "" /** contentID **/, name, "" /** encoding **/, "" /** disposition **/),
	}, err
}
