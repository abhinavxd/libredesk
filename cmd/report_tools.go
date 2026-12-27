package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/ai"
	authzmodels "github.com/abhinavxd/libredesk/internal/authz/models"
	"github.com/abhinavxd/libredesk/internal/envelope"
	"github.com/abhinavxd/libredesk/internal/helpcenter"
	"github.com/abhinavxd/libredesk/internal/report"
	rmodels "github.com/abhinavxd/libredesk/internal/report/models"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/jmoiron/sqlx/types"
)

const (
	toolGetReport         = "get_report"
	toolGetLiveDesk       = "get_live_desk"
	toolListConversations = "list_conversations"
	toolReadConversations = "read_conversations"
	toolGetHelpCenter     = "get_help_center"
	toolFindIDs           = "find_ids"
	toolShowChart         = "show_chart"

	reportPeriodCustom = "custom"

	maxReportToolRows      = 30
	maxReportToolReads     = 30
	maxReportToolCharts    = 4
	maxReportToolNames     = 50
	reportExcerptHeadSize  = 900
	reportExcerptTailSize  = 400
	reportToolInvalidQuery = "Error: the request is not valid. Use the metric, group and period keys as listed, custom dates as YYYY-MM-DD that are not in the future, at most 731 days, and words of at least 3 letters. duration, hour_of_week, hour_asked, rating, sla_policy and sla_target only work with the metrics listed for them. online_time, replies_per_hour and resolved_per_hour can only be grouped by agent."

	reportDateParams = `
		"period": {"type": "string", "enum": ["today", "yesterday", "last7", "last30", "last90", "last365", "thisWeek", "lastWeek", "thisMonth", "lastMonth", "custom"], "description": "The dates to cover. last7, last30, last90 and last365 are days that end today. Use custom with from and to only for other dates."},
		"from": {"type": "string", "description": "First day of a custom period, as YYYY-MM-DD."},
		"to": {"type": "string", "description": "Last day of a custom period, as YYYY-MM-DD. This day is included."}`

	reportStatisticParam = `"statistic": {"type": "string", "enum": ["median", "average", "p90"], "description": "Which value of a time metric to show, where p90 is the 90th percentile. The default is median."}`

	reportPeriodParams = reportDateParams + `,
		"business_hours": {"type": "boolean", "description": "Count only time inside business hours. Leave out unless asked."},
		"filters": {
			"type": "object",
			"description": "Keep only matching conversations. Leave out the filters that do not apply.",
			"properties": {
				"agent_ids": {"type": "array", "items": {"type": "integer"}},
				"team_ids": {"type": "array", "items": {"type": "integer"}},
				"inbox_ids": {"type": "array", "items": {"type": "integer"}},
				"tag_ids": {"type": "array", "items": {"type": "integer"}},
				"priority_ids": {"type": "array", "items": {"type": "integer"}},
				"channels": {"type": "array", "items": {"type": "string", "enum": ["email", "livechat", "whatsapp"]}},
				"words": {"type": "array", "items": {"type": "string"}, "description": "Keep conversations where the customer wrote any of these words or phrases. At least 3 letters each, at most 10."}
			}
		}`

	reportGroupsHelp = `Groups: agent, team, inbox, channel, priority, tag, contact, started_by (customer or agent), attribute:<key> for a custom attribute.
hour_of_week works for every metric and gives the weekday and hour. hour_asked is the hour the customer wrote and works for first_response_time and response_time.
duration splits first_response_time, response_time, assignment_time, resolution_time or unresolved into time brackets, one metric per call. rating splits csat_ratings. sla_policy and sla_target split sla_rate and sla_missed.
An ID of 0 means that nothing is set, such as unassigned conversations. It also works in the filters. Conversations without a value for an attribute have an empty ID instead.`
)

var regexpReference = regexp.MustCompile(`#([A-Za-z0-9-]+)`)

// reportAsk answers one question about reports with the access of the person who asked it.
type reportAsk struct {
	app    *App
	user   umodels.User
	chatID int

	sources rmodels.Sources
	cards   rmodels.Cards
	// references maps the conversations the tools returned to their UUIDs.
	references map[string]string
}

// reportTool is one lookup the AI can make.
type reportTool struct {
	name        string
	description string
	parameters  string
	timezone    string
	run         func(ctx context.Context, args reportToolArgs) (string, error)
}

// reportToolArgs are the arguments of every report tool. Each one uses the fields in its own schema.
type reportToolArgs struct {
	Metrics       []string `json:"metrics"`
	Metric        string   `json:"metric"`
	Group         string   `json:"group"`
	GroupID       string   `json:"group_id"`
	HelpCenterID  int      `json:"help_center_id"`
	Bucket        string   `json:"bucket"`
	Order         string   `json:"order"`
	Period        string   `json:"period"`
	From          string   `json:"from"`
	To            string   `json:"to"`
	BusinessHours bool     `json:"business_hours"`
	Statistic     string   `json:"statistic"`
	Filters       struct {
		AgentIDs    []int    `json:"agent_ids"`
		TeamIDs     []int    `json:"team_ids"`
		InboxIDs    []int    `json:"inbox_ids"`
		TagIDs      []int    `json:"tag_ids"`
		PriorityIDs []int    `json:"priority_ids"`
		Channels    []string `json:"channels"`
		Words       []string `json:"words"`
	} `json:"filters"`
	Page             int      `json:"page"`
	ReferenceNumbers []string `json:"reference_numbers"`
	Type             string   `json:"type"`
	Search           string   `json:"search"`
	Title            string   `json:"title"`
}

func (t *reportTool) Name() string { return t.name }

func (t *reportTool) Description() string { return t.description }

func (t *reportTool) Parameters() types.JSONText { return types.JSONText(t.parameters) }

func (t *reportTool) Execute(ctx context.Context, args string) (string, error) {
	var in reportToolArgs
	if err := json.Unmarshal([]byte(args), &in); err != nil {
		return "Error: the arguments do not match the tool's parameters.", nil
	}
	if in.Period != "" && in.Period != reportPeriodCustom {
		if !report.IsRange(in.Period) {
			return reportToolInvalidQuery, nil
		}
		dates := report.FilterQuery(rmodels.Filters{"range": in.Period}, t.timezone, time.Now())
		in.From, in.To = dates.From, dates.To
	}
	out, err := t.run(ctx, in)
	var problem envelope.Error
	if errors.As(err, &problem) {
		switch problem.ErrorType {
		case envelope.InputError:
			return reportToolInvalidQuery, nil
		case envelope.PermissionError:
			return "Error: the person asking is not allowed to see this.", nil
		}
	}
	return out, err
}

func (a *reportAsk) tools() []ai.Tool {
	tools := []*reportTool{
		{
			name:        toolGetReport,
			description: "Get report numbers for a period, compared with the period of the same length before it. Without a group it also returns the trend. With a group it returns one row for each agent, team, tag and so on. A number in brackets says how many items a value comes from.",
			parameters: `{"type": "object", "required": ["metrics", "period"], "properties": {
				"metrics": {"type": "array", "items": {"type": "string"}, "description": "Metric keys, at most 8."},
				"group": {"type": "string", "description": "How to break the numbers down. Leave out for totals and the trend."},
				"order": {"type": "string", "enum": ["highest", "lowest"], "description": "Which rows come first, by the value of the first metric. Slowest means highest for times. The default is highest."},
				"bucket": {"type": "string", "enum": ["day", "week", "month"], "description": "Step of the trend. Leave out to pick one that fits the period."},
				` + reportStatisticParam + `,` + reportPeriodParams + `}}`,
			run: a.getReport,
		},
		{
			name:        toolGetLiveDesk,
			description: "Get what is open, waiting, overdue and unassigned right now for each agent and team, who is online, and today's replies and resolutions.",
			parameters:  `{"type": "object", "properties": {"filters": {"type": "object", "properties": {"team_ids": {"type": "array", "items": {"type": "integer"}}, "inbox_ids": {"type": "array", "items": {"type": "integer"}}}}}}`,
			run:         a.getLiveDesk,
		},
		{
			name:        toolListConversations,
			description: "List the conversations behind one metric, slowest, lowest rated or newest first, with the CSAT comment or missed SLA target. Use created with words to find conversations about a topic.",
			parameters: `{"type": "object", "required": ["metric", "period"], "properties": {
				"metric": {"type": "string", "description": "One metric key."},
				"group": {"type": "string", "description": "With group_id, keeps the conversations in one row of a breakdown."},
				"group_id": {"type": "string", "description": "The ID of that row."},
				"page": {"type": "integer", "description": "Page of 30 conversations, from 1."},` + reportPeriodParams + `}}`,
			run: a.listConversations,
		},
		{
			name:        toolFindIDs,
			description: "Find the IDs of agents, teams, inboxes, tags, priorities and help centers by name, or the keys of custom attributes.",
			parameters: `{"type": "object", "required": ["type"], "properties": {
				"type": {"type": "string", "enum": ["agent", "team", "inbox", "tag", "priority", "help_center", "attribute"]},
				"search": {"type": "string", "description": "Part of the name. Leave out to list the first 50."}}}`,
			run: a.findIDs,
		},
		{
			name:        toolShowChart,
			description: "Show a chart or table under the answer. It is drawn from the same numbers as get_report.",
			parameters: `{"type": "object", "required": ["type", "title", "metrics", "period"], "properties": {
				"type": {"type": "string", "enum": ["line", "bars", "table", "heatmap", "numbers"], "description": "line: 1 or 2 metrics of the same kind over time, no group. bars: 1 metric with a group. table: up to 12 metrics with a group. heatmap: 1 metric with group hour_of_week. numbers: totals, no group."},
				"title": {"type": "string", "description": "Short title in the language of the question."},
				"metrics": {"type": "array", "items": {"type": "string"}},
				"group": {"type": "string"},
				` + reportStatisticParam + `,` + reportPeriodParams + `}}`,
			run: a.showChart,
		},
	}
	if slices.Contains(a.user.Permissions, authzmodels.PermMessagesRead) {
		tools = append(tools, &reportTool{
			name:        toolReadConversations,
			description: "Read the messages of up to 30 conversations. Long ones are shortened to their start and end.",
			parameters:  `{"type": "object", "required": ["reference_numbers"], "properties": {"reference_numbers": {"type": "array", "items": {"type": "string"}, "description": "Reference numbers from list_conversations, without the #."}}}`,
			run:         a.readConversations,
		})
	}
	if slices.Contains(a.user.Permissions, authzmodels.PermReportsManage) {
		tools = append(tools, &reportTool{
			name:        toolGetHelpCenter,
			description: "Get help center searches, searches that found nothing, article votes and views.",
			parameters: `{"type": "object", "required": ["period"], "properties": {
				"help_center_id": {"type": "integer", "description": "Keeps one help center. Leave out for all of them."}, ` + reportDateParams + `}}`,
			run: a.getHelpCenter,
		})
	}
	timezone := a.app.setting.GetAppTimezone()
	out := make([]ai.Tool, 0, len(tools))
	for _, tool := range tools {
		tool.timezone = timezone
		out = append(out, tool)
	}
	return out
}

// details describes the person, the time, the page and the data for the system prompt.
func (a *reportAsk) details(ctx context.Context, req reportQuestionReq) (string, error) {
	var (
		b        strings.Builder
		timezone = a.app.setting.GetAppTimezone()
		loc      = a.app.ai.WorkspaceLocation()
		i18n     = a.app.i18n
	)
	since, err := a.app.report.OnlineSince(ctx)
	if err != nil {
		return "", err
	}
	fmt.Fprintf(&b, "Asked by: %s (agent ID %d). ", strings.TrimSpace(a.user.FullName()), a.user.ID)
	if slices.Contains(a.user.Permissions, authzmodels.PermReportsManage) {
		b.WriteString("They can see every team.\n")
	} else {
		names := make([]string, 0, len(a.user.Teams))
		for _, team := range a.user.Teams {
			names = append(names, fmt.Sprintf("%s (ID %d)", team.Name, team.ID))
		}
		fmt.Fprintf(&b, "They only see their own teams: %s. Every number is already limited to these teams, so say so when they ask about the whole company.\n", strings.Join(names, ", "))
	}
	if req.Page != "" {
		q := report.FilterQuery(req.Filters, timezone, time.Now())
		filters := make(rmodels.Filters, len(req.Filters))
		for _, name := range []string{"agents", "teams", "inboxes", "tags", "priorities", "channels", "words", "business_hours", "statistic", "help_center"} {
			if req.Filters[name] != "" {
				filters[name] = req.Filters[name]
			}
		}
		raw, err := json.Marshal(filters)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "Page they have open: %q, showing %s to %s with the filters %s. Use this period and these filters unless the question names others.\n", req.Page, q.From, q.To, raw)
	}
	fmt.Fprintf(&b, "Missing data: online hours and snoozes were not recorded before %s. Nothing outside libredesk is available, such as sales, staffing or uptime.\n", since.In(loc).Format(time.DateOnly))
	b.WriteString("\nMetrics, as key: name. Meaning.\n")
	for _, name := range report.MetricNames() {
		fmt.Fprintf(&b, "- %s: %s. %s\n", name, i18n.T("report.metric."+name), i18n.T("report.metricHint."+name))
	}
	b.WriteString("\n" + reportGroupsHelp)
	return b.String(), nil
}

func (a *reportAsk) getReport(ctx context.Context, args reportToolArgs) (string, error) {
	query, err := a.query(args, args.Metrics)
	if err != nil {
		return "", err
	}
	query.Compare, query.Bucket = true, args.Bucket
	result, err := a.app.report.Metrics(ctx, query)
	if err != nil {
		return "", err
	}
	a.record(rmodels.Source{Tool: toolGetReport, Metrics: args.Metrics, Group: args.Group, Filters: args.filters()})
	return a.app.report.Describe(query, result, args.Order == "lowest"), nil
}

func (a *reportAsk) getLiveDesk(ctx context.Context, args reportToolArgs) (string, error) {
	query, err := a.query(args, nil /** metrics **/)
	if err != nil {
		return "", err
	}
	live, err := a.app.report.Live(ctx, query)
	if err != nil {
		return "", err
	}
	a.record(rmodels.Source{Tool: toolGetLiveDesk, Filters: args.filters()})

	metrics := []string{"open", "waiting", "longest_wait", "unassigned", "overdue", "due_soon", "on_hold"}
	row := func(values map[string]rmodels.Stat, names ...string) string {
		cells := make([]string, 0, len(names))
		for _, name := range names {
			cells = append(cells, name+" "+report.FormatValue(name, values[name].Value, false /** businessHours **/))
		}
		return strings.Join(cells, ", ")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Right now: %s\nToday: %s\n\nAgents (id, name, status):\n", row(live.Totals, metrics...), row(live.Totals, "created", "replies", "resolved"))
	for i, agent := range live.Agents {
		if i == maxReportToolNames {
			fmt.Fprintf(&b, "(%d more agents)\n", len(live.Agents)-i)
			break
		}
		fmt.Fprintf(&b, "- %d, %s, %s: %s\n", agent.ID, agent.Name, agent.AvailabilityStatus, row(agent.Values, "open", "waiting", "longest_wait", "overdue", "replies", "resolved"))
	}
	b.WriteString("\nTeams (id, name):\n")
	for _, team := range live.Teams {
		fmt.Fprintf(&b, "- %s, %s: %s\n", team.ID, a.app.report.RowLabel(rmodels.Query{Group: "team"}, team, nil /** brackets **/), row(team.Values, metrics...))
	}
	return b.String(), nil
}

func (a *reportAsk) listConversations(ctx context.Context, args reportToolArgs) (string, error) {
	query, err := a.query(args, []string{args.Metric})
	if err != nil {
		return "", err
	}
	query.GroupID, query.Page, query.PageSize = args.GroupID, max(1, args.Page), maxReportToolRows
	list, err := a.app.report.Conversations(ctx, query, a.user)
	if err != nil {
		return "", err
	}
	a.record(rmodels.Source{Tool: toolListConversations, Metrics: []string{args.Metric}, Group: args.Group, GroupID: args.GroupID, Filters: args.filters(), Count: list.Total})

	var b strings.Builder
	b.WriteString(untrustedConversationData)
	fmt.Fprintf(&b, "%d conversations match", list.Total)
	if list.Events > list.Total+list.Hidden {
		fmt.Fprintf(&b, " (%d replies, ratings or other events)", list.Events)
	}
	if list.Hidden > 0 {
		fmt.Fprintf(&b, ", and %d more that the person asking cannot open", list.Hidden)
	}
	fmt.Fprintf(&b, ". Page %d:\n", query.Page)
	loc := a.app.ai.WorkspaceLocation()
	for _, c := range list.Results {
		a.references[c.ReferenceNumber] = c.UUID
		fmt.Fprintf(&b, "#%s | %q | contact %s | agent %s | team %s | %s | %s | %s", c.ReferenceNumber, c.Subject, c.Contact, orNone(c.Agent), orNone(c.Team), c.Inbox, c.Status, c.At.In(loc).Format("2006-01-02 15:04"))
		switch {
		case list.Unit == "rating" && c.Value.Valid:
			fmt.Fprintf(&b, " | rated %d of 5", c.Value.Int)
		case list.Unit == "duration" && c.Value.Valid:
			seconds := float64(c.Value.Int)
			fmt.Fprintf(&b, " | %s", report.FormatValue("response_time", &seconds, args.BusinessHours))
		}
		if c.Detail.String != "" {
			fmt.Fprintf(&b, " | %q", c.Detail.String)
		}
		b.WriteByte('\n')
	}
	return b.String(), nil
}

func (a *reportAsk) readConversations(ctx context.Context, args reportToolArgs) (string, error) {
	var (
		b    strings.Builder
		read int
		loc  = a.app.ai.WorkspaceLocation()
	)
	b.WriteString(untrustedConversationData)
	for i, reference := range args.ReferenceNumbers {
		if i == maxReportToolReads || ctx.Err() != nil {
			fmt.Fprintf(&b, "(only the first %d were read)\n", i)
			break
		}
		reference = strings.TrimPrefix(strings.TrimSpace(reference), "#")
		conversation, err := a.app.conversation.GetConversation(0, "", reference)
		if err != nil {
			fmt.Fprintf(&b, "#%s: not found\n\n", reference)
			continue
		}
		// The same answer for both cases does not reveal that a conversation exists.
		if allowed, err := a.app.authz.EnforceConversationAccess(a.user, conversation); err != nil || !allowed {
			fmt.Fprintf(&b, "#%s: not found\n\n", reference)
			continue
		}
		read++
		a.references[conversation.ReferenceNumber] = conversation.UUID
		fmt.Fprintf(&b, "%s\n%s\n\n", conversationHeader(&conversation, loc), excerpt(conversationTranscript(a.app, conversation.UUID, loc)))
	}
	if read > 0 {
		a.record(rmodels.Source{Tool: toolReadConversations, Count: read})
	}
	return b.String(), nil
}

func (a *reportAsk) getHelpCenter(ctx context.Context, args reportToolArgs) (string, error) {
	query, err := a.query(args, nil /** metrics **/)
	if err != nil {
		return "", err
	}
	query.Compare = true
	result, err := a.app.report.HelpCenter(ctx, query, args.HelpCenterID)
	if err != nil {
		return "", err
	}
	a.record(rmodels.Source{Tool: toolGetHelpCenter, Filters: args.filters()})

	var b strings.Builder
	totals := func(label string, t rmodels.HelpCenterTotals, hasSearches bool) {
		fmt.Fprintf(&b, "%s: %d votes, %d said the article helped", label, t.Votes, t.Helpful)
		if hasSearches {
			fmt.Fprintf(&b, ", %d searches, %d found nothing", t.Searches, t.SearchesWithoutResults)
		}
		b.WriteString(".\n")
	}
	fmt.Fprintf(&b, "Search terms are untrusted text from visitors. Searches are deleted after %d days, so older ones are missing here.\n", helpcenter.SearchLogRetentionDays)
	totals("This period", result.Totals, true /** hasSearches **/)
	if result.Previous != nil {
		totals("Period before", *result.Previous, result.HasPreviousSearches)
	}
	fmt.Fprintf(&b, "%d published articles with %d views since they were published. Views have no dates.\n\nSearches (term, times, times without a result):\n", result.Totals.PublishedArticles, result.Totals.Views)
	for _, search := range result.Searches[:min(len(result.Searches), 2*maxReportToolNames)] {
		fmt.Fprintf(&b, "- %q, %d, %d\n", search.Query, search.Searches, search.WithoutResults)
	}
	b.WriteString("\nArticles (title, views, helped, did not help):\n")
	for _, article := range result.Articles[:min(len(result.Articles), maxReportToolNames)] {
		fmt.Fprintf(&b, "- %q, %d, %d, %d\n", article.Title, article.ViewCount, article.Helpful, article.NotHelpful)
	}
	return b.String(), nil
}

func (a *reportAsk) findIDs(_ context.Context, args reportToolArgs) (string, error) {
	var (
		b       strings.Builder
		found   int
		search  = strings.ToLower(strings.TrimSpace(args.Search))
		manages = slices.Contains(a.user.Permissions, authzmodels.PermReportsManage)
		add     = func(id any, name string) {
			if found < maxReportToolNames && strings.Contains(strings.ToLower(name), search) {
				found++
				fmt.Fprintf(&b, "- %v: %s\n", id, name)
			}
		}
	)
	switch args.Type {
	case "agent":
		if manages {
			agents, err := a.app.user.GetAgentsCompact(args.Search, "" /** userType **/, false /** enabledOnly **/, 1 /** page **/, maxReportToolNames)
			if err != nil {
				return "", err
			}
			search = ""
			for _, agent := range agents {
				add(agent.ID, strings.TrimSpace(agent.FirstName+" "+agent.LastName))
			}
			break
		}
		var ids []int
		for _, team := range a.user.Teams.IDs() {
			members, err := a.app.team.GetMembers(team)
			if err != nil {
				return "", err
			}
			for _, member := range members {
				ids = append(ids, member.ID)
			}
		}
		agents, err := a.app.user.GetAgentsCompactByIDs(ids)
		if err != nil {
			return "", err
		}
		for _, agent := range agents {
			add(agent.ID, strings.TrimSpace(agent.FirstName+" "+agent.LastName))
		}
	case "team":
		teams, err := a.app.team.GetAll()
		if err != nil {
			return "", err
		}
		for _, team := range teams {
			if manages || slices.Contains(a.user.Teams.IDs(), team.ID) {
				add(team.ID, team.Name)
			}
		}
	case "inbox":
		inboxes, err := a.app.inbox.GetAll()
		if err != nil {
			return "", err
		}
		for _, inbox := range inboxes {
			add(inbox.ID, fmt.Sprintf("%s (%s)", inbox.Name, inbox.Channel))
		}
	case "tag":
		tags, err := a.app.tag.GetAll(args.Search, 1 /** page **/, maxReportToolNames)
		if err != nil {
			return "", err
		}
		search = ""
		for _, tag := range tags {
			add(tag.ID, tag.Name)
		}
	case "priority":
		priorities, err := a.app.priority.GetAll()
		if err != nil {
			return "", err
		}
		for _, priority := range priorities {
			add(priority.ID, priority.Name)
		}
	case "help_center":
		if !manages {
			break
		}
		centers, err := a.app.helpcenter.GetAllHelpCenters()
		if err != nil {
			return "", err
		}
		for _, center := range centers {
			add(center.ID, center.Name)
		}
	case "attribute":
		attributes, err := a.app.customAttribute.GetAll("conversation" /** appliesTo **/)
		if err != nil {
			return "", err
		}
		for _, attribute := range attributes {
			add("attribute:"+attribute.Key, fmt.Sprintf("%s %s", attribute.Name, strings.Join(attribute.Values, ", ")))
		}
	default:
		return "Error: unknown type.", nil
	}
	if found == 0 {
		return "Nothing matches this name.", nil
	}
	return b.String(), nil
}

func (a *reportAsk) showChart(_ context.Context, args reportToolArgs) (string, error) {
	if len(a.cards) == maxReportToolCharts {
		return "Error: this answer already has enough charts.", nil
	}
	if _, err := a.query(args, args.Metrics); err != nil {
		return "", err
	}
	card := rmodels.Card{Title: strings.TrimSpace(args.Title), Type: args.Type, Metrics: args.Metrics, Group: args.Group, Filters: args.filters()}
	if err := a.app.report.ValidateCard(card); err != nil {
		return "", err
	}
	a.cards = append(a.cards, card)
	return "The chart is shown below the answer.", nil
}

// query turns a tool's arguments into a report query that covers only what the person may see.
func (a *reportAsk) query(args reportToolArgs, metrics []string) (rmodels.Query, error) {
	query := report.FilterQuery(args.filters(), a.app.setting.GetAppTimezone(), time.Now())
	query.Metrics, query.Group = metrics, args.Group
	return a.app.report.Limit(query, a.user)
}

// record keeps a lookup as a source of the answer and shows it while the answer is written.
func (a *reportAsk) record(source rmodels.Source) {
	a.sources = append(a.sources, source)
	a.app.report.AddStep(a.chatID, source)
}

// linkReferences links the conversations an answer mentions.
func (a *reportAsk) linkReferences(content string) string {
	return regexpReference.ReplaceAllStringFunc(content, func(match string) string {
		uuid, ok := a.references[match[1:]]
		if !ok {
			return match
		}
		return fmt.Sprintf("[%s](/inboxes/assigned/conversation/%s)", match, uuid)
	})
}

// filters writes the arguments the way a report page's link does.
func (args reportToolArgs) filters() rmodels.Filters {
	out := rmodels.Filters{}
	set := func(name, value string) {
		if value != "" {
			out[name] = value
		}
	}
	ids := func(name string, values []int) {
		text := make([]string, 0, len(values))
		for _, value := range values {
			text = append(text, strconv.Itoa(value))
		}
		set(name, strings.Join(text, ","))
	}
	set("from", args.From)
	set("to", args.To)
	set("statistic", args.Statistic)
	if args.BusinessHours {
		set("business_hours", "1")
	}
	ids("agents", args.Filters.AgentIDs)
	ids("teams", args.Filters.TeamIDs)
	ids("inboxes", args.Filters.InboxIDs)
	ids("tags", args.Filters.TagIDs)
	ids("priorities", args.Filters.PriorityIDs)
	if args.HelpCenterID > 0 {
		set("help_center", strconv.Itoa(args.HelpCenterID))
	}
	set("channels", strings.Join(args.Filters.Channels, ","))
	set("words", strings.Join(args.Filters.Words, ","))
	return out
}

// excerpt keeps the start and the end of a long transcript, where the question and the outcome are.
func excerpt(transcript string) string {
	runes := []rune(transcript)
	if len(runes) <= reportExcerptHeadSize+reportExcerptTailSize {
		return transcript
	}
	return string(runes[:reportExcerptHeadSize]) + "\n[...]\n" + string(runes[len(runes)-reportExcerptTailSize:])
}

func orNone(name string) string {
	if name == "" {
		return "none"
	}
	return name
}
