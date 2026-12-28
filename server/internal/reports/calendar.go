package reports

import (
	"errors"
	"strings"
	"time"

	"still/internal/api"
)

const windowDays = 366

// day is a civil date, not an instant. Use UTC solely for the Gregorian
// calendar: even the whole range 0001–9999 fits in Unix seconds (not Duration).
type day int64

func civil(t time.Time) day {
	y, m, d := t.Date()
	return day(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Unix() / 86400)
}

func parseDay(s string) (day, error) {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil || t.Year() < 1 {
		return 0, errors.New("invalid report date")
	}
	return civil(t), nil
}

func (d day) utc() time.Time { return time.Unix(int64(d)*86400, 0).UTC() }
func (d day) date() string   { return d.utc().Format(time.DateOnly) }

// Index by ISO weekday, with Monday=1.
type calendar struct {
	zone                                      *time.Location
	off                                       [8]bool
	workingPerWeek                            int
	start, end, baseline, asOf, from, through day
}

func (c calendar) nonWorking(d day) bool {
	return c.off[(int(d.utc().Weekday())+6)%7+1]
}

// Count working days in (start, d], independently of the selected window.
func (c calendar) working(d day) int64 {
	weeks := (d - c.start) / 7
	n := int64(weeks) * int64(c.workingPerWeek)
	for i := c.start + 7*weeks + 1; i <= d; i++ {
		if !c.nonWorking(i) {
			n++
		}
	}
	return n
}

func newCalendar(s api.Sprint, at time.Time, from string) (calendar, error) {
	var c calendar
	invalid := errors.New("invalid sprint calendar")
	if s.Timezone == "" || s.Timezone == "Local" || s.Timezone == "localtime" || s.NonWorkingDays == nil ||
		strings.HasPrefix(s.Timezone, "right/") || strings.HasPrefix(s.Timezone, "posix/") {
		return c, invalid
	}
	zone, err := time.LoadLocation(s.Timezone)
	if err != nil {
		return c, err
	}
	c.zone = zone
	for i, weekday := range s.NonWorkingDays {
		if weekday < 1 || weekday > 7 || i > 0 && weekday <= s.NonWorkingDays[i-1] {
			return c, invalid
		}
		c.off[weekday] = true
	}
	c.workingPerWeek = 7 - len(s.NonWorkingDays)
	c.asOf = civil(at.In(zone))
	planned := s.State == api.SprintPlanned
	if !s.State.Valid() || !s.Tracking.Valid() || (s.StartDate == nil) != (s.EndDate == nil) ||
		planned != (s.StartedAt == nil) || planned != (s.BaselineAt == nil) ||
		(s.State == api.SprintCompleted) != (s.CompletedAt != nil) {
		return c, invalid
	}
	if s.StartDate != nil {
		if c.start, err = parseDay(*s.StartDate); err != nil {
			return c, err
		}
		if c.end, err = parseDay(*s.EndDate); err != nil || c.start > c.end {
			return c, invalid
		}
	}
	if planned {
		return c, nil
	}
	if s.StartDate == nil || s.BaselineAt.Before(*s.StartedAt) || s.CompletedAt != nil && s.CompletedAt.Before(*s.BaselineAt) {
		return c, invalid
	}
	c.baseline = civil(s.BaselineAt.In(zone))
	last := max(c.end, c.asOf)
	c.from = max(c.start, c.asOf-windowDays+1)
	if from != "" {
		d, err := parseDay(from)
		if err != nil {
			return c, err
		}
		c.from = min(last, max(c.start, d))
	}
	c.through = min(last, c.from+windowDays-1)
	return c, nil
}

func (c calendar) chart(r *api.BurndownReport, deltas []int64) {
	last := max(c.end, c.asOf)
	r.FirstDate, r.LastDate = new(c.start.date()), new(last.date())
	if c.from > c.start {
		r.PreviousFrom = new(max(c.start, c.from-windowDays).date())
	}
	if c.through < last {
		r.NextFrom = new((c.through + 1).date())
	}

	eligible := c.working(c.end)
	remaining := r.Totals.InitialRemaining
	// An empty starting scope has no baseline to burn down. Use the scope
	// added during the sprint so the guideline is not a flat line at zero.
	guidelineBase := float64(r.Totals.InitialRemaining)
	if guidelineBase == 0 && r.Totals.ScopeChange > 0 {
		guidelineBase = float64(r.Totals.ScopeChange)
	}
	r.Days = make([]api.BurndownDay, len(deltas))
	for i, delta := range deltas {
		d := c.from + day(i)
		row := &r.Days[i]
		row.Date, row.NonWorking = d.date(), c.nonWorking(d)
		remaining += delta
		if d >= c.baseline && d <= c.asOf {
			row.Remaining = new(remaining)
		}
		switch {
		case d == c.start: // Also a one-day plan.
			row.Guideline = guidelineBase
		case d >= c.end:
			row.Guideline = 0
		case eligible == 0:
			row.Guideline = guidelineBase * float64(c.end-d) / float64(c.end-c.start)
		default:
			row.Guideline = guidelineBase * float64(eligible-c.working(d)) / float64(eligible)
		}
	}
}
