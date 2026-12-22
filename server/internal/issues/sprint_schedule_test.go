package issues

import (
	"slices"
	"strings"
	"testing"
	"time"

	"still/internal/api"
)

func TestSprintMidnightZoneBoundaries(t *testing.T) {
	for _, tc := range []struct{ zone, day, want string }{
		{"UTC", "2024-02-29", "2024-02-29T00:00:00Z"},
		{"Asia/Kathmandu", "2026-12-14", "2026-12-13T18:15:00Z"},
		{"America/New_York", "2026-03-08", "2026-03-08T05:00:00Z"},
		{"America/New_York", "2026-03-09", "2026-03-09T04:00:00Z"},
		{"America/New_York", "2028-12-31", "2028-12-31T05:00:00Z"},
		{"America/New_York", "2029-01-01", "2029-01-01T05:00:00Z"},
		{"America/New_York", "2044-12-31", "2044-12-31T05:00:00Z"},
		{"America/New_York", "2045-01-01", "2045-01-01T05:00:00Z"},
		{"Australia/Sydney", "2045-01-01", "2044-12-31T13:00:00Z"},
		{"America/Sao_Paulo", "2018-11-04", "2018-11-04T03:00:00Z"}, // 00:00 skipped
		{"America/Havana", "2020-11-01", "2020-11-01T04:00:00Z"},    // 00:00 twice
		{"Pacific/Apia", "2011-12-30", ""},                          // skipped date
	} {
		t.Run(tc.zone+"/"+tc.day, func(t *testing.T) {
			zone, err := time.LoadLocation(tc.zone)
			if err != nil {
				t.Fatal(err)
			}
			day, err := time.Parse(time.DateOnly, tc.day)
			if err != nil {
				t.Fatal(err)
			}
			got, err := sprintMidnight(day, zone)
			if tc.want == "" {
				if err == nil {
					t.Fatal("accepted a skipped date")
				}
			} else if err != nil || got.Format(time.RFC3339) != tc.want {
				t.Fatalf("got %v, %v; want %s", got, err, tc.want)
			}
		})
	}
}

func TestSprintCalendarValidationAndEffectiveBoundary(t *testing.T) {
	plan := api.Sprint{State: api.SprintPlanned}
	now := time.Date(2026, 12, 12, 19, 0, 0, 0, time.UTC)
	day, end, invalid := "2026-12-14", "2026-12-25", "2026-02-29"
	fields := api.SprintFields{Name: " Test ", Timezone: "Asia/Jakarta", NonWorkingDays: []int{7, 6}}
	undated, err := prepareSprint(nil, fields, false, now)
	if err != nil || undated.Name != "Test" || !slices.Equal(undated.NonWorkingDays, []int{6, 7}) {
		t.Fatal(undated, err)
	}
	if _, err := prepareSprint(&plan, fields, true, now); err == nil {
		t.Fatal("started without dates")
	}
	fields.StartDate, fields.EndDate = &day, &end
	for name, change := range map[string]func(*api.SprintFields){
		"name":         func(f *api.SprintFields) { f.Name = "bad\nname" },
		"goal":         func(f *api.SprintFields) { f.Goal = strings.Repeat("界", 2001) },
		"timezone":     func(f *api.SprintFields) { f.Timezone = "Local" },
		"unknown":      func(f *api.SprintFields) { f.Timezone = "No/Such" },
		"days":         func(f *api.SprintFields) { f.NonWorkingDays = []int{7, 7} },
		"out of range": func(f *api.SprintFields) { f.NonWorkingDays = []int{0} },
		"missing":      func(f *api.SprintFields) { f.EndDate = nil },
		"invalid":      func(f *api.SprintFields) { f.StartDate = &invalid },
		"reversed":     func(f *api.SprintFields) { f.StartDate, f.EndDate = f.EndDate, f.StartDate },
	} {
		bad := fields
		change(&bad)
		if _, err := prepareSprint(&plan, bad, false, now); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	start := time.Date(2026, 12, 13, 17, 0, 0, 0, time.UTC)
	active, err := prepareSprint(&plan, fields, true, now)
	if err != nil || !active.StartedAt.Equal(now) || !active.BaselineAt.Equal(start) {
		t.Fatal(active, err)
	}
	for _, instant := range []time.Time{start, start.Add(time.Hour)} {
		late, err := prepareSprint(&plan, fields, true, instant)
		if err != nil || !late.BaselineAt.Equal(instant) {
			t.Fatal(late, err)
		}
	}
	earlier, later := "2026-12-13", "2026-12-15"
	for _, tc := range []struct {
		when      time.Time
		day, zone string
		days      []int
		ok        bool
	}{
		{now, earlier, fields.Timezone, []int{6, 7}, false},
		{now, day, "UTC", []int{6, 7}, false},
		{now, day, fields.Timezone, []int{}, false},
		{start.Add(-time.Nanosecond), later, fields.Timezone, []int{6, 7}, true},
		{start, later, fields.Timezone, []int{6, 7}, false},
		{start, day, fields.Timezone, []int{7, 6}, true},
	} {
		edit := fields
		edit.StartDate, edit.Timezone, edit.NonWorkingDays = &tc.day, tc.zone, tc.days
		edit.Goal = "Revised"
		got, err := prepareSprint(&active, edit, false, tc.when)
		if (err == nil) != tc.ok {
			t.Fatalf("unexpected scheduling result for %+v: %v", tc, err)
		}
		if err == nil && (got.Goal != "Revised" || !got.StartedAt.Equal(now) || tc.day == later && !got.BaselineAt.Equal(start.AddDate(0, 0, 1))) {
			t.Fatalf("incorrect reschedule: %+v", got)
		}
	}
}
