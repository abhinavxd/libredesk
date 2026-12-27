package sla

import (
	"encoding/json"
	"fmt"
	"regexp"
	"time"

	businesshours "github.com/abhinavxd/libredesk/internal/business_hours"
	"github.com/abhinavxd/libredesk/internal/business_hours/models"
)

var (
	ErrInvalidSLADuration = fmt.Errorf("invalid SLA duration")
	ErrMaxIterations      = fmt.Errorf("sla: exceeded maximum iterations - check configuration")
	ErrInvalidTime        = fmt.Errorf("invalid time")
)

func (m *Manager) IsWithinBusinessHours(assignedTeamID int, at time.Time) (bool, error) {
	hours, timezone, err := m.getBusinessHoursAndTimezone(assignedTeamID)
	if err != nil {
		return false, err
	}
	return isWithinBusinessHours(hours, timezone, at)
}

// BusinessDuration returns the working time between start and end on the team's schedule, or on the default schedule when the team has none.
func (m *Manager) BusinessDuration(assignedTeamID int, start, end time.Time) (time.Duration, error) {
	hours, timezone, err := m.getBusinessHoursAndTimezone(assignedTeamID)
	if err != nil {
		return 0, err
	}
	schedule, err := businesshours.NewSchedule(hours, timezone)
	if err != nil {
		return 0, err
	}
	return schedule.Elapsed(start, end), nil
}

// CalculateDeadline computes the SLA deadline from a start time and SLA duration in minutes
// considering the provided holidays, working hours, and time zone.
func (m *Manager) CalculateDeadline(start time.Time, slaMinutes int, businessHours models.BusinessHours, timeZone string) (time.Time, error) {
	if slaMinutes <= 0 {
		return time.Time{}, ErrInvalidSLADuration
	}

	remaining := time.Duration(slaMinutes) * time.Minute
	// If business is always open, return the deadline as the start time plus the SLA duration.
	if businessHours.IsAlwaysOpen {
		return start.Add(remaining), nil
	}

	// Load the specified time zone.
	loc, err := time.LoadLocation(timeZone)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid time zone %s: %v", timeZone, err)
	}

	// Convert start time to the specified time zone.
	currentTime := start.In(loc)
	maxIterations := ((slaMinutes+59)/60)*24 + 1

	// Unmarshal working hours.
	var workingHours map[string]models.WorkingHours
	if err := json.Unmarshal(businessHours.Hours, &workingHours); err != nil {
		return time.Time{}, fmt.Errorf("could not unmarshal working hours for SLA deadline calcuation: %v", err)
	}

	// Unmarshal holidays.
	var holidays = []models.Holiday{}
	if len(businessHours.Holidays) > 0 {
		if err := json.Unmarshal(businessHours.Holidays, &holidays); err != nil {
			return time.Time{}, fmt.Errorf("could not unmarshal holidays for SLA deadline calcuation: %v", err)
		}
	}

	// Create a map of holidays.
	holidaysMap := make(map[string]struct{})
	for _, holiday := range holidays {
		holidaysMap[holiday.Date] = struct{}{}
	}

	iterations := 0
	for remaining > 0 {
		iterations++
		if iterations > maxIterations {
			return time.Time{}, ErrMaxIterations
		}

		// Move to next day if current day is a holiday.
		dateStr := currentTime.Format(time.DateOnly)
		if _, isHoliday := holidaysMap[dateStr]; isHoliday {
			currentTime = nextDay(currentTime, loc)
			continue
		}

		// Get working hours for the current day.
		dayOfWeek := currentTime.Weekday().String()
		workHours, exists := workingHours[dayOfWeek]

		// Not a working day, move to next day.
		if !exists {
			currentTime = nextDay(currentTime, loc)
			continue
		}

		// Parse open and close times for the current day in the specified time zone.
		var startOfWork, endOfWork time.Time
		var err error
		startOfWork, err = parseTime(currentTime, workHours.Open, loc)
		if err != nil {
			return time.Time{}, fmt.Errorf("invalid open time %s for %s: %v", workHours.Open, dayOfWeek, err)
		}
		endOfWork, err = parseTime(currentTime, workHours.Close, loc)
		if err != nil {
			return time.Time{}, fmt.Errorf("invalid close time %s for %s: %v", workHours.Close, dayOfWeek, err)
		}

		// Adjust to start of work if current time is before it.
		if currentTime.Before(startOfWork) {
			currentTime = startOfWork
		}

		// Move to next day if current time is after end of work.
		if currentTime.After(endOfWork) {
			currentTime = nextDay(startOfWork, loc)
			continue
		}

		// Count partial minutes before closing when carrying the SLA into the next workday.
		available := endOfWork.Sub(currentTime)
		if available >= remaining {
			return currentTime.Add(remaining), nil
		}

		remaining -= available
		currentTime = nextDay(startOfWork, loc)
	}

	return currentTime, nil
}

func isWithinBusinessHours(hours models.BusinessHours, timezone string, at time.Time) (bool, error) {
	if hours.IsAlwaysOpen {
		return true, nil
	}
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		return false, err
	}
	at = at.In(loc)
	var holidays []models.Holiday
	if len(hours.Holidays) > 0 {
		if err := json.Unmarshal(hours.Holidays, &holidays); err != nil {
			return false, err
		}
	}
	previous := at.AddDate(0, 0, -1)
	previousHoliday := false
	for _, holiday := range holidays {
		if holiday.Date == at.Format(time.DateOnly) {
			return false, nil
		}
		if holiday.Date == previous.Format(time.DateOnly) {
			previousHoliday = true
		}
	}
	var schedule map[string]models.WorkingHours
	if err := json.Unmarshal(hours.Hours, &schedule); err != nil {
		return false, err
	}
	// A shift can start the previous evening even when today has no scheduled hours.
	for _, date := range []time.Time{at, previous} {
		day, ok := schedule[date.Weekday().String()]
		if !ok || (date == previous && previousHoliday) {
			continue
		}
		open, err := parseTime(date, day.Open, loc)
		if err != nil {
			return false, err
		}
		close, err := parseTime(date, day.Close, loc)
		if err != nil {
			return false, err
		}
		if close.Before(open) {
			close = close.AddDate(0, 0, 1)
		}
		if !at.Before(open) && at.Before(close) {
			return true, nil
		}
	}
	return false, nil
}

// nextDay advances the time to the start of the next day in the specified time zone.
func nextDay(t time.Time, loc *time.Location) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, loc)
}

// parseTime parses a time string in "HH:MM" format and returns a time.Time object for the given date and location.
func parseTime(date time.Time, timeStr string, loc *time.Location) (time.Time, error) {
	// Validate timeStr is in "HH:MM" format.
	matched, err := regexp.MatchString(`^(?:[01]\d|2[0-3]):[0-5]\d$`, timeStr)
	if err != nil {
		return time.Time{}, fmt.Errorf("could not validate time string %s: %v", timeStr, err)
	}
	if !matched {
		return time.Time{}, ErrInvalidTime
	}

	parsedTime, err := time.ParseInLocation("15:04", timeStr, loc)
	if err != nil {
		return time.Time{}, err
	}
	return time.Date(date.Year(), date.Month(), date.Day(), parsedTime.Hour(), parsedTime.Minute(), 0, 0, loc), nil
}
