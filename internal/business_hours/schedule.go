package businesshours

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/abhinavxd/libredesk/internal/business_hours/models"
)

// shift is one weekday's opening and closing time as offsets from midnight.
type shift struct {
	open, close time.Duration
}

// Schedule answers how much working time lies between two instants.
type Schedule struct {
	alwaysOpen bool
	loc        *time.Location
	shifts     map[time.Weekday]shift
	holidays   map[string]struct{}
}

// NewSchedule parses business hours once so many intervals can be measured against them.
func NewSchedule(hours models.BusinessHours, timezone string) (Schedule, error) {
	s := Schedule{alwaysOpen: hours.IsAlwaysOpen}
	if s.alwaysOpen {
		return s, nil
	}
	loc, err := time.LoadLocation(timezone)
	if err != nil {
		return s, fmt.Errorf("loading time zone %q: %w", timezone, err)
	}
	s.loc = loc

	var days map[string]models.WorkingHours
	if err := json.Unmarshal(hours.Hours, &days); err != nil {
		return s, fmt.Errorf("parsing working hours: %w", err)
	}
	s.shifts = make(map[time.Weekday]shift, len(days))
	for day := time.Sunday; day <= time.Saturday; day++ {
		hours, ok := days[day.String()]
		if !ok {
			continue
		}
		open, err := clockOffset(hours.Open)
		if err != nil {
			return s, fmt.Errorf("parsing opening time for %s: %w", day, err)
		}
		close, err := clockOffset(hours.Close)
		if err != nil {
			return s, fmt.Errorf("parsing closing time for %s: %w", day, err)
		}
		s.shifts[day] = shift{open: open, close: close}
	}

	var holidays []models.Holiday
	if len(hours.Holidays) > 0 {
		if err := json.Unmarshal(hours.Holidays, &holidays); err != nil {
			return s, fmt.Errorf("parsing holidays: %w", err)
		}
	}
	s.holidays = make(map[string]struct{}, len(holidays))
	for _, holiday := range holidays {
		s.holidays[holiday.Date] = struct{}{}
	}
	return s, nil
}

// Elapsed returns the working time between start and end. A shift past midnight belongs to the day it starts, and time in two shifts counts once.
func (s Schedule) Elapsed(start, end time.Time) time.Duration {
	if !end.After(start) {
		return 0
	}
	if s.alwaysOpen {
		return end.Sub(start)
	}

	var total time.Duration
	first, counted := start.In(s.loc), start
	// Starting a day early catches a night shift that began the evening before.
	for offset := -1; ; offset++ {
		midnight := time.Date(first.Year(), first.Month(), first.Day()+offset, 0, 0, 0, 0, s.loc)
		// A clock change can skip midnight, which then comes out as 23:00 the day before.
		if midnight.Hour() == 23 {
			midnight = midnight.Add(time.Hour)
		}
		if midnight.After(end) {
			return total
		}
		hours, ok := s.shifts[midnight.Weekday()]
		if !ok {
			continue
		}
		if _, ok := s.holidays[midnight.Format(time.DateOnly)]; ok {
			continue
		}
		closing := hours.close
		if closing < hours.open {
			closing += 24 * time.Hour
		}
		open, close := clockOn(midnight, hours.open), clockOn(midnight, closing)
		if open.Before(counted) {
			open = counted
		}
		if close.After(end) {
			close = end
		}
		if close.After(open) {
			total += close.Sub(open)
			counted = close
		}
	}
}

// clockOffset parses "HH:MM" into the time since midnight.
func clockOffset(value string) (time.Duration, error) {
	at, err := time.Parse("15:04", value)
	if err != nil {
		return 0, err
	}
	return time.Duration(at.Hour())*time.Hour + time.Duration(at.Minute())*time.Minute, nil
}

// clockOn returns the wall clock time on a day, which differs from adding the offset when the clocks change. An offset past 24 hours is on the next day.
func clockOn(midnight time.Time, offset time.Duration) time.Time {
	return time.Date(midnight.Year(), midnight.Month(), midnight.Day(), int(offset.Hours()), int(offset.Minutes())%60, 0, 0, midnight.Location())
}
