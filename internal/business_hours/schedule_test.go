package businesshours

import (
	"testing"
	"time"

	"github.com/abhinavxd/libredesk/internal/business_hours/models"
)

func TestScheduleElapsed(t *testing.T) {
	const kolkata = "Asia/Kolkata"
	week := models.BusinessHours{
		Hours:    []byte(`{"Monday":{"open":"09:00","close":"18:00"},"Tuesday":{"open":"09:00","close":"18:00"},"Friday":{"open":"09:00","close":"18:00"}}`),
		Holidays: []byte(`[{"name":"Holiday","date":"2026-12-08"}]`),
	}
	night := models.BusinessHours{Hours: []byte(`{"Monday":{"open":"22:00","close":"06:00"}}`)}
	overlap := models.BusinessHours{Hours: []byte(`{"Monday":{"open":"22:00","close":"06:00"},"Tuesday":{"open":"04:00","close":"12:00"}}`)}
	weekend := models.BusinessHours{Hours: []byte(`{"Saturday":{"open":"10:00","close":"12:00"},"Sunday":{"open":"10:00","close":"11:00"}}`)}
	dst := models.BusinessHours{Hours: []byte(`{"Sunday":{"open":"00:00","close":"06:00"}}`)}
	late := models.BusinessHours{Hours: []byte(`{"Sunday":{"open":"22:00","close":"02:30"}}`)}
	skipped := models.BusinessHours{Hours: []byte(`{"Sunday":{"open":"01:30","close":"02:30"}}`)}

	for _, tc := range []struct {
		name       string
		hours      models.BusinessHours
		timezone   string
		start, end string
		want       time.Duration
	}{
		{"always open", models.BusinessHours{IsAlwaysOpen: true}, "", "2026-12-07T00:00", "2026-12-09T00:00", 48 * time.Hour},
		{"inside one shift", week, kolkata, "2026-12-07T10:00", "2026-12-07T10:45", 45 * time.Minute},
		{"before opening", week, kolkata, "2026-12-07T06:00", "2026-12-07T09:30", 30 * time.Minute},
		{"after closing", week, kolkata, "2026-12-07T17:00", "2026-12-07T23:00", time.Hour},
		{"closed all along", week, kolkata, "2026-12-05T10:00", "2026-12-06T10:00", 0},
		{"weekend in between", week, kolkata, "2026-12-04T17:00", "2026-12-07T10:00", 2 * time.Hour},
		{"holiday is skipped", week, kolkata, "2026-12-07T17:00", "2026-12-08T17:00", time.Hour},
		{"night shift from the evening before", night, "UTC", "2026-12-08T02:00", "2026-12-08T09:00", 4 * time.Hour},
		{"clocks go forward", dst, "America/New_York", "2026-03-08T00:00", "2026-03-08T12:00", 5 * time.Hour},
		// 02:30 does not exist that day, and closing before opening must not turn into a night shift.
		{"clocks skip the closing time", skipped, "America/New_York", "2026-03-08T00:00", "2026-03-10T00:00", 0},
		{"clocks change before a night shift ends", late, "America/New_York", "2026-03-08T12:00", "2026-03-10T00:00", 4*time.Hour + 30*time.Minute},
		{"overlapping shifts count once", overlap, "UTC", "2026-12-07T00:00", "2026-12-09T00:00", 14 * time.Hour},
		{"clocks skip midnight", weekend, "America/Santiago", "2026-09-05T00:00", "2026-09-07T00:00", 3 * time.Hour},
		{"end before start", week, kolkata, "2026-12-07T12:00", "2026-12-07T10:00", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			schedule, err := NewSchedule(tc.hours, tc.timezone)
			if err != nil {
				t.Fatal(err)
			}
			loc := time.UTC
			if tc.timezone != "" {
				loc, _ = time.LoadLocation(tc.timezone)
			}
			start, err := time.ParseInLocation("2006-01-02T15:04", tc.start, loc)
			if err != nil {
				t.Fatal(err)
			}
			end, err := time.ParseInLocation("2006-01-02T15:04", tc.end, loc)
			if err != nil {
				t.Fatal(err)
			}
			if got := schedule.Elapsed(start, end); got != tc.want {
				t.Fatalf("elapsed = %s, want %s", got, tc.want)
			}
		})
	}
	if _, err := NewSchedule(week, "Nowhere/Land"); err == nil {
		t.Fatal("an unknown time zone was accepted")
	}
}
