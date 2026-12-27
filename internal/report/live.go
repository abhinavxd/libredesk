package report

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/abhinavxd/libredesk/internal/helpcenter"
	"github.com/abhinavxd/libredesk/internal/report/models"
	"github.com/lib/pq"
)

// minTeamMembers is the smallest group whose average can be shown to an agent without revealing one colleague's numbers.
const minTeamMembers = 3

var (
	liveMetrics     = []string{"open", "waiting", "longest_wait", "unassigned", "overdue", "due_soon", "on_hold"}
	todayMetrics    = []string{"created", "replies", "resolved"}
	personalMetrics = []string{
		"resolved", "replies", "first_response_time", "response_time", "agent_response_time", "resolution_time", "agent_resolution_time",
		"one_reply_rate", "reopen_rate", "replies_per_hour", "resolved_per_hour", "sla_rate", "csat_score", "assigned", "transfers", metricOnline, "open", "waiting", "overdue", "due_soon", "longest_wait",
	}
	// comparedMetrics are measured against teammates. Counts become an average per person.
	comparedMetrics = []string{
		"resolved", "replies", "first_response_time", "response_time", "agent_response_time", "resolution_time", "agent_resolution_time",
		"one_reply_rate", "reopen_rate", "replies_per_hour", "resolved_per_hour", "csat_score",
	}
)

// Live returns the desk's unresolved work right now with today's activity.
func (m *Manager) Live(ctx context.Context, q models.Query) (models.Live, error) {
	loc, err := time.LoadLocation(q.Timezone)
	if err != nil {
		loc = time.UTC
	}
	now := time.Now()
	today := now.In(loc).Format(time.DateOnly)
	q.From, q.To, q.Compare, q.Bucket = today, today, false, ""

	live := models.Live{GeneratedAt: now, Totals: map[string]models.Stat{}}
	fetch := func(group string, metrics ...string) (models.Report, error) {
		grouped := q
		grouped.Group, grouped.Metrics = group, metrics
		return m.Metrics(ctx, grouped)
	}
	agents, err := fetch(groupAgent, append(slices.Clone(liveMetrics), todayMetrics...)...)
	if err != nil {
		return live, err
	}
	for name, metric := range agents.Metrics {
		live.Totals[name] = metric.Stat
	}
	teams, err := fetch(groupTeam, liveMetrics...)
	if err != nil {
		return live, err
	}
	inboxes, err := fetch(groupInbox, liveMetrics...)
	if err != nil {
		return live, err
	}
	ages, err := fetch(groupDuration, "unresolved")
	if err != nil {
		return live, err
	}
	live.Teams, live.Inboxes, live.Ages, live.Brackets = teams.Groups, inboxes.Groups, ages.Groups, ages.Brackets

	ids, values := make([]string, 0, len(agents.Groups)), make(map[string]map[string]models.Stat, len(agents.Groups))
	for _, group := range agents.Groups {
		ids = append(ids, group.ID)
		values[group.ID] = group.Values
	}
	live.Agents = []models.LiveAgent{}
	if err := m.read(ctx, &live.Agents, m.q.LiveAgents, pq.Array(ids), pq.Array(intsOrEmpty(q.TeamIDs)), pq.Array(intsOrEmpty(q.AgentIDs))); err != nil {
		return live, m.queryError(err, "error fetching live agents")
	}
	for i, agent := range live.Agents {
		if live.Agents[i].Values = values[strconv.Itoa(agent.ID)]; live.Agents[i].Values != nil {
			continue
		}
		live.Agents[i].Values = map[string]models.Stat{}
		for _, name := range append(slices.Clone(liveMetrics), todayMetrics...) {
			live.Agents[i].Values[name] = statOf(nil, "", name)
		}
	}
	return live, nil
}

// Personal returns an agent's own numbers with their team's average. A team filter limits both to work done for those teams.
func (m *Manager) Personal(ctx context.Context, q models.Query, agentID int) (models.Personal, error) {
	q.Metrics, q.AgentIDs, q.Group = personalMetrics, []int{agentID}, ""
	own, err := m.Metrics(ctx, q)
	if err != nil {
		return models.Personal{}, err
	}
	out := models.Personal{Report: own}

	var teammates []int
	if err := m.read(ctx, &teammates, m.q.Teammates, agentID); err != nil {
		return out, m.queryError(err, "error fetching teammates")
	}
	if len(teammates) < minTeamMembers {
		return out, nil
	}
	q.Metrics, q.AgentIDs, q.Group, q.Compare = comparedMetrics, teammates, groupAgent, false
	team, err := m.Metrics(ctx, q)
	if err != nil {
		return out, err
	}
	if len(team.Groups) < minTeamMembers {
		return out, nil
	}
	out.TeamMembers, out.Team = len(team.Groups), make(map[string]models.Stat, len(comparedMetrics))
	for name, metric := range team.Metrics {
		// A few people can be active while only one of them has a rating, so every metric needs enough people of its own.
		measured := 0
		for _, group := range team.Groups {
			if stat := group.Values[name]; stat.Value != nil && (metric.Kind != kindCount || *stat.Value > 0) {
				measured++
			}
		}
		if measured < minTeamMembers || metric.Value == nil {
			continue
		}
		if metric.Kind == kindCount {
			average := *metric.Value / float64(out.TeamMembers)
			metric.Value = &average
		}
		out.Team[name] = models.Stat{Value: metric.Value, Average: metric.Average, P90: metric.P90}
	}
	return out, nil
}

// HelpCenter returns what visitors read, rated and searched for in a period. An ID of 0 covers every help center.
func (m *Manager) HelpCenter(ctx context.Context, q models.Query, helpCenterID int) (models.HelpCenter, error) {
	out := models.HelpCenter{HelpCenters: []models.HelpCenterOption{}, Articles: []models.HelpCenterArticle{}, Searches: []models.HelpCenterSearch{}}
	q.Metrics = []string{"created"}
	p, err := m.plan(q)
	if err != nil {
		return out, err
	}
	if err := m.read(ctx, &out.HelpCenters, m.q.HelpCenters); err != nil {
		return out, m.queryError(err, "error fetching help centers")
	}
	var totals []models.HelpCenterTotals
	if err := m.read(ctx, &totals, m.q.HelpCenterTotals, p.current.start, p.current.end, helpCenterID); err != nil {
		return out, m.queryError(err, "error fetching help center totals")
	}
	out.Totals = totals[0]
	if q.Compare {
		var previous []models.HelpCenterTotals
		if err := m.read(ctx, &previous, m.q.HelpCenterTotals, p.previous.start, p.previous.end, helpCenterID); err != nil {
			return out, m.queryError(err, "error fetching earlier help center totals")
		}
		out.Previous = &previous[0]
		out.HasPreviousSearches = p.previous.start.After(time.Now().AddDate(0, 0, -helpcenter.SearchLogRetentionDays))
	}
	if err := m.read(ctx, &out.Articles, m.q.HelpCenterArticles, p.current.start, p.current.end, helpCenterID); err != nil {
		return out, m.queryError(err, "error fetching help center articles")
	}
	if err := m.read(ctx, &out.Searches, m.q.HelpCenterSearches, p.current.start, p.current.end, helpCenterID); err != nil {
		return out, m.queryError(err, "error fetching help center searches")
	}
	return out, nil
}

// intsOrEmpty keeps a missing filter an empty array, since NULL has no length in the query.
func intsOrEmpty(ids []int) []int {
	if ids == nil {
		return []int{}
	}
	return ids
}
