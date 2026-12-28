package reports

import (
	"math/rand/v2"
	"slices"
	"testing"
	"time"

	"still/internal/api"
)

func instant(value string) time.Time {
	v, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		panic(err)
	}
	return v
}

func fixture(start, end, at string) Snapshot {
	base := instant(start + "T00:00:00Z")
	return Snapshot{At: instant(at), ProjectID: "p", Revision: 2, Sprint: api.Sprint{
		Id: "s", Name: "Sprint 24", State: api.SprintActive, Tracking: api.SprintTracked,
		Timezone: "UTC", NonWorkingDays: []int{6, 7}, StartDate: &start, EndDate: &end, StartedAt: &base, BaselineAt: &base,
	}}
}

func card(points int, done bool) *State {
	c := &State{ID: "i", Key: "AB-1", Title: "Saved", Type: api.Task, ColumnName: "Open", Done: done}
	if points >= 0 {
		c.Points = &points
	}
	if done {
		c.ColumnName = "Done"
	}
	return c
}

func scope(cards ...*State) Scope {
	var s Scope
	for _, c := range cards {
		s.Include(c)
	}
	return s
}

func event(seq int64, at time.Time, action api.BurndownAction, before, after *State) Event {
	return Event{Seq: seq, At: at, Action: action, Source: "api.edit", Before: before, After: after, Available: true}
}

func calculate(t *testing.T, s Snapshot, q Query, base Scope, events []Event) api.BurndownReport {
	t.Helper()
	s.LastSeq = int64(len(events))
	p, err := Prepare(s, q)
	if err != nil {
		t.Fatal(err)
	}
	r := p.Calculate(base, slices.Values(events))
	if !p.Accepts(r) {
		t.Fatalf("rejected own report: %s, totals %+v, %d days, %d events", r.State, r.Totals, len(r.Days), r.EventCount)
	}
	return r
}

func TestSprint24(t *testing.T) {
	s := fixture("2026-12-14", "2026-12-25", "2026-12-22T12:00:00Z")
	var base Scope
	for _, n := range []int{8, 5, 5, 3, 5, 2, 1, 2, 5} {
		base.Include(card(n, false))
	}
	base.Include(&State{Type: api.Epic, Points: new(100)})
	base.Include(&State{Type: api.Subtask, Points: new(100)})
	at := func(d int) time.Time { return time.Date(2026, 12, d, 9, 0, 0, 0, time.UTC) }
	events := []Event{
		event(1, at(15), api.BurnRemove, card(5, false), nil),
		event(2, at(16), api.BurnAdd, nil, card(3, false)),
		event(3, at(17), api.BurnComplete, card(1, false), card(1, true)),
		event(4, at(18), api.BurnComplete, card(5, false), card(5, true)),
		event(5, at(21), api.BurnAdd, nil, card(1, false)),
		event(6, at(22), api.BurnAdd, nil, card(2, false)),
	}
	for _, tc := range []struct {
		unit        api.BurndownUnit
		guideline22 float64
		totals      api.BurndownTotals
		daily       []int64
	}{
		{api.BurnPoints, 12, api.BurndownTotals{StartingScope: 36, InitialRemaining: 36, ScopeChange: 1, Completed: 6, Remaining: 31}, []int64{36, 31, 34, 33, 28, 28, 28, 29, 31}},
		{api.BurnIssues, 3, api.BurndownTotals{StartingScope: 9, InitialRemaining: 9, ScopeChange: 2, Completed: 2, Remaining: 9}, []int64{9, 8, 9, 8, 7, 7, 7, 8, 9}},
	} {
		r := calculate(t, s, Query{Unit: tc.unit}, base, events)
		if r.Totals != tc.totals || r.State != api.BurnReady || len(r.Days) != 12 || r.EventCount != 6 {
			t.Fatal(tc.unit, r.Totals, r.State)
		}
		for i, d := range r.Days {
			if d.Date != at(14+i).Format(time.DateOnly) || d.NonWorking != (i == 5 || i == 6) {
				t.Fatal(i, d)
			}
			if i < len(tc.daily) {
				if d.Remaining == nil || *d.Remaining != tc.daily[i] {
					t.Fatal(i, d)
				}
			} else if d.Remaining != nil {
				t.Fatal("future actual", d)
			}
		}
		if r.Days[8].Guideline != tc.guideline22 || r.Days[4].Guideline != r.Days[6].Guideline || r.Days[11].Guideline != 0 {
			t.Fatal("guideline", r.Days)
		}
	}
}

func TestGuidelineUsesAddedScopeWhenStartingScopeIsZero(t *testing.T) {
	s := fixture("2026-12-23", "2027-01-05", "2026-12-25T12:00:00Z")
	events := []Event{event(1, instant("2026-12-23T09:00:00Z"), api.BurnAdd, nil, card(10, false))}
	r := calculate(t, s, Query{Unit: api.BurnPoints}, scope(), events)
	if r.Totals.StartingScope != 0 || r.Totals.ScopeChange != 10 || r.Days[0].Guideline != 10 {
		t.Fatal("guideline start", r.Totals, r.Days[0])
	}
	if r.Days[len(r.Days)-1].Guideline != 0 {
		t.Fatal("guideline end", r.Days[len(r.Days)-1])
	}
	if r.Days[5].Guideline <= 0 || r.Days[5].Guideline >= 10 {
		t.Fatal("guideline should decline", r.Days[5])
	}
}

func TestScheduledFoldAndCompoundBoundary(t *testing.T) {
	s := fixture("2026-03-01", "2026-03-02", "2026-03-01T00:00:00Z")
	at := s.At
	s.Sprint.StartedAt = new(at.Add(-time.Hour))
	base := scope(card(5, false))
	changes := []Event{
		event(1, at.Add(-time.Minute), api.BurnRemove, card(5, false), nil),
		event(2, at.Add(-time.Nanosecond), api.BurnAdd, nil, card(-1, false)),
		event(3, at, api.BurnEstimate, card(-1, false), card(0, false)),
		event(4, at, api.BurnEstimate, card(0, false), card(8, false)),
		event(5, at, api.BurnComplete, card(8, false), card(8, true)),
		event(6, at, api.BurnReopen, card(8, true), card(8, false)),
	}
	q := Query{Unit: api.BurnPoints}
	if r := calculate(t, s, q, base, changes[:1]); r.State != api.BurnEmpty || len(r.Days) != 0 {
		t.Fatal(r)
	}
	if r := calculate(t, s, q, base, changes[:2]); r.State != api.BurnReady || r.EventCount != 0 || r.Totals.Remaining != 0 {
		t.Fatal(r)
	}
	r := calculate(t, s, q, base, changes)
	if r.Totals.StartingScope != 0 || r.Totals.ScopeChange != 8 || r.EventCount != 4 || len(r.Events) != 4 || r.Events[3].BeforePoints != nil || *r.Events[3].AfterPoints != 0 {
		t.Fatal(r)
	}
	for i, v := range []int64{8, 0, 8, 0} {
		if r.Events[i].Seq != int64(6-i) || r.Events[i].Remaining != v {
			t.Fatal(i, r.Events[i])
		}
	}
	r = calculate(t, s, Query{Unit: api.BurnIssues}, base, changes)
	if r.Totals.StartingScope != 1 || r.Totals.ScopeChange != 0 || r.Totals.Remaining != 1 {
		t.Fatal(r.Totals)
	}
	changes = append(changes, event(7, at, api.BurnRemove, card(8, false), nil))
	if r = calculate(t, s, q, base, changes); r.State != api.BurnReady || r.Totals.Remaining != 0 {
		t.Fatal("removal lost history", r)
	}
}

func TestGeneratedDirectRecountAfterEveryChange(t *testing.T) {
	rng := rand.New(rand.NewPCG(11, 24))
	s := fixture("2026-02-21", "2026-02-21", "2026-02-21T18:00:00Z")
	live := []*State{nil, card(-1, false), card(8, true), card(0, true), card(3, false), nil}
	base := scope(live...)
	var events []Event
	for n := range 160 {
		i := rng.IntN(len(live))
		before := live[i]
		var next *State
		var action api.BurndownAction
		switch {
		case before == nil:
			action = api.BurnAdd
			next = card(rng.IntN(10)-1, rng.IntN(2) == 0)
		case rng.IntN(4) == 0:
			action = api.BurnRemove
		case rng.IntN(2) == 0:
			action = api.BurnEstimate
			points := rng.IntN(10) - 1
			if before.Points == nil && points < 0 || before.Points != nil && points == *before.Points {
				points++
			}
			next = card(points, before.Done)
		default:
			v := *before
			v.Done = !v.Done
			next = &v
			action = api.BurnComplete
			if before.Done {
				action = api.BurnReopen
			}
		}
		live[i] = next
		events = append(events, event(int64(n+1), s.At, action, before, next))
		for _, unit := range []api.BurndownUnit{api.BurnPoints, api.BurnIssues} {
			var total, remaining int64
			for _, v := range live {
				if v == nil {
					continue
				}
				var weight int64
				if unit == api.BurnIssues {
					weight = 1
				} else if v.Points != nil {
					weight = int64(*v.Points)
				}
				total += weight
				if !v.Done {
					remaining += weight
				}
			}
			r := calculate(t, s, Query{Unit: unit}, base, events)
			if r.Totals.Remaining != remaining || r.Totals.Completed != total-remaining || r.Events[0].Remaining != remaining || *r.Days[0].Remaining != remaining {
				t.Fatalf("step %d %s: %+v, recount %d of %d", n, unit, r.Totals, remaining, total)
			}
		}
	}
}

func TestEventPagesRunAcrossDateWindows(t *testing.T) {
	s := fixture("2000-01-01", "2000-01-02", "2026-02-21T18:00:00Z")
	var events []Event
	for i := range 205 {
		events = append(events, event(int64(i+1), *s.Sprint.BaselineAt, api.BurnAdd, nil, card(1, false)))
	}
	for _, tc := range []struct{ before, first, last, next int64 }{{0, 205, 106, 106}, {106, 105, 6, 6}, {6, 5, 1, 0}, {101, 100, 1, 0}, {1, 0, 1, 0}} {
		r := calculate(t, s, Query{Unit: api.BurnPoints, BeforeSeq: tc.before}, scope(), events)
		if r.EventCount != 205 || r.Totals.Remaining != 205 || *r.Days[0].Remaining != 205 || int64(len(r.Events)) != tc.first-tc.last+1 {
			t.Fatal(tc, r.Totals, len(r.Events))
		}
		if (r.NextBefore == nil) != (tc.next == 0) || r.NextBefore != nil && *r.NextBefore != tc.next {
			t.Fatal(tc, r.NextBefore)
		}
		for j, e := range r.Events {
			if e.Seq != tc.first-int64(j) || e.Remaining != e.Seq {
				t.Fatal(tc, j, e)
			}
		}
	}
}
