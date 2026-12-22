package reports

import (
	"slices"
	"testing"
	"time"

	"still/internal/api"
)

func TestLocalMidnightAndDST(t *testing.T) {
	for _, tc := range []struct {
		zone, start, end, baseline, first, second, asOf string
	}{
		// New York: the first and last minutes of the 23 and 25 hour Sundays.
		{"America/New_York", "2024-03-10", "2024-03-11", "2024-03-10T05:00:00Z", "2024-03-11T03:59:59Z", "2024-03-11T04:00:00Z", "2024-03-12T03:59:00Z"},
		{"America/New_York", "2024-11-03", "2024-11-04", "2024-11-03T04:00:00Z", "2024-11-04T04:59:59Z", "2024-11-04T05:00:00Z", "2024-11-05T04:59:00Z"},
		// Sao Paulo skipped 00:00. The first local instant was 01:00.
		{"America/Sao_Paulo", "2018-11-04", "2018-11-05", "2018-11-04T03:00:00Z", "2018-11-05T01:59:59Z", "2018-11-05T02:00:00Z", "2018-11-05T03:00:00Z"},
		{"Asia/Jakarta", "2024-02-29", "2024-03-01", "2024-02-28T17:00:00Z", "2024-02-29T16:59:59Z", "2024-02-29T17:00:00Z", "2024-02-29T19:00:00Z"},
	} {
		s := fixture(tc.start, tc.end, tc.asOf)
		s.Sprint.Timezone = tc.zone
		s.Sprint.BaselineAt = new(instant(tc.baseline))
		s.Sprint.StartedAt = s.Sprint.BaselineAt
		events := []Event{event(1, instant(tc.first), api.BurnAdd, nil, card(2, false)), event(2, instant(tc.second), api.BurnAdd, nil, card(3, false))}
		r := calculate(t, s, Query{Unit: api.BurnPoints}, scope(), events)
		if r.AsOf != tc.end || len(r.Days) != 2 || *r.Days[0].Remaining != 2 || *r.Days[1].Remaining != 5 || r.Events[0].Date != tc.end || r.Events[1].Date != tc.start {
			t.Fatal(tc, r)
		}
	}
}

func TestOneDayWeekendAndCalendarFallback(t *testing.T) {
	for _, tc := range []struct {
		end  string
		off  []int
		want []float64
	}{
		{"2026-12-18", []int{}, []float64{12, 0, 0, 0}},
		{"2026-12-20", []int{6, 7}, []float64{12, 6, 0, 0}},
		{"2026-12-21", []int{1, 2, 3, 4, 5, 6, 7}, []float64{12, 8, 4, 0}},
		{"2026-12-21", []int{6, 7}, []float64{12, 12, 12, 0}},
	} {
		s := fixture("2026-12-18", tc.end, "2026-12-21T08:00:00Z")
		s.Sprint.NonWorkingDays = tc.off
		events := []Event{event(1, *s.Sprint.BaselineAt, api.BurnComplete, card(12, false), card(12, true))}
		r := calculate(t, s, Query{Unit: api.BurnPoints}, scope(card(12, false)), events)
		if *r.LastDate != "2026-12-21" || len(r.Days) != 4 || *r.Days[0].Remaining != 0 {
			t.Fatal(tc, r)
		}
		for i, d := range r.Days {
			if d.Guideline != tc.want[i] {
				t.Fatal(tc, i, d)
			}
		}
	}
}

func TestStartedLateCompletedEarlyAndFrozenSequence(t *testing.T) {
	s := fixture("2024-02-27", "2024-03-02", "2099-01-01T00:00:00Z")
	s.Sprint.BaselineAt = new(instant("2024-02-28T08:00:00Z"))
	s.Sprint.StartedAt = s.Sprint.BaselineAt
	s.Sprint.State = api.SprintCompleted
	s.Sprint.CompletedAt = new(instant("2024-02-29T19:20:00Z"))
	s.LastSeq = 1
	events := []Event{
		event(1, *s.Sprint.CompletedAt, api.BurnAdd, nil, card(2, false)),
		event(2, *s.Sprint.CompletedAt, api.BurnRemove, card(6, false), nil),
	}
	p, err := Prepare(s, Query{Unit: api.BurnPoints})
	if err != nil {
		t.Fatal(err)
	}
	r := p.Calculate(scope(card(6, false)), slices.Values(events))
	if !p.Accepts(r) || r.AsOf != "2024-02-29" || len(r.Days) != 5 || r.EventCount != 1 || r.Totals.Remaining != 8 || r.Days[0].Remaining != nil || *r.Days[1].Remaining != 6 || *r.Days[2].Remaining != 8 || r.Days[3].Remaining != nil || r.Days[4].Remaining != nil {
		t.Fatal(r)
	}
	s.LastSeq = 2
	events[1].At = s.Sprint.CompletedAt.Add(time.Microsecond)
	p, err = Prepare(s, Query{Unit: api.BurnPoints})
	if err != nil {
		t.Fatal(err)
	}
	if r = p.Calculate(scope(card(6, false)), slices.Values(events)); r.EventCount != 1 || r.Totals.Remaining != 8 {
		t.Fatal(r)
	}
}

func TestCalendarBoundsAndLargeTotals(t *testing.T) {
	s := fixture("0001-01-01", "9999-12-31", "9999-12-31T23:59:59Z")
	var base Scope
	for range 10000 {
		base.Include(card(1_000_000, false))
	}
	window := func(from string) api.BurndownReport {
		return calculate(t, s, Query{Unit: api.BurnPoints, From: from}, base, nil)
	}
	r := window("")
	if *r.FirstDate != "0001-01-01" || *r.LastDate != "9999-12-31" || r.NextFrom != nil || r.PreviousFrom == nil || len(r.Days) != 366 || r.Days[365].Date != "9999-12-31" || r.Days[365].Guideline != 0 || *r.Days[365].Remaining != 10_000_000_000 {
		t.Fatal("last window", r.Totals)
	}
	prev := window(*r.PreviousFrom)
	if *prev.NextFrom != r.Days[0].Date || prev.Days[365].Guideline <= 0 {
		t.Fatal("previous window")
	}
	r = window("0001-01-01")
	if r.PreviousFrom != nil || r.Days[0].NonWorking || r.Days[0].Guideline != 10_000_000_000 || *r.NextFrom != "0002-01-02" {
		t.Fatal("first window")
	}
	next := window(*r.NextFrom)
	if *next.PreviousFrom != "0001-01-01" || next.Days[0].Date != *r.NextFrom {
		t.Fatal("next window")
	}
	mid := window("5000-01-01")
	if g := mid.Days[0].Guideline; g < 4_999_000_000 || g > 5_001_000_000 {
		t.Fatal("long denominator", g)
	}
}

func TestRejectMalformedCalendar(t *testing.T) {
	for _, corrupt := range []func(*api.Sprint){
		func(s *api.Sprint) { s.Timezone = "Local" }, func(s *api.Sprint) { s.Timezone = "Not/AZone" },
		func(s *api.Sprint) { s.NonWorkingDays = []int{1, 1} }, func(s *api.Sprint) { s.NonWorkingDays = []int{8} },
		func(s *api.Sprint) { s.NonWorkingDays = nil }, func(s *api.Sprint) { s.BaselineAt = nil },
		func(s *api.Sprint) { s.StartDate = new("0000-12-15") }, func(s *api.Sprint) { s.EndDate = new("2026-01-01") },
	} {
		s := fixture("2026-12-18", "2026-12-19", "2026-12-19T12:00:00Z")
		corrupt(&s.Sprint)
		if _, err := Prepare(s, Query{Unit: api.BurnPoints}); err == nil {
			t.Fatal("accepted invalid calendar", s.Sprint)
		}
	}
}
