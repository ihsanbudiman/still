package issues

import (
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"still/internal/api"
	"still/internal/change"
)

// A midnight transition may skip or repeat 00:00. Find the first instant
// of this local date in the successive UTC-offset intervals around it.
// A calendar date skipped altogether (e.g. Apia 2011-12-30) is invalid.
func sprintMidnight(day time.Time, zone *time.Location) (time.Time, error) {
	for cursor := day.Add(-24 * time.Hour); cursor.Before(day.Add(24 * time.Hour)); {
		local := cursor.In(zone)
		_, offset := local.Zone()
		_, until := local.ZoneBounds()
		// Recurring timezone rules can report a synthetic year end
		// after 365 days, leaving Dec 31 of a leap year outside the
		// reported interval. Resume at the next UTC year boundary.
		if !until.IsZero() && !until.After(cursor) {
			until = time.Date(cursor.UTC().Year()+1, time.January, 1, 0, 0, 0, 0, time.UTC)
		}
		candidate := day.Add(-time.Duration(offset) * time.Second)
		if candidate.Before(cursor) {
			candidate = cursor
		}
		if (until.IsZero() || candidate.Before(until)) && candidate.In(zone).Format(time.DateOnly) == day.Format(time.DateOnly) {
			return candidate, nil
		}
		if until.IsZero() {
			break
		}
		cursor = until.UTC()
	}
	return time.Time{}, change.Invalid("Choose a date that exists in the sprint timezone.")
}

func prepareSprint(before *api.Sprint, in api.SprintFields, starting bool, now time.Time) (api.Sprint, error) {
	var s api.Sprint
	if before != nil {
		s = *before
		if s.State == api.SprintCompleted || starting && s.State != api.SprintPlanned {
			return s, change.Conflict("sprint_state", "This sprint is no longer eligible for this change.")
		}
	}
	name, err := configurationName(in.Name, 100)
	if err != nil {
		return s, err
	}
	if strings.ContainsRune(in.Goal, 0) || utf8.RuneCountInString(in.Goal) > 2000 {
		return s, change.Invalid("Use a sprint goal of at most 2,000 characters.")
	}
	if !validName(in.Timezone, 100) || in.Timezone == "Local" || in.Timezone == "localtime" ||
		strings.HasPrefix(in.Timezone, "right/") || strings.HasPrefix(in.Timezone, "posix/") {
		return s, change.Invalid("Choose an IANA timezone.")
	}
	zone, err := time.LoadLocation(in.Timezone)
	if err != nil {
		return s, change.Invalid("Choose an IANA timezone.")
	}
	days := slices.Clone(in.NonWorkingDays)
	if days == nil || len(days) > 7 {
		return s, change.Invalid("Choose non-working weekdays from 1 to 7.")
	}
	slices.Sort(days)
	for i, d := range days {
		if d < 1 || d > 7 || i > 0 && days[i-1] == d {
			return s, change.Invalid("Use each weekday from 1 to 7 at most once.")
		}
	}
	start, err := date(in.StartDate)
	if err != nil {
		return s, err
	}
	end, err := date(in.EndDate)
	if err != nil {
		return s, err
	}
	if start.Valid != end.Valid || start.Time.After(end.Time) || (starting || s.State == api.SprintActive) && !start.Valid {
		return s, change.Invalid("Set both dates in order before starting a sprint.")
	}
	var midnight time.Time
	if start.Valid {
		midnight, err = sprintMidnight(start.Time, zone)
		if err != nil {
			return s, err
		}
		if _, err := sprintMidnight(end.Time, zone); err != nil {
			return s, err
		}
	}
	if s.State == api.SprintActive {
		if s.Timezone != in.Timezone || !slices.Equal(s.NonWorkingDays, days) {
			return s, change.Conflict("sprint_calendar", "The timezone and working days are fixed after activation.")
		}
		if *s.StartDate != *in.StartDate {
			if !now.Before(*s.BaselineAt) || !midnight.After(now) {
				return s, change.Conflict("sprint_started", "Only a future sprint start can move to another future date.")
			}
			s.BaselineAt = &midnight
		}
	} else if starting {
		s.State, s.StartedAt, s.BaselineAt = api.SprintActive, &now, &now
		if midnight.After(now) {
			s.BaselineAt = &midnight
		}
	}
	s.Name, s.Goal, s.Timezone, s.NonWorkingDays = name, in.Goal, in.Timezone, days
	s.StartDate, s.EndDate = in.StartDate, in.EndDate
	return s, nil
}
