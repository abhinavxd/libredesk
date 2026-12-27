package report

import (
	"cmp"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/report/models"
)

const (
	statisticMedian  = "median"
	statisticAverage = "average"
	statisticP90     = "p90"

	noValue = "-"

	// maxDescribedGroups keeps a breakdown readable for the AI, which can ask for a narrower one.
	maxDescribedGroups = 60
	maxDescribedSmall  = 20
	fewItems           = 10
)

var (
	statistics = []string{statisticMedian, statisticAverage, statisticP90}

	// groupLabels name the breakdowns.
	groupLabels = map[string]string{
		groupAgent: "globals.terms.agent", groupTeam: "globals.terms.team", groupInbox: "globals.terms.inbox", "channel": "globals.terms.channel",
		"priority": "globals.terms.priority", "tag": "globals.terms.tag", groupContact: "globals.terms.contact", "started_by": "report.startedBy",
		groupRating: "globals.terms.rating", groupDuration: "globals.terms.time", "sla_policy": "globals.terms.slaPolicy", "sla_target": "report.target",
	}
	// rowLabels name the rows whose ID is a fixed word.
	rowLabels = map[string]string{
		"channel:email": "globals.terms.email", "channel:livechat": "globals.terms.liveChat", "channel:whatsapp": "globals.terms.whatsapp",
		"started_by:customer": "globals.terms.contact", "started_by:agent": "globals.terms.agent",
		"sla_target:first_response": "report.slaTarget.first_response", "sla_target:next_response": "report.slaTarget.next_response", "sla_target:resolution": "report.slaTarget.resolution",
		"agent:0": "globals.terms.unassigned", "team:0": "globals.terms.unassigned",
	}
)

// Describe writes a report as plain text for the AI, with times in words.
func (m *Manager) Describe(q models.Query, r models.Report, lowestFirst bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Period: %s to %s (%d days, %s)", r.From, r.To, countDays(r.From, r.To), r.Timezone)
	if r.PreviousFrom != "" {
		fmt.Fprintf(&b, ", compared with %s to %s", r.PreviousFrom, r.PreviousTo)
	}
	if q.BusinessHours {
		b.WriteString(". Times count business hours only")
	}
	b.WriteString(".\n\nTotals:\n")
	for _, name := range q.Metrics {
		metric := r.Metrics[name]
		fmt.Fprintf(&b, "- %s (%s): %s", m.i18n.T("report.metric."+name), name, describeStat(name, metric.Stat, q.BusinessHours))
		if metric.Previous != nil {
			fmt.Fprintf(&b, "; earlier period: %s%s", describeStat(name, *metric.Previous, q.BusinessHours), describeChange(name, StatValue(metric.Stat, q.Statistic), StatValue(*metric.Previous, q.Statistic)))
		}
		b.WriteByte('\n')
	}

	if len(r.Buckets) > 1 && q.Group == "" {
		fmt.Fprintf(&b, "\nBy %s:\n", r.Bucket)
		for _, name := range q.Metrics {
			series := r.Metrics[name].Series
			if len(series) == 0 {
				continue
			}
			points := make([]string, 0, len(series))
			for i, stat := range series {
				points = append(points, strings.TrimSuffix(r.Buckets[i], "T00:00")+" "+FormatValue(name, StatValue(stat, q.Statistic), q.BusinessHours))
			}
			fmt.Fprintf(&b, "- %s: %s\n", name, strings.Join(points, ", "))
		}
	}

	if q.Group == "" {
		return b.String()
	}
	fmt.Fprintf(&b, "\nBy %s, as id | name | %s, each with how many items it comes from and its change from the earlier period:\n", m.GroupLabel(q.Group), strings.Join(q.Metrics, " | "))
	if len(r.Groups) == 0 {
		b.WriteString("(nothing matched)\n")
		return b.String()
	}
	rows := r.Groups
	if q.Group != groupDuration && q.Group != groupRating {
		rows = sortByValue(rows, q.Metrics[0], q.Statistic, lowestFirst)
	}
	// A value from a few items would otherwise top every ranking by chance.
	var main, small []models.Group
	for _, row := range rows {
		if count := row.Values[q.Metrics[0]].Count; count != nil && *count < fewItems {
			small = append(small, row)
		} else {
			main = append(main, row)
		}
	}
	if r.HasMoreGroups {
		fmt.Fprintf(&b, "(only the %d largest are known)\n", maxOpenGroups)
	}
	m.describeRows(&b, q, r, main, maxDescribedGroups)
	if len(small) > 0 {
		fmt.Fprintf(&b, "From fewer than %d items, often chance:\n", fewItems)
		m.describeRows(&b, q, r, small, maxDescribedSmall)
	}
	return b.String()
}

// GroupLabel names a breakdown, such as Agent.
func (m *Manager) GroupLabel(group string) string {
	if key, ok := groupLabels[group]; ok {
		return m.i18n.T(key)
	}
	if group == groupHour || group == groupHourAsked {
		return "Weekday and hour"
	}
	return strings.TrimPrefix(group, groupAttribute)
}

// RowLabel names a row of a breakdown. Rows without a value have the ID 0, or an empty one for custom attributes.
func (m *Manager) RowLabel(q models.Query, row models.Group, brackets []int) string {
	group := q.Group
	if key, ok := rowLabels[group+":"+row.ID]; ok {
		return m.i18n.T(key)
	}
	id, _ := strconv.Atoi(row.ID)
	switch {
	case group == groupDuration && len(brackets) > 0:
		// How long a conversation has been unresolved is never counted in business hours.
		businessHours := q.BusinessHours && catalog[q.Metrics[0]].fact != unresolvedFact
		switch id {
		case 0:
			return m.i18n.Ts("report.under", "time", formatSpan(float64(brackets[0]), businessHours))
		case len(brackets):
			return m.i18n.Ts("report.over", "time", formatSpan(float64(brackets[id-1]), businessHours))
		}
		return m.i18n.Ts("report.between", "from", formatSpan(float64(brackets[id-1]), businessHours), "to", formatSpan(float64(brackets[id]), businessHours))
	case group == groupHour || group == groupHourAsked:
		return fmt.Sprintf("%s %02d:00", weekday(id/24), id%24)
	case group == groupRating:
		return row.ID + "/5"
	case strings.HasPrefix(group, groupAttribute) && row.ID != "":
		return row.ID
	case row.ID == "" || row.ID == "0" && row.Name == "" || row.ID == "0" && row.Name == "0":
		return m.i18n.T("globals.terms.none")
	case row.Name == "" && group == groupTeam:
		return m.i18n.Ts("report.deletedTeam", "id", row.ID)
	case row.Name == "":
		return row.ID
	}
	return row.Name
}

// FormatValue writes a metric's value, such as 2h 5m, 87.5% or 1204.
func FormatValue(name string, value *float64, businessHours bool) string {
	if value == nil {
		return noValue
	}
	switch catalog[name].kind {
	case kindDuration, kindMax:
		// Time online adds up over days, so it reads in hours.
		return formatSpan(*value, businessHours || name == metricOnline)
	case kindRate:
		return strconv.FormatFloat(math.Round(*value*10)/10, 'f', -1, 64) + "%"
	}
	if *value < 10 {
		return strconv.FormatFloat(math.Round(*value*10)/10, 'f', -1, 64)
	}
	return strconv.FormatFloat(math.Round(*value), 'f', -1, 64)
}

// StatValue returns the chosen statistic of a time metric, or the only value of any other.
func StatValue(stat models.Stat, statistic string) *float64 {
	if statistic == statisticAverage && stat.Average != nil {
		return stat.Average
	}
	if statistic == statisticP90 && stat.P90 != nil {
		return stat.P90
	}
	return stat.Value
}

// MetricNames returns every metric in a fixed order.
func MetricNames() []string {
	names := make([]string, 0, len(catalog))
	for name := range catalog {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// change returns how much a value moved, in points for rates and percent for the rest, or false when they cannot be compared.
func change(name string, current, previous *float64) (float64, bool) {
	if current == nil || previous == nil {
		return 0, false
	}
	diff := *current - *previous
	if catalog[name].kind != kindRate {
		if *previous == 0 {
			return 0, false
		}
		diff = diff / *previous * 100
	}
	if math.Abs(diff) < 10 {
		return math.Round(diff*10) / 10, true
	}
	return math.Round(diff), true
}

// describeRows writes the first rows of a breakdown.
func (m *Manager) describeRows(b *strings.Builder, q models.Query, r models.Report, rows []models.Group, limit int) {
	for _, row := range rows[:min(limit, len(rows))] {
		cells := []string{row.ID, m.RowLabel(q, row, r.Brackets)}
		for _, name := range q.Metrics {
			cell := FormatValue(name, StatValue(row.Values[name], q.Statistic), q.BusinessHours)
			if count := row.Values[name].Count; count != nil {
				cell += fmt.Sprintf(" (from %d)", *count)
			}
			if row.Previous != nil {
				cell += describeChange(name, StatValue(row.Values[name], q.Statistic), StatValue(row.Previous[name], q.Statistic))
			}
			cells = append(cells, cell)
		}
		b.WriteString(strings.Join(cells, " | ") + "\n")
	}
	if hidden := len(rows) - limit; hidden > 0 {
		fmt.Fprintf(b, "(%d more rows left out)\n", hidden)
	}
}

// describeStat writes a value with what it was measured on.
func describeStat(name string, stat models.Stat, businessHours bool) string {
	value := FormatValue(name, stat.Value, businessHours)
	switch {
	case stat.Value == nil:
		return "no data"
	case stat.Average != nil && stat.P90 != nil:
		value = fmt.Sprintf("median %s, average %s, 90th percentile %s", value, FormatValue(name, stat.Average, businessHours), FormatValue(name, stat.P90, businessHours))
	case stat.Hits != nil && stat.Count != nil:
		return fmt.Sprintf("%s (%d of %d)", value, *stat.Hits, *stat.Count)
	}
	if stat.Count != nil {
		value += fmt.Sprintf(" (measured on %d)", *stat.Count)
	}
	return value
}

// describeChange writes the difference from the earlier period, or nothing when they cannot be compared.
func describeChange(name string, current, previous *float64) string {
	diff, ok := change(name, current, previous)
	if !ok {
		return ""
	}
	unit := "%"
	if catalog[name].kind == kindRate {
		unit = " points"
	}
	return fmt.Sprintf(" (change %+g%s)", diff, unit)
}

// formatSpan writes seconds with its two largest units. Working time has no 24 hour days, so it stays in hours.
func formatSpan(seconds float64, businessHours bool) string {
	total := int(math.Round(seconds))
	units := []struct {
		size int
		name string
	}{{86400, "d"}, {3600, "h"}, {60, "m"}}
	if businessHours {
		units = units[1:]
	}
	for i, unit := range units {
		if total < unit.size {
			continue
		}
		text := strconv.Itoa(total/unit.size) + unit.name
		if i+1 < len(units) {
			if rest := total % unit.size / units[i+1].size; rest > 0 {
				text += " " + strconv.Itoa(rest) + units[i+1].name
			}
		}
		return text
	}
	return strconv.Itoa(total) + "s"
}

// formatDates writes a period such as 1 Dec - 7 Dec 2026.
func formatDates(from, to string) string {
	start, startErr := time.Parse(time.DateOnly, from)
	end, endErr := time.Parse(time.DateOnly, to)
	switch {
	case startErr != nil || endErr != nil:
		return ""
	case from == to:
		return start.Format("2 Jan 2006")
	case start.Year() == end.Year():
		return start.Format("2 Jan") + " - " + end.Format("2 Jan 2006")
	}
	return start.Format("2 Jan 2006") + " - " + end.Format("2 Jan 2006")
}

// weekday names an ISO weekday, where 1 is Monday.
func weekday(iso int) string {
	return time.Weekday(iso % 7).String()[:3]
}

// isTime reports whether a metric has a median, an average and a 90th percentile.
func isTime(name string) bool {
	return catalog[name].kind == kindDuration && name != metricOnline
}

// sortByValue orders rows by a metric's value, with rows without one last. Reports order them by how many items they hold.
func sortByValue(groups []models.Group, name, statistic string, lowestFirst bool) []models.Group {
	sorted := slices.Clone(groups)
	slices.SortStableFunc(sorted, func(a, b models.Group) int {
		x, y := StatValue(a.Values[name], statistic), StatValue(b.Values[name], statistic)
		switch {
		case x == nil && y == nil:
			return 0
		case x == nil:
			return 1
		case y == nil:
			return -1
		case lowestFirst:
			return cmp.Compare(*x, *y)
		}
		return cmp.Compare(*y, *x)
	})
	return sorted
}

// countDays returns how many days a period covers, including its last one.
func countDays(from, to string) int {
	start, startErr := time.Parse(time.DateOnly, from)
	end, endErr := time.Parse(time.DateOnly, to)
	if startErr != nil || endErr != nil {
		return 0
	}
	return int(end.Sub(start).Hours()/24) + 1
}
