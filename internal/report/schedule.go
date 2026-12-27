package report

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/envelope"
	notifier "github.com/abhinavxd/libredesk/internal/notification"
	"github.com/abhinavxd/libredesk/internal/report/models"
	smodels "github.com/abhinavxd/libredesk/internal/setting/models"
	umodels "github.com/abhinavxd/libredesk/internal/user/models"
	"github.com/lib/pq"
)

const (
	scheduleInterval = time.Minute
	sendTimeout      = 30 * time.Minute
	maxRecipients    = 100

	emailTemplate = "report"
)

type userStore interface {
	GetAgent(id int, email string) (umodels.User, error)
}

type settingsStore interface {
	GetAppTimezone() string
	GetEmailNotification() (smodels.EmailNotification, error)
}

type templateRenderer interface {
	RenderInMemoryTemplate(name string, data any) (string, error)
}

type mailer interface {
	SendSync(message notifier.Message) error
}

type summarizer interface {
	CompletionConfigured() bool
	SummarizeReport(ctx context.Context, report string) (string, error)
}

// RunSchedules emails saved reports when they are due.
func (m *Manager) RunSchedules(ctx context.Context) {
	ticker := time.NewTicker(scheduleInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.sendDue(ctx)
		}
	}
}

func (m *Manager) SaveSchedule(ctx context.Context, id int, schedule models.Schedule, user umodels.User) (models.SavedReport, error) {
	report, err := m.editableReport(ctx, id, user)
	if err != nil {
		return report, err
	}
	invalid := envelope.NewError(envelope.InputError, m.i18n.T("report.invalidSchedule"), nil)
	slices.Sort(schedule.RecipientIDs)
	schedule.RecipientIDs = slices.Compact(schedule.RecipientIDs)
	if !slices.Contains([]string{models.FrequencyDaily, models.FrequencyWeekly, models.FrequencyMonthly}, schedule.Frequency) ||
		schedule.Weekday < 1 || schedule.Weekday > 7 || schedule.MonthDay < 1 || schedule.MonthDay > 31 || schedule.Hour < 0 || schedule.Hour > 23 ||
		len(schedule.RecipientIDs) == 0 || len(schedule.RecipientIDs) > maxRecipients {
		return report, invalid
	}
	if err := m.checkEmail(); err != nil {
		return report, err
	}
	var (
		denied     []string
		recipients = make([]int64, 0, len(schedule.RecipientIDs))
	)
	for _, recipient := range schedule.RecipientIDs {
		agent, err := m.users.GetAgent(int(recipient), "" /** email **/)
		// Agents deleted since they were chosen drop off the list.
		if isNotFound(err) {
			continue
		}
		if err != nil {
			return report, err
		}
		recipients = append(recipients, recipient)
		if !m.canReceive(report, agent) {
			denied = append(denied, strings.TrimSpace(agent.FullName()))
		}
	}
	if len(denied) > 0 {
		return report, envelope.NewError(envelope.InputError, m.i18n.Ts("report.recipientsWithoutAccess", "names", strings.Join(denied, ", ")), nil)
	}
	if len(recipients) == 0 {
		return report, invalid
	}
	if _, err := m.db.ExecContext(ctx, m.q.UpsertReportSchedule, id, schedule.Frequency, schedule.Weekday, schedule.MonthDay, schedule.Hour,
		pq.Array(recipients), schedule.WithSummary, nextRun(schedule, time.Now(), m.location())); err != nil {
		return report, m.queryError(err, "error saving report schedule")
	}
	return m.SavedReport(ctx, id, user)
}

// MoveSchedules works out every schedule's next time in the current workspace timezone.
func (m *Manager) MoveSchedules(ctx context.Context) error {
	var schedules []models.Schedule
	if err := m.db.SelectContext(ctx, &schedules, m.q.GetWaitingReportSchedules); err != nil {
		return m.queryError(err, "error fetching report schedules")
	}
	for _, schedule := range schedules {
		// A schedule that was sent or edited meanwhile already has its next time.
		if _, err := m.db.ExecContext(ctx, m.q.MoveReportSchedule, schedule.ReportID, nextRun(schedule, time.Now(), m.location()), schedule.NextRunAt); err != nil {
			return m.queryError(err, "error moving report schedule")
		}
	}
	return nil
}

func (m *Manager) DeleteSchedule(ctx context.Context, id int, user umodels.User) error {
	if _, err := m.editableReport(ctx, id, user); err != nil {
		return err
	}
	if _, err := m.db.ExecContext(ctx, m.q.DeleteReportSchedule, id); err != nil {
		return m.queryError(err, "error deleting report schedule")
	}
	return nil
}

// SendReport emails a report to the person asking for it.
func (m *Manager) SendReport(ctx context.Context, id int, withSummary bool, user umodels.User) error {
	report, err := m.SavedReport(ctx, id, user)
	if err != nil {
		return err
	}
	if err := m.checkEmail(); err != nil {
		return err
	}
	return m.send(ctx, report, []umodels.User{user}, time.Now(), withSummary)
}

// sendDue emails every report whose time has come. Each is moved to its next time first, so a crash cannot send it twice.
func (m *Manager) sendDue(ctx context.Context) {
	var due []models.Schedule
	if err := m.db.SelectContext(ctx, &due, m.q.GetDueReportSchedules); err != nil {
		if !errors.Is(err, context.Canceled) {
			m.lo.Error("error fetching due report schedules", "error", err)
		}
		return
	}
	for _, schedule := range due {
		// One moment decides both, so a run is never sent late now and again as the next one.
		now, loc := time.Now(), m.location()
		result, err := m.db.ExecContext(ctx, m.q.StartReportSchedule, schedule.ReportID, nextRun(schedule, now, loc), schedule.NextRunAt)
		if err != nil {
			m.lo.Error("error starting report schedule", "report_id", schedule.ReportID, "error", err)
			continue
		}
		// Someone stopped or changed the schedule while the reports before it were sent.
		if started, err := result.RowsAffected(); err != nil || started == 0 {
			continue
		}
		if err := m.sendSchedule(ctx, schedule, lastRun(schedule, now, loc)); err != nil {
			m.lo.Error("error sending scheduled report", "report_id", schedule.ReportID, "error", err)
			// A shutdown that interrupts the email is recorded too.
			if _, err := m.db.ExecContext(context.WithoutCancel(ctx), m.q.FailReportSchedule, schedule.ReportID, err.Error()); err != nil {
				m.lo.Error("error recording failed report schedule", "report_id", schedule.ReportID, "error", err)
			}
		}
	}
}

// sendSchedule emails one scheduled report to everyone on its list who can still see it. Its relative dates count from at.
func (m *Manager) sendSchedule(ctx context.Context, schedule models.Schedule, at time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	if err := m.checkEmail(); err != nil {
		return err
	}
	var reports []models.SavedReport
	if err := m.db.SelectContext(ctx, &reports, m.q.GetScheduledReport, schedule.ReportID); err != nil {
		return m.queryError(err, "error fetching scheduled report")
	}
	// A private report stops with its owner's account.
	if len(reports) == 0 {
		return nil
	}
	var (
		recipients []umodels.User
		lookupErr  error
	)
	for _, id := range schedule.RecipientIDs {
		agent, err := m.users.GetAgent(int(id), "" /** email **/)
		if err != nil && !isNotFound(err) {
			m.lo.Error("error fetching report recipient", "report_id", schedule.ReportID, "user_id", id, "error", err)
			lookupErr = err
			continue
		}
		if err != nil || !m.canReceive(reports[0], agent) {
			m.lo.Warn("skipping report recipient without access", "report_id", schedule.ReportID, "user_id", id)
			continue
		}
		recipients = append(recipients, agent)
	}
	if len(recipients) == 0 && lookupErr == nil {
		return errors.New(m.i18n.T("report.schedule.nobody"))
	}
	if err := m.send(ctx, reports[0], recipients, at, schedule.WithSummary); err != nil {
		return err
	}
	return lookupErr
}

// send emails a report to each person with the numbers they may see. Relative dates count from at.
func (m *Manager) send(ctx context.Context, report models.SavedReport, recipients []umodels.User, at time.Time, withSummary bool) error {
	var (
		known     = map[string]models.Report{}
		summaries = map[string][]string{}
		failed    []string
	)
	for _, user := range recipients {
		name := strings.TrimSpace(user.FullName())
		email, err := m.buildEmail(ctx, report, user, at, known)
		if err != nil {
			m.lo.Error("error building report email", "report_id", report.ID, "user_id", user.ID, "error", err)
			failed = append(failed, name)
			continue
		}
		if withSummary && email.text != "" && m.summarizer != nil && m.summarizer.CompletionConfigured() {
			if _, ok := summaries[email.text]; !ok {
				// The numbers are worth sending even when the AI is unavailable.
				summary, err := m.summarizer.SummarizeReport(ctx, email.text)
				if err != nil {
					m.lo.Error("error summarizing report", "report_id", report.ID, "error", err)
				}
				summaries[email.text] = summaryPoints(summary)
			}
			email.content.Summary = summaries[email.text]
		}
		body, err := m.template.RenderInMemoryTemplate(emailTemplate, email.content)
		if err != nil {
			return fmt.Errorf("rendering report email: %w", err)
		}
		if err := m.mailer.SendSync(notifier.Message{
			RecipientEmails: []string{user.Email.String},
			Subject:         report.Name + ": " + email.content.Dates,
			Content:         body,
			Provider:        notifier.ProviderEmail,
			Attachments:     email.files,
		}); err != nil {
			m.lo.Error("error emailing report", "report_id", report.ID, "user_id", user.ID, "error", err)
			failed = append(failed, name)
		}
	}
	if len(failed) > 0 {
		return envelope.NewError(envelope.GeneralError, m.i18n.Ts("report.emailFailed", "names", strings.Join(failed, ", ")), nil)
	}
	return nil
}

// summaryPoints splits the AI's bullet points into plain lines. Names in the data are untrusted, so no markup of the AI's reaches the email.
func summaryPoints(summary string) []string {
	var points []string
	for line := range strings.Lines(summary) {
		if line = strings.TrimSpace(strings.ReplaceAll(strings.TrimLeft(line, "-*• \t"), "**", "")); line != "" {
			points = append(points, line)
		}
	}
	return points
}

// checkEmail returns an error while email notifications are turned off.
func (m *Manager) checkEmail() error {
	email, err := m.settings.GetEmailNotification()
	if err != nil {
		return err
	}
	if !email.Enabled {
		return envelope.NewError(envelope.InputError, m.i18n.T("report.emailDisabled"), nil)
	}
	return nil
}

// canReceive reports whether an agent can see the report's numbers.
func (m *Manager) canReceive(report models.SavedReport, agent umodels.User) bool {
	if agent.Type != umodels.UserTypeAgent || !agent.Enabled || !agent.Email.Valid {
		return false
	}
	_, err := m.Limit(FilterQuery(report.Filters, "UTC", time.Now()), agent)
	return err == nil
}

// isNotFound reports whether an error means the agent no longer exists.
func isNotFound(err error) bool {
	var e envelope.Error
	return errors.As(err, &e) && e.ErrorType == envelope.NotFoundError
}

// location returns the workspace timezone.
func (m *Manager) location() *time.Location {
	loc, err := time.LoadLocation(m.settings.GetAppTimezone())
	if err != nil {
		return time.UTC
	}
	return loc
}

// nextRun returns the first time after now that a schedule is due. A month without the chosen day uses its last one.
func nextRun(schedule models.Schedule, now time.Time, loc *time.Location) time.Time {
	local := now.In(loc)
	for day := 0; ; day++ {
		at := time.Date(local.Year(), local.Month(), local.Day()+day, schedule.Hour, 0, 0, 0, loc)
		// An hour that a clock change skips can come out as the one before it.
		if at.Hour() == (schedule.Hour+23)%24 {
			at = at.Add(time.Hour)
		}
		if !at.After(now) {
			continue
		}
		lastDay := time.Date(at.Year(), at.Month()+1, 0, 0, 0, 0, 0, loc).Day()
		switch {
		case schedule.Frequency == models.FrequencyWeekly && (int(at.Weekday())+6)%7+1 != schedule.Weekday:
		case schedule.Frequency == models.FrequencyMonthly && at.Day() != min(schedule.MonthDay, lastDay):
		default:
			return at
		}
	}
}

// lastRun returns the latest time a schedule was due, so after a long outage people get the newest report.
func lastRun(schedule models.Schedule, now time.Time, loc *time.Location) time.Time {
	at := schedule.NextRunAt
	for next := nextRun(schedule, at, loc); !next.After(now); next = nextRun(schedule, next, loc) {
		at = next
	}
	return at
}
