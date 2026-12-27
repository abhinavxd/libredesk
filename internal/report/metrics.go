package report

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	authzmodels "github.com/abhinavxd/libredesk/internal/authz/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/report/models"
	"github.com/abhinavxd/libredesk/internal/stringutil"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/lib/pq"
)

const (
	kindCount    = "count"
	kindRate     = "rate"
	kindDuration = "duration"
	kindMax      = "max"
	kindPerHour  = "per_hour"

	bucketHour  = "hour"
	bucketDay   = "day"
	bucketWeek  = "week"
	bucketMonth = "month"

	metricBacklog = "backlog"
	metricOnline  = "online_time"

	groupAgent     = "agent"
	groupTeam      = "team"
	groupInbox     = "inbox"
	groupContact   = "contact"
	groupDuration  = "duration"
	groupRating    = "rating"
	groupHour      = "hour_of_week"
	groupHourAsked = "hour_asked"
	groupAttribute = "attribute:"

	bucketKeyLayout = "2006-01-02T15:04"
	// hourKeyLayout drops the minutes, since a few clock changes move the time by half an hour.
	hourKeyLayout = "2006-01-02T15:00"

	maxRangeDays = 731
	// maxGroupRows caps a breakdown's rows. Contacts and attribute values keep only the maxOpenGroups largest.
	maxGroupRows  = 5000
	maxOpenGroups = 100

	// minWordLength is the shortest text the message index can look up.
	minWordLength = 3
	maxWords      = 10

	// minOnlineSeconds is the online time needed before work per hour online means anything.
	minOnlineSeconds = 3600

	parallelQueries = 4
	queryTimeout    = 60 * time.Second
)

var (
	responseBrackets   = []int{5 * 60, 15 * 60, 3600, 4 * 3600, 8 * 3600, 24 * 3600}
	resolutionBrackets = []int{3600, 4 * 3600, 24 * 3600, 3 * 86400, 7 * 86400}
	ageBrackets        = []int{24 * 3600, 3 * 86400, 7 * 86400, 14 * 86400, 30 * 86400}

	createdFact  = &fact{query: func(q queries) string { return q.Created }}
	messagesFact = &fact{query: func(q queries) string { return q.MessagesReceived }}
	repliedFact  = &fact{
		query: func(q queries) string { return q.Replied }, seconds: "f.seconds", brackets: responseBrackets,
		// The hour the customer started waiting shows which hours lack cover.
		groups: map[string]string{groupHourAsked: "f.at - MAKE_INTERVAL(secs => f.seconds)"},
	}
	assignedFact = &fact{query: func(q queries) string { return q.Assigned }, seconds: "f.seconds", brackets: responseBrackets}
	resolvedFact = &fact{
		query: func(q queries) string { return q.Resolved }, seconds: "f.seconds", brackets: resolutionBrackets,
	}
	surveysFact = &fact{query: func(q queries) string { return q.SurveysSent }}
	ratingsFact = &fact{
		query: func(q queries) string { return q.SurveyRatings }, groups: map[string]string{groupRating: "f.rating"},
		value: "MIN(f.rating)", unit: "rating", detail: "MAX(f.feedback)", order: "m.value, m.at DESC",
	}
	slaFact = &fact{
		query:  func(q queries) string { return q.SLATargets },
		groups: map[string]string{"sla_policy": "f.sla_policy_id", "sla_target": "f.target"},
		detail: "STRING_AGG(DISTINCT f.target, ',')",
	}
	aiFact         = &fact{query: func(q queries) string { return q.AIConversations }}
	unresolvedFact = &fact{
		query: func(q queries) string { return q.Unresolved }, seconds: "f.seconds", brackets: ageBrackets,
		value: "MAX(f.seconds)", unit: kindDuration, order: "m.value DESC NULLS LAST",
	}
	// backlogFact only lists conversations. backlogTrend and backlogBreakdown count them.
	backlogFact = &fact{
		query: func(q queries) string { return q.Backlog },
		value: "MAX(f.seconds)", unit: kindDuration, order: "m.value DESC NULLS LAST",
	}

	catalog = map[string]metric{
		"created":                {fact: createdFact, kind: kindCount},
		"messages_received":      {fact: messagesFact, kind: kindCount},
		"replies":                {fact: repliedFact, kind: kindCount},
		"first_response_time":    {fact: repliedFact, kind: kindDuration, where: "f.is_first"},
		"response_time":          {fact: repliedFact, kind: kindDuration},
		"agent_response_time":    {fact: repliedFact, kind: kindDuration, column: "f.held_seconds", businessColumn: "f.held_business_seconds"},
		"resolved":               {fact: resolvedFact, kind: kindCount, where: "f.is_last"},
		"assigned":               {fact: assignedFact, kind: kindCount, where: "f.agent_id IS NOT NULL"},
		"assignment_time":        {fact: assignedFact, kind: kindDuration, where: "f.is_first"},
		"transfers":              {fact: assignedFact, kind: kindCount, where: "f.is_transfer"},
		"resolution_time":        {fact: resolvedFact, kind: kindDuration, where: "f.is_first"},
		"full_resolution_time":   {fact: resolvedFact, kind: kindDuration, where: "f.is_last"},
		"active_resolution_time": {fact: resolvedFact, kind: kindDuration, where: "f.is_last", column: "f.active_seconds", businessColumn: "f.active_business_seconds"},
		"agent_resolution_time":  {fact: resolvedFact, kind: kindDuration, where: "f.is_last", column: "f.held_seconds", businessColumn: "f.held_business_seconds"},
		"reopen_rate":            {fact: resolvedFact, kind: kindRate, hits: "f.is_reopened", list: "f.is_reopened"},
		"one_reply_rate":         {fact: resolvedFact, kind: kindRate, where: "f.is_last AND f.replies > 0", hits: "f.replies = 1 AND NOT f.is_reopened", list: "f.replies = 1 AND NOT f.is_reopened"},
		"sla_rate":               {fact: slaFact, kind: kindRate, hits: "f.is_met", list: "NOT f.is_met"},
		"sla_missed":             {fact: slaFact, kind: kindCount, where: "NOT f.is_met"},
		"csat_ratings":           {fact: ratingsFact, kind: kindCount},
		"csat_score":             {fact: ratingsFact, kind: kindRate, hits: "f.rating >= 4"},
		"ai_csat_score":          {fact: ratingsFact, kind: kindRate, where: "f.is_ai", hits: "f.rating >= 4"},
		"csat_response_rate":     {fact: surveysFact, kind: kindRate, hits: "f.rating > 0", list: "f.rating > 0"},
		"ai_conversations":       {fact: aiFact, kind: kindCount, distinct: true},
		"ai_resolution_rate":     {fact: aiFact, kind: kindRate, distinct: true, hits: "f.is_ai_resolved", list: "f.is_ai_resolved"},
		"ai_handoff_rate":        {fact: aiFact, kind: kindRate, distinct: true, hits: "f.is_handed_off", list: "f.is_handed_off"},
		metricBacklog:            {fact: backlogFact, kind: kindCount},
		metricOnline:             {kind: kindDuration},
		"replies_per_hour":       {kind: kindPerHour},
		"resolved_per_hour":      {kind: kindPerHour},

		// These describe the desk right now and ignore the period.
		"unresolved":   {fact: unresolvedFact, kind: kindCount},
		"open":         {fact: unresolvedFact, kind: kindCount, where: "f.is_open"},
		"on_hold":      {fact: unresolvedFact, kind: kindCount, where: "NOT f.is_open"},
		"unassigned":   {fact: unresolvedFact, kind: kindCount, where: "f.is_open AND f.agent_id IS NULL"},
		"waiting":      {fact: unresolvedFact, kind: kindCount, where: "f.waiting_seconds IS NOT NULL", column: "f.waiting_seconds"},
		"longest_wait": {fact: unresolvedFact, kind: kindMax, where: "f.waiting_seconds IS NOT NULL", column: "f.waiting_seconds"},
		"overdue":      {fact: unresolvedFact, kind: kindCount, where: "f.due_seconds <= 0", column: "-f.due_seconds"},
		"due_soon":     {fact: unresolvedFact, kind: kindCount, where: "f.due_seconds BETWEEN 1 AND 3600", column: "f.due_seconds", order: "m.value"},
	}

	likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

	// perHour names the count that each metric per hour online divides.
	perHour = map[string]string{"replies_per_hour": "replies", "resolved_per_hour": "resolved"}

	// commonGroups are the breakdowns every metric supports. c is the conversation, i its inbox and t one of its tags.
	commonGroups = map[string]string{
		groupAgent:   "f.agent_id",
		groupTeam:    "f.team_id",
		groupInbox:   "c.inbox_id",
		"channel":    "i.channel",
		"priority":   "c.priority_id",
		"tag":        "t.tag_id",
		groupContact: "c.contact_id",
		// The first message is outgoing when an agent wrote to the customer first.
		"started_by": `(
			SELECT CASE m.type WHEN 'incoming' THEN 'customer' ELSE 'agent' END FROM conversation_messages m
			WHERE m.conversation_id = f.conversation_id AND m.type IN ('incoming', 'outgoing') ORDER BY m.created_at, m.id LIMIT 1)`,
	}
)

// fact is a kind of recorded thing that metrics count, read by one query in queries.sql.
type fact struct {
	query func(q queries) string
	// seconds is the column to split into duration brackets, which end at the given number of seconds.
	seconds  string
	brackets []int
	groups   map[string]string
	// value, detail and order shape the conversation list behind the fact's numbers.
	value, unit, detail, order string
}

// metric aggregates a fact. A rate is the share of rows matching both conditions among rows matching where.
type metric struct {
	fact  *fact
	kind  string
	where string
	hits  string
	// list narrows the conversation list to the rows worth reading, such as missed targets.
	list string
	// column is the seconds to measure and list when they differ from the fact's own.
	column string
	// businessColumn is the same time in working seconds.
	businessColumn string
	// order overrides the fact's order in the conversation list.
	order    string
	distinct bool
}

// period is a stretch of time with its buckets.
type period struct {
	start, end time.Time
	buckets    []bucket
}

// bucket is one point of a trend. key is its local start as the database writes it.
type bucket struct {
	key   string
	start time.Time
}

// plan is a validated query.
type plan struct {
	models.Query
	loc      *time.Location
	days     int
	current  period
	previous period
	// largest holds the groups that a breakdown lists first, in order.
	largest []string
}

// binder collects query arguments and hands out their placeholders.
type binder struct{ args []any }

// OnlineSince returns when agents' online time was first recorded.
func (m *Manager) OnlineSince(ctx context.Context) (time.Time, error) {
	var since []time.Time
	if err := m.read(ctx, &since, m.q.OnlineSince); err != nil {
		return time.Time{}, m.queryError(err, "error fetching the start of online time")
	}
	return since[0], nil
}

// CheckWords refuses a search in customer messages by a person who may not read messages.
func (m *Manager) CheckWords(q models.Query, user umodels.User) error {
	if len(q.Words) > 0 && !slices.Contains(user.Permissions, authzmodels.PermMessagesRead) {
		return envelope.NewError(envelope.PermissionError, m.i18n.T("status.deniedPermission"), nil)
	}
	return nil
}

// Limit returns the query cut to what a person may see. Without access to every report it covers only their own teams.
func (m *Manager) Limit(q models.Query, user umodels.User) (models.Query, error) {
	denied := envelope.NewError(envelope.PermissionError, m.i18n.T("status.deniedPermission"), nil)
	// This breakdown names contacts, including ones whose conversations the person may not open.
	if q.Group == groupContact && !slices.Contains(user.Permissions, authzmodels.PermContactsReadAll) {
		return q, denied
	}
	if err := m.CheckWords(q, user); err != nil {
		return q, err
	}
	if slices.Contains(user.Permissions, authzmodels.PermReportsManage) {
		return q, nil
	}
	if !slices.Contains(user.Permissions, authzmodels.PermReportsReadTeam) {
		return q, denied
	}
	teams := user.Teams.IDs()
	if len(q.TeamIDs) > 0 {
		teams = slices.DeleteFunc(slices.Clone(q.TeamIDs), func(id int) bool { return !slices.Contains(user.Teams.IDs(), id) })
	}
	// No team filter means every team, so an empty list has to stop here.
	if len(teams) == 0 {
		return q, denied
	}
	q.TeamIDs = teams
	return q, nil
}

// Metrics computes the requested metrics for a period, with the period before it, a trend and a breakdown when asked.
func (m *Manager) Metrics(ctx context.Context, q models.Query) (models.Report, error) {
	p, err := m.plan(q)
	if err != nil {
		return models.Report{}, err
	}
	report := models.Report{
		From: q.From, To: q.To, Timezone: p.loc.String(), Bucket: p.Bucket, Buckets: p.current.keys(),
		Metrics: make(map[string]models.Metric, len(q.Metrics)), Groups: []models.Group{},
	}
	periods := []period{p.current}
	if p.Compare {
		periods = append(periods, p.previous)
		report.PreviousFrom = p.previous.start.Format(time.DateOnly)
		report.PreviousTo = p.current.start.AddDate(0, 0, -1).Format(time.DateOnly)
		report.PreviousBuckets = p.previous.keys()
	}

	if p.largest, err = m.largestGroups(ctx, p); err != nil {
		return report, m.queryError(err, "error fetching largest report groups")
	}

	names := map[*fact][]string{}
	for _, name := range q.Metrics {
		if catalog[name].fact != nil && name != metricBacklog {
			names[catalog[name].fact] = append(names[catalog[name].fact], name)
		}
	}

	var (
		tasks  []func(context.Context) error
		mu     sync.Mutex
		totals = make([]map[string]map[string]models.Stat, len(periods))
		groups = make([]map[string]map[string]models.Stat, len(periods))
	)
	collect := func(into []map[string]map[string]models.Stat, i int, rows map[string]map[string]models.Stat) {
		mu.Lock()
		defer mu.Unlock()
		if into[i] == nil {
			into[i] = map[string]map[string]models.Stat{}
		}
		for key, stats := range rows {
			if into[i][key] == nil {
				into[i][key] = map[string]models.Stat{}
			}
			for name, stat := range stats {
				into[i][key][name] = stat
			}
		}
	}
	for i, period := range periods {
		for f, metrics := range names {
			// The unresolved list describes this moment, so there is no earlier period to compare with.
			if f == unresolvedFact && i > 0 {
				continue
			}
			tasks = append(tasks, func(ctx context.Context) error {
				rows, err := m.trend(ctx, p, f, metrics, period)
				collect(totals, i, rows)
				return err
			})
			if p.Group != "" {
				tasks = append(tasks, func(ctx context.Context) error {
					rows, err := m.breakdown(ctx, p, f, metrics, period)
					collect(groups, i, rows)
					return err
				})
			}
			if p.Group == groupDuration {
				report.Brackets = f.brackets
			}
		}
	}
	if slices.Contains(q.Metrics, metricBacklog) {
		tasks = append(tasks, func(ctx context.Context) error {
			rows, err := m.backlogTrend(ctx, p, periods)
			for i := range rows {
				collect(totals, i, rows[i])
			}
			return err
		})
		if p.Group != "" {
			tasks = append(tasks, func(ctx context.Context) error {
				rows, err := m.backlogBreakdown(ctx, p, periods)
				for i := range rows {
					collect(groups, i, rows[i])
				}
				return err
			})
		}
	}
	if slices.Contains(q.Metrics, metricOnline) {
		for i, period := range periods {
			tasks = append(tasks, func(ctx context.Context) error {
				total, agents, err := m.onlineTime(ctx, p, period)
				collect(totals, i, total)
				if p.Group != "" {
					collect(groups, i, agents)
				}
				return err
			})
		}
	}
	for _, name := range q.Metrics {
		if catalog[name].kind != kindPerHour {
			continue
		}
		for i, period := range periods {
			tasks = append(tasks, func(ctx context.Context) error {
				total, agents, err := m.workPerHour(ctx, p, name, period)
				collect(totals, i, total)
				if p.Group != "" {
					collect(groups, i, agents)
				}
				return err
			})
		}
	}
	if err := m.run(ctx, tasks); err != nil {
		return models.Report{}, err
	}

	for _, name := range q.Metrics {
		kind := catalog[name].kind
		result := models.Metric{Kind: kind, Stat: statOf(totals[0], "", name)}
		if catalog[name].fact == unresolvedFact {
			report.Metrics[name] = result
			continue
		}
		// Online time and work per hour are measured for the whole period only.
		hasTrend := name != metricOnline && kind != kindPerHour
		if hasTrend {
			result.Series = series(totals[0], p.current.keys(), name)
		}
		if len(periods) > 1 {
			previous := statOf(totals[1], "", name)
			result.Previous = &previous
			if hasTrend {
				result.PreviousSeries = series(totals[1], p.previous.keys(), name)
			}
		}
		report.Metrics[name] = result
	}
	if p.Group != "" {
		if report.Groups, report.HasMoreGroups, err = m.groups(ctx, p, groups); err != nil {
			return models.Report{}, err
		}
	}
	return report, nil
}

// Conversations lists the conversations behind a metric, one row each, limited to the ones the user may open.
func (m *Manager) Conversations(ctx context.Context, q models.Query, user umodels.User) (models.ConversationList, error) {
	var list models.ConversationList
	if len(q.Metrics) != 1 || catalog[q.Metrics[0]].fact == nil {
		return list, envelope.NewError(envelope.InputError, m.i18n.T("globals.messages.invalidFilters"), nil)
	}
	p, err := m.plan(q)
	if err != nil {
		return list, err
	}
	at := slices.Index(p.current.keys(), q.At)
	if q.At != "" && at < 0 {
		return list, envelope.NewError(envelope.InputError, m.i18n.T("globals.messages.invalidFilters"), nil)
	}
	// The backlog is what was left at the end of a bucket, and every other metric is what happened during it.
	if at >= 0 && q.Metrics[0] == metricBacklog {
		p.current.end = p.current.bucketEnds()[at]
	}

	definition := catalog[q.Metrics[0]]
	value, unit, order, detail := definition.shape(p.BusinessHours)
	b := binder{args: []any{p.current.start, p.current.end}}
	conditions := append(p.filters(&b), and(definition.where, definition.list))
	if definition.kind == kindDuration {
		conditions = append(conditions, definition.seconds(p.BusinessHours)+" IS NOT NULL")
	}
	if p.Group != "" {
		conditions = append(conditions, fmt.Sprintf("%s = %s", p.groupKey(&b, definition.fact), b.bind(p.GroupID)))
	}
	if at >= 0 && q.Metrics[0] != metricBacklog {
		conditions = append(conditions, fmt.Sprintf("%s = %s", p.bucketKey(&b), b.bind(q.At)))
	}
	matched := fmt.Sprintf(`
		WITH matched AS (
			SELECT f.conversation_id, MAX(f.at) AS at, (%s)::BIGINT AS value, (%s)::TEXT AS detail, COUNT(*) AS events
			FROM (%s) f %s WHERE %s GROUP BY f.conversation_id
		)`, value, detail, definition.fact.query(m.q), joins(p.Query), and(conditions...))
	access := accessCondition(&b, user)

	var counts []struct {
		Total   int `db:"total"`
		Visible int `db:"visible"`
		Events  int `db:"events"`
	}
	if err := m.read(ctx, &counts, fmt.Sprintf(`%s
		SELECT COUNT(*) AS total, COUNT(*) FILTER (WHERE %s) AS visible, COALESCE(SUM(m.events), 0) AS events
		FROM matched m JOIN conversations c ON c.id = m.conversation_id`, matched, access), b.args...); err != nil {
		return list, m.queryError(err, "error counting report conversations")
	}

	if definition.distinct {
		counts[0].Events = counts[0].Total
	}
	list = models.ConversationList{Results: []models.Conversation{}, Total: counts[0].Visible, Hidden: counts[0].Total - counts[0].Visible, Events: counts[0].Events, Page: q.Page, PerPage: q.PageSize, Unit: unit}
	if err := m.read(ctx, &list.Results, fmt.Sprintf(`%s
		SELECT c.uuid, c.reference_number, COALESCE(c.subject, '') AS subject,
			TRIM(CONCAT(contact.first_name, ' ', contact.last_name)) AS contact, TRIM(CONCAT(agent.first_name, ' ', agent.last_name)) AS agent,
			COALESCE(team.name, '') AS team, i.name AS inbox, i.channel, s.name AS status, m.at, m.value, m.detail, m.events
		FROM matched m
		JOIN conversations c ON c.id = m.conversation_id
		JOIN users contact ON contact.id = c.contact_id
		JOIN inboxes i ON i.id = c.inbox_id
		JOIN conversation_statuses s ON s.id = c.status_id
		LEFT JOIN users agent ON agent.id = c.assigned_user_id
		LEFT JOIN teams team ON team.id = c.assigned_team_id
		WHERE %s
		ORDER BY %s, c.id DESC
		LIMIT %s OFFSET %s`, matched, access, order, b.bind(q.PageSize), b.bind((q.Page-1)*q.PageSize)), b.args...); err != nil {
		return list, m.queryError(err, "error fetching report conversations")
	}
	return list, nil
}

func (b *binder) bind(value any) string {
	b.args = append(b.args, value)
	return "$" + strconv.Itoa(len(b.args))
}

// trend returns a fact's metrics for the whole period under "" and for each bucket under its start.
func (m *Manager) trend(ctx context.Context, p plan, f *fact, names []string, span period) (map[string]map[string]models.Stat, error) {
	b := binder{args: []any{span.start, span.end}}
	where := and(p.filters(&b)...)
	if f == unresolvedFact {
		return m.rows(ctx, fmt.Sprintf(`SELECT '' AS key, %s AS stats FROM (%s) f %s WHERE %s`,
			aggregates(names, p.BusinessHours), f.query(m.q), joins(p.withoutGroup()), where), b.args)
	}
	bucket := p.bucketKey(&b)
	return m.rows(ctx, fmt.Sprintf(`
		SELECT COALESCE(bucket, '') AS key, %s AS stats
		FROM (SELECT f.*, %s AS bucket FROM (%s) f %s WHERE %s) f
		GROUP BY GROUPING SETS ((), (bucket))`,
		aggregates(names, p.BusinessHours), bucket, f.query(m.q), joins(p.withoutGroup()), where), b.args)
}

// breakdown returns a fact's metrics for each group. Conversations without a value for the group are under "0".
func (m *Manager) breakdown(ctx context.Context, p plan, f *fact, names []string, span period) (map[string]map[string]models.Stat, error) {
	b := binder{args: []any{span.start, span.end}}
	key := p.groupKey(&b, f)
	where := and(p.filters(&b)...)
	// The groups to list come first, so the limit never cuts one of them.
	return m.rows(ctx, fmt.Sprintf(`
		SELECT key, stats FROM (
			SELECT %s AS key, %s AS stats
			FROM (%s) f %s WHERE %s
			GROUP BY 1
		) g
		ORDER BY key = ANY(%s::TEXT[]) DESC, COALESCE(stats->'%[7]s'->>'count', stats->'%[7]s'->>'value', '0')::NUMERIC DESC, key LIMIT %[8]d`,
		key, aggregates(names, p.BusinessHours), f.query(m.q), joins(p.Query), where, b.bind(pq.Array(p.largest)), names[0], maxGroupRows), b.args)
}

// largestGroups returns the groups to list, ordered by the first metric. The next metrics fill the places it leaves empty.
func (m *Manager) largestGroups(ctx context.Context, p plan) ([]string, error) {
	if !p.hasOpenGroup() {
		return nil, nil
	}
	ids := make([]string, 0, maxOpenGroups)
	for _, metric := range p.Metrics {
		var (
			rows map[string]map[string]models.Stat
			err  error
		)
		if metric == metricBacklog {
			var periods []map[string]map[string]models.Stat
			if periods, err = m.backlogBreakdown(ctx, p, []period{p.current}); err == nil {
				rows = periods[0]
			}
		} else {
			rows, err = m.breakdown(ctx, p, catalog[metric].fact, []string{metric}, p.current)
		}
		if err != nil {
			return nil, err
		}
		groups := make([]models.Group, 0, len(rows))
		for key, stats := range rows {
			groups = append(groups, models.Group{ID: key, Values: stats})
		}
		slices.SortFunc(groups, largestFirst(metric))
		for _, group := range groups {
			if len(ids) == maxOpenGroups {
				return ids, nil
			}
			if !slices.Contains(ids, group.ID) {
				ids = append(ids, group.ID)
			}
		}
	}
	return ids, nil
}

// read runs a report query once a slot is free. Parallel workers are off because they need more than the 64 MB of shared memory PostgreSQL gets in Docker.
func (m *Manager) read(ctx context.Context, dest any, query string, args ...any) error {
	ctx, cancel := context.WithTimeout(ctx, queryTimeout)
	defer cancel()
	select {
	case m.slots <- struct{}{}:
		defer func() { <-m.slots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	tx, err := m.db.BeginTxx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// Compiling a query first (jit) can take longer than running it.
	if _, err := tx.ExecContext(ctx, "SET LOCAL max_parallel_workers_per_gather = 0; SET LOCAL jit = off"); err != nil {
		return err
	}
	return tx.SelectContext(ctx, dest, query, args...)
}

// rows runs an aggregate query and returns its stats by key.
func (m *Manager) rows(ctx context.Context, query string, args []any) (map[string]map[string]models.Stat, error) {
	var rows []struct {
		Key   string `db:"key"`
		Stats []byte `db:"stats"`
	}
	if err := m.read(ctx, &rows, query, args...); err != nil {
		return nil, err
	}
	out := make(map[string]map[string]models.Stat, len(rows))
	for _, row := range rows {
		var stats map[string]models.Stat
		if err := json.Unmarshal(row.Stats, &stats); err != nil {
			return nil, err
		}
		out[row.Key] = stats
	}
	return out, nil
}

// backlogTrend returns how many conversations were unresolved at the end of each period and each of its buckets.
func (m *Manager) backlogTrend(ctx context.Context, p plan, periods []period) ([]map[string]map[string]models.Stat, error) {
	var moments []time.Time
	for i := len(periods) - 1; i >= 0; i-- {
		moments = append(moments, periods[i].bucketEnds()...)
	}
	counts, err := m.backlog(ctx, p, false /** grouped **/, moments)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]map[string]models.Stat, len(periods))
	next := 0
	for i := len(periods) - 1; i >= 0; i-- {
		out[i] = map[string]map[string]models.Stat{}
		for _, key := range periods[i].keys() {
			stat := map[string]models.Stat{metricBacklog: countStat(0)}
			if values, ok := counts[""]; ok {
				stat[metricBacklog] = countStat(values[next])
			}
			out[i][key], out[i][""] = stat, stat
			next++
		}
	}
	return out, nil
}

// backlogBreakdown returns how many conversations each group had unresolved at the end of each period.
func (m *Manager) backlogBreakdown(ctx context.Context, p plan, periods []period) ([]map[string]map[string]models.Stat, error) {
	var moments []time.Time
	for i := len(periods) - 1; i >= 0; i-- {
		moments = append(moments, periods[i].end)
	}
	counts, err := m.backlog(ctx, p, true /** grouped **/, moments)
	if err != nil {
		return nil, err
	}
	out := make([]map[string]map[string]models.Stat, len(periods))
	for i := range periods {
		out[i] = map[string]map[string]models.Stat{}
		for key, values := range counts {
			if value := values[len(periods)-1-i]; value != 0 {
				out[i][key] = map[string]models.Stat{metricBacklog: countStat(value)}
			}
		}
	}
	return out, nil
}

// backlog returns the unresolved count at each moment by group, or under "" when not grouped. Moments must be ascending.
func (m *Manager) backlog(ctx context.Context, p plan, grouped bool, moments []time.Time) (map[string][]int, error) {
	b := binder{args: []any{pq.Array(moments)}}
	key, tables := "''", joins(p.withoutGroup())
	if grouped {
		key, tables = p.groupKey(&b, createdFact), joins(p.Query)
	}
	where := and(p.filters(&b)...)
	var rows []struct {
		Key           string `db:"key"`
		FirstMoment   int    `db:"first_moment"`
		LastMoment    int    `db:"last_moment"`
		Conversations int    `db:"conversations"`
	}
	if err := m.read(ctx, &rows, fmt.Sprintf(`
		SELECT %s AS key, f.first_moment, f.last_moment, COUNT(*) AS conversations
		FROM (%s) f %s WHERE %s GROUP BY 1, 2, 3`, key, m.q.BacklogSpans, tables, where), b.args...); err != nil {
		return nil, err
	}
	out := map[string][]int{}
	for _, row := range rows {
		if out[row.Key] == nil {
			out[row.Key] = make([]int, len(moments))
		}
		for i := row.FirstMoment; i <= row.LastMoment; i++ {
			out[row.Key][i] += row.Conversations
		}
	}
	return out, nil
}

// onlineTime returns how long agents were online in a period, in total under "" and by agent. Agents without a recorded status have no value.
func (m *Manager) onlineTime(ctx context.Context, p plan, span period) (total, agents map[string]map[string]models.Stat, err error) {
	var rows []struct {
		Key     string  `db:"key"`
		Seconds float64 `db:"seconds"`
	}
	if err := m.read(ctx, &rows, m.q.OnlineTime, span.start, span.end, pq.Array(intsOrEmpty(p.AgentIDs)), pq.Array(intsOrEmpty(p.TeamIDs))); err != nil {
		return nil, nil, err
	}
	sum := 0.0
	agents = make(map[string]map[string]models.Stat, len(rows))
	for _, row := range rows {
		sum += row.Seconds
		agents[row.Key] = map[string]models.Stat{metricOnline: {Value: &row.Seconds}}
	}
	if len(rows) == 0 {
		return nil, agents, nil
	}
	return map[string]map[string]models.Stat{"": {metricOnline: {Value: &sum}}}, agents, nil
}

// workPerHour returns a count divided by the hours agents were online, in total under "" and by agent. It starts when online time was first recorded.
func (m *Manager) workPerHour(ctx context.Context, p plan, name string, span period) (total, agents map[string]map[string]models.Stat, err error) {
	since, err := m.OnlineSince(ctx)
	if err != nil {
		return nil, nil, err
	}
	if since.After(span.start) {
		span.start = since
	}
	if !span.start.Before(span.end) {
		return nil, nil, nil
	}
	_, online, err := m.onlineTime(ctx, p, span)
	if err != nil {
		return nil, nil, err
	}
	base := perHour[name]
	p.Group = groupAgent
	counts, err := m.breakdown(ctx, p, catalog[base].fact, []string{base}, span)
	if err != nil {
		return nil, nil, err
	}
	total, agents = map[string]map[string]models.Stat{}, map[string]map[string]models.Stat{}
	add := func(out map[string]map[string]models.Stat, key string, count, seconds float64) {
		if seconds >= minOnlineSeconds {
			value := count / (seconds / 3600)
			out[key] = map[string]models.Stat{name: {Value: &value}}
		}
	}
	// The total leaves out work by AI assistants and people without online time, as no hours stand against it.
	var allCount, allSeconds float64
	for id, stats := range online {
		count, seconds := *statOf(counts, id, base).Value, *stats[metricOnline].Value
		allCount, allSeconds = allCount+count, allSeconds+seconds
		add(agents, id, count, seconds)
	}
	add(total, "", allCount, allSeconds)
	return total, agents, nil
}

// groups merges both periods of a breakdown, names the rows and sorts them by the first metric. It also returns whether rows were left out.
func (m *Manager) groups(ctx context.Context, p plan, periods []map[string]map[string]models.Stat) ([]models.Group, bool, error) {
	keys := map[string]struct{}{}
	for _, rows := range periods {
		for key := range rows {
			keys[key] = struct{}{}
		}
	}
	out := make([]models.Group, 0, len(keys))
	for key := range keys {
		group := models.Group{ID: key, Name: key, Values: map[string]models.Stat{}}
		if len(periods) > 1 {
			group.Previous = map[string]models.Stat{}
		}
		for _, name := range p.Metrics {
			group.Values[name] = statOf(periods[0], key, name)
			if group.Previous != nil {
				group.Previous[name] = statOf(periods[1], key, name)
			}
		}
		out = append(out, group)
	}
	rank := map[string]int{}
	for i, id := range p.largest {
		rank[id] = i - len(p.largest)
	}
	bySize := largestFirst(p.Metrics[0])
	slices.SortFunc(out, func(a, b models.Group) int { return cmp.Or(cmp.Compare(rank[a.ID], rank[b.ID]), bySize(a, b)) })
	hasMore := p.hasOpenGroup() && len(out) > maxOpenGroups
	if hasMore {
		out = out[:maxOpenGroups]
	}

	query := map[string]string{
		groupAgent: m.q.UserNames, groupContact: m.q.UserNames, groupTeam: m.q.TeamNames, groupInbox: m.q.InboxNames,
		"tag": m.q.TagNames, "priority": m.q.PriorityNames, "sla_policy": m.q.SLAPolicyNames,
	}[p.Group]
	if query == "" {
		return out, hasMore, nil
	}
	ids := make([]string, 0, len(out))
	for _, group := range out {
		ids = append(ids, group.ID)
	}
	var names []struct {
		ID        string `db:"id"`
		Name      string `db:"name"`
		AvatarURL string `db:"avatar_url"`
		Type      string `db:"type"`
	}
	if err := m.read(ctx, &names, query, pq.Array(ids)); err != nil {
		return nil, false, m.queryError(err, "error fetching report group names")
	}
	for i := range out {
		out[i].Name = ""
		for _, name := range names {
			if name.ID == out[i].ID {
				out[i].Name, out[i].AvatarURL, out[i].Type = name.Name, name.AvatarURL, name.Type
			}
		}
	}
	return out, hasMore, nil
}

// run executes tasks together and stops at the first error.
func (m *Manager) run(ctx context.Context, tasks []func(context.Context) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		wg    sync.WaitGroup
		once  sync.Once
		first error
	)
	for _, task := range tasks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := task(ctx); err != nil {
				once.Do(func() {
					first = err
					cancel()
				})
			}
		}()
	}
	wg.Wait()
	if first != nil {
		return m.queryError(first, "error computing report metrics")
	}
	return nil
}

// plan validates a query and works out its periods.
func (m *Manager) plan(q models.Query) (plan, error) {
	invalid := envelope.NewError(envelope.InputError, m.i18n.T("globals.messages.invalidFilters"), nil)
	loc, err := time.LoadLocation(stringutil.NormalizeTimezone(q.Timezone))
	if err != nil {
		return plan{}, invalid
	}
	from, err := time.Parse(time.DateOnly, q.From)
	if err != nil {
		return plan{}, invalid
	}
	to, err := time.Parse(time.DateOnly, q.To)
	if err != nil || to.Before(from) || startOfDay(from, loc).After(time.Now()) {
		return plan{}, invalid
	}
	p := plan{Query: q, loc: loc, days: int(to.Sub(from).Hours()/24) + 1}
	if p.days > maxRangeDays {
		return plan{}, envelope.NewError(envelope.InputError, m.i18n.T("report.periodTooLong"), nil)
	}

	if len(q.Metrics) == 0 || len(q.Words) > maxWords || slices.ContainsFunc(q.Words, func(word string) bool { return utf8.RuneCountInString(word) < minWordLength }) {
		return plan{}, invalid
	}
	for _, name := range q.Metrics {
		if name == metricBacklog {
			if _, ok := commonGroups[q.Group]; q.Group != "" && !ok && !strings.HasPrefix(q.Group, groupAttribute) {
				return plan{}, invalid
			}
			continue
		}
		if name == metricOnline || perHour[name] != "" {
			if q.Group != "" && q.Group != groupAgent {
				return plan{}, invalid
			}
			continue
		}
		definition, ok := catalog[name]
		if !ok || !definition.fact.supports(q.Group) {
			return plan{}, invalid
		}
		if q.Group == groupDuration {
			// Rows fall into one set of time brackets, so every metric has to use the same ones.
			if !slices.Equal(definition.fact.brackets, catalog[q.Metrics[0]].fact.brackets) {
				return plan{}, invalid
			}
		}
		if q.Group == groupDuration && definition.fact != unresolvedFact {
			// Every metric also has to be a time and be measured the same way.
			if definition.kind != kindDuration || definition.seconds(q.BusinessHours) != p.measured(definition.fact) {
				return plan{}, invalid
			}
		}
	}

	switch q.Bucket {
	case "":
		p.Bucket = defaultBucket(p.days)
	case bucketDay, bucketWeek, bucketMonth:
	default:
		return plan{}, invalid
	}

	// A period still running is compared with the same hours of the earlier one.
	end, previousEnd := startOfDay(to.AddDate(0, 0, 1), loc), startOfDay(from, loc)
	if now := time.Now().In(loc); end.After(now) {
		end, previousEnd = now, now.AddDate(0, 0, -p.days)
	}
	p.current = splitPeriod(from, end, p.Bucket)
	p.previous = splitPeriod(from.AddDate(0, 0, -p.days), previousEnd, p.Bucket)
	return p, nil
}

// queryError logs a database error and returns the message shown to the user.
func (m *Manager) queryError(err error, message string) error {
	m.lo.Error(message, "error", err)
	return envelope.NewError(envelope.GeneralError, m.i18n.T("globals.messages.somethingWentWrong"), nil)
}

// keys returns the buckets' local starts, which the database groups by.
func (p period) keys() []string {
	keys := make([]string, 0, len(p.buckets))
	for _, bucket := range p.buckets {
		keys = append(keys, bucket.key)
	}
	return keys
}

// bucketEnds returns the moment each bucket ends, with the last one cut at the period's end.
func (p period) bucketEnds() []time.Time {
	ends := make([]time.Time, 0, len(p.buckets))
	for _, next := range p.buckets[1:] {
		ends = append(ends, next.start)
	}
	return append(ends, p.end)
}

// withoutGroup drops the breakdown so totals do not count a conversation once per tag.
func (p plan) withoutGroup() models.Query {
	q := p.Query
	q.Group = ""
	return q
}

// measured returns the column that splits a fact into time brackets, taken from the first time the query asks for.
func (p plan) measured(f *fact) string {
	for _, name := range p.Metrics {
		if definition := catalog[name]; definition.fact == f && definition.kind == kindDuration {
			return definition.seconds(p.BusinessHours)
		}
	}
	if f == unresolvedFact || !p.BusinessHours {
		return f.seconds
	}
	return "f.business_seconds"
}

// filters returns the conditions for the query's filters.
func (p plan) filters(b *binder) []string {
	conditions := []string{"TRUE"}
	in := func(column string, ids []int) {
		if len(ids) > 0 {
			conditions = append(conditions, fmt.Sprintf("COALESCE(%s, 0) = ANY(%s::BIGINT[])", column, b.bind(pq.Array(ids))))
		}
	}
	in("f.agent_id", p.AgentIDs)
	in("f.team_id", p.TeamIDs)
	in("c.inbox_id", p.InboxIDs)
	in("c.priority_id", p.PriorityIDs)
	if len(p.Channels) > 0 {
		conditions = append(conditions, fmt.Sprintf("i.channel::TEXT = ANY(%s::TEXT[])", b.bind(pq.Array(p.Channels))))
	}
	if len(p.TagIDs) > 0 {
		conditions = append(conditions, fmt.Sprintf("EXISTS (SELECT 1 FROM conversation_tags ft WHERE ft.conversation_id = f.conversation_id AND ft.tag_id = ANY(%s::INT[]))", b.bind(pq.Array(p.TagIDs))))
	}
	if len(p.Words) > 0 {
		patterns := make([]string, 0, len(p.Words))
		for _, word := range p.Words {
			patterns = append(patterns, "%"+likeEscaper.Replace(word)+"%")
		}
		conditions = append(conditions, fmt.Sprintf(`f.conversation_id IN (
			SELECT w.conversation_id FROM conversation_messages w WHERE w.type = 'incoming' AND w.text_content ILIKE ANY(%s::TEXT[]))`, b.bind(pq.Array(patterns))))
	}
	return conditions
}

// bucketKey returns the SQL for the bucket a row falls in, written like the keys of a period.
func (p plan) bucketKey(b *binder) string {
	return fmt.Sprintf("TO_CHAR(DATE_TRUNC('%s', f.at AT TIME ZONE %s), 'YYYY-MM-DD\"T\"HH24:MI')", p.Bucket, b.bind(p.loc.String()))
}

// groupKey returns the SQL for a row's group ID. Rows without a value share "0", or an empty ID for custom attributes, where 0 can be a value.
func (p plan) groupKey(b *binder, f *fact) string {
	if strings.HasPrefix(p.Group, groupAttribute) {
		return fmt.Sprintf("COALESCE(%s, '')", p.groupExpression(b, f))
	}
	return fmt.Sprintf("COALESCE(NULLIF((%s)::TEXT, ''), '0')", p.groupExpression(b, f))
}

// hasOpenGroup reports whether the breakdown can have any number of groups.
func (p plan) hasOpenGroup() bool {
	return p.Group == groupContact || strings.HasPrefix(p.Group, groupAttribute)
}

// groupExpression returns the SQL that names the group of a row.
func (p plan) groupExpression(b *binder, f *fact) string {
	switch {
	case strings.HasPrefix(p.Group, groupAttribute):
		return fmt.Sprintf("c.custom_attributes->>%s::TEXT", b.bind(strings.TrimPrefix(p.Group, groupAttribute)))
	case p.Group == groupDuration:
		return fmt.Sprintf("WIDTH_BUCKET(%s, %s::INT[])", p.measured(f), b.bind(pq.Array(f.brackets)))
	case p.Group == groupHour || p.Group == groupHourAsked:
		at := "f.at"
		if p.Group == groupHourAsked {
			at = f.groups[p.Group]
		}
		local := fmt.Sprintf("((%s) AT TIME ZONE %s)", at, b.bind(p.loc.String()))
		return fmt.Sprintf("(EXTRACT(ISODOW FROM %s) * 24 + EXTRACT(HOUR FROM %s))::INT", local, local)
	}
	if expression, ok := f.groups[p.Group]; ok {
		return expression
	}
	return commonGroups[p.Group]
}

func (f *fact) supports(group string) bool {
	if group == "" || group == groupHour || strings.HasPrefix(group, groupAttribute) && group != groupAttribute {
		return true
	}
	if group == groupDuration {
		return f.seconds != ""
	}
	_, common := commonGroups[group]
	_, own := f.groups[group]
	return common || own
}

// seconds returns the column a duration is measured in.
func (d metric) seconds(businessHours bool) string {
	switch {
	case d.businessColumn == "" && businessHours:
		return "f.business_seconds"
	case d.businessColumn == "":
		return "f.seconds"
	case businessHours:
		return d.businessColumn
	}
	return d.column
}

// shape returns the value, unit, order and detail of the conversation list behind a metric.
func (d metric) shape(businessHours bool) (value, unit, order, detail string) {
	value, unit, order, detail = "NULL", "", "m.at DESC", "NULL"
	if d.fact.value != "" {
		value, unit, order = d.fact.value, d.fact.unit, d.fact.order
	}
	if d.kind == kindDuration {
		value, unit, order = fmt.Sprintf("MAX(%s)", d.seconds(businessHours)), kindDuration, "m.value DESC NULLS LAST"
	} else if d.column != "" {
		value = fmt.Sprintf("MAX(%s)", d.column)
	}
	if d.order != "" {
		order = d.order
	}
	if d.fact.detail != "" {
		detail = d.fact.detail
	}
	return value, unit, order, detail
}

// splitPeriod splits the time from a calendar date to end into buckets that start on calendar boundaries.
func splitPeriod(from, end time.Time, size string) period {
	loc := end.Location()
	p := period{start: startOfDay(from, loc), end: end}
	if size == bucketHour {
		// An hour repeats when the clocks go back, and the database groups both under one local time.
		for at := p.start; at.Before(end); at = at.Add(time.Hour) {
			if key := at.Format(hourKeyLayout); len(p.buckets) == 0 || p.buckets[len(p.buckets)-1].key != key {
				p.buckets = append(p.buckets, bucket{key: key, start: at})
			}
		}
	}
	date, months, days := from, 0, 1
	switch size {
	case bucketWeek:
		date, days = from.AddDate(0, 0, -(int(from.Weekday())+6)%7), 7
	case bucketMonth:
		date, months, days = from.AddDate(0, 0, 1-from.Day()), 1, 0
	}
	for size != bucketHour && startOfDay(date, loc).Before(end) {
		p.buckets = append(p.buckets, bucket{key: date.Format(bucketKeyLayout), start: startOfDay(date, loc)})
		date = date.AddDate(0, months, days)
	}
	if len(p.buckets) == 0 {
		p.buckets = []bucket{{key: from.Format(bucketKeyLayout), start: p.start}}
	}
	return p
}

// startOfDay returns when a calendar date begins in a timezone. Some clock changes skip midnight, and those days begin at 01:00.
func startOfDay(date time.Time, loc *time.Location) time.Time {
	at := time.Date(date.Year(), date.Month(), date.Day(), 0, 0, 0, 0, loc)
	if at.Day() != date.Day() {
		at = at.Add(time.Hour)
	}
	return at
}

// defaultBucket picks a bucket that keeps a chart readable.
func defaultBucket(days int) string {
	switch {
	case days <= 1:
		return bucketHour
	case days <= 45:
		return bucketDay
	case days <= 190:
		return bucketWeek
	}
	return bucketMonth
}

// joins adds the tables a query's filters and breakdown read.
func joins(q models.Query) string {
	var out strings.Builder
	channel := len(q.Channels) > 0 || q.Group == "channel"
	conversation := channel || len(q.InboxIDs) > 0 || len(q.PriorityIDs) > 0 ||
		slices.Contains([]string{groupInbox, "priority", groupContact}, q.Group) || strings.HasPrefix(q.Group, groupAttribute)
	if conversation {
		out.WriteString(" JOIN conversations c ON c.id = f.conversation_id")
	}
	if channel {
		out.WriteString(" JOIN inboxes i ON i.id = c.inbox_id")
	}
	if q.Group == "tag" {
		out.WriteString(" LEFT JOIN conversation_tags t ON t.conversation_id = f.conversation_id")
	}
	return out.String()
}

// aggregates returns a JSON object with one Stat per metric.
func aggregates(names []string, businessHours bool) string {
	parts := make([]string, 0, len(names))
	for _, name := range names {
		definition := catalog[name]
		where := and(definition.where)
		count := "*"
		if definition.distinct {
			count = "DISTINCT f.conversation_id"
		}
		var stat string
		switch definition.kind {
		case kindRate:
			rows := fmt.Sprintf("COUNT(%s) FILTER (WHERE %s)", count, where)
			hits := fmt.Sprintf("COUNT(%s) FILTER (WHERE %s)", count, and(definition.where, definition.hits))
			stat = fmt.Sprintf("'value', 100.0 * %s / NULLIF(%s, 0), 'count', %s, 'hits', %s", hits, rows, rows, hits)
		case kindDuration:
			column := definition.seconds(businessHours)
			filter := fmt.Sprintf("FILTER (WHERE %s)", where)
			stat = fmt.Sprintf(`'value', PERCENTILE_CONT(0.5) WITHIN GROUP (ORDER BY %[1]s) %[2]s, 'average', AVG(%[1]s) %[2]s,
				'p90', PERCENTILE_CONT(0.9) WITHIN GROUP (ORDER BY %[1]s) %[2]s, 'count', COUNT(%[1]s) %[2]s`, column, filter)
		case kindMax:
			stat = fmt.Sprintf("'value', MAX(%s) FILTER (WHERE %s)", definition.column, where)
		default:
			stat = fmt.Sprintf("'value', COUNT(%s) FILTER (WHERE %s)", count, where)
		}
		parts = append(parts, fmt.Sprintf("'%s', JSONB_BUILD_OBJECT(%s)", name, stat))
	}
	return fmt.Sprintf("JSONB_BUILD_OBJECT(%s)", strings.Join(parts, ", "))
}

// accessCondition limits conversations c to the ones the user may open. It must allow the same ones as authz.CanReadAssignment.
func accessCondition(b *binder, user umodels.User) string {
	can := func(permission string) bool { return slices.Contains(user.Permissions, permission) }
	if !can(authzmodels.PermConversationsRead) {
		return "FALSE"
	}
	if can(authzmodels.PermConversationsReadAll) {
		return "TRUE"
	}
	allowed := []string{"FALSE"}
	if can(authzmodels.PermConversationsReadAssigned) {
		allowed = append(allowed, "c.assigned_user_id = "+b.bind(user.ID))
	}
	if can(authzmodels.PermConversationsReadTeamAll) {
		allowed = append(allowed, fmt.Sprintf("c.assigned_team_id = ANY(%s::INT[])", b.bind(pq.Array(user.Teams.IDs()))))
	}
	if can(authzmodels.PermConversationsReadTeamInbox) {
		allowed = append(allowed, fmt.Sprintf("(c.assigned_user_id IS NULL AND c.assigned_team_id = ANY(%s::INT[]))", b.bind(pq.Array(user.Teams.IDs()))))
	}
	if can(authzmodels.PermConversationsReadUnassigned) {
		allowed = append(allowed, "(c.assigned_user_id IS NULL AND c.assigned_team_id IS NULL)")
	}
	return "(" + strings.Join(allowed, " OR ") + ")"
}

// and joins the conditions that are set.
func and(conditions ...string) string {
	set := make([]string, 0, len(conditions))
	for _, condition := range conditions {
		if condition != "" {
			set = append(set, "("+condition+")")
		}
	}
	if len(set) == 0 {
		return "TRUE"
	}
	return strings.Join(set, " AND ")
}

// statOf returns a stat, where a missing count means zero and a missing rate or time means nothing was measured.
func statOf(rows map[string]map[string]models.Stat, key, name string) models.Stat {
	if stat, ok := rows[key][name]; ok {
		return stat
	}
	if catalog[name].kind == kindCount {
		return countStat(0)
	}
	zero := 0
	return models.Stat{Count: &zero}
}

// largestFirst orders groups by a metric, or by how many results it covers when it is a rate or a time.
func largestFirst(metric string) func(a, b models.Group) int {
	size := func(g models.Group) float64 {
		stat := g.Values[metric]
		if stat.Count != nil {
			return float64(*stat.Count)
		}
		if stat.Value != nil {
			return *stat.Value
		}
		return 0
	}
	return func(a, b models.Group) int {
		return cmp.Or(cmp.Compare(size(b), size(a)), strings.Compare(a.ID, b.ID))
	}
}

func series(rows map[string]map[string]models.Stat, keys []string, name string) []models.Stat {
	out := make([]models.Stat, 0, len(keys))
	for _, key := range keys {
		out = append(out, statOf(rows, key, name))
	}
	return out
}

func countStat(count int) models.Stat {
	value := float64(count)
	return models.Stat{Value: &value}
}
