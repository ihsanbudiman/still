// Package reports projects immutable sprint snapshots and ordered changes.
package reports

import (
	"errors"
	"iter"
	"slices"
	"time"

	"still/internal/api"
)

const pageSize = 100

type Query struct {
	Unit      api.BurndownUnit
	From      string
	BeforeSeq int64 // zero requests the newest page
}

type Snapshot struct {
	ProjectID         string
	Revision, LastSeq int64
	Sprint            api.Sprint
	At                time.Time
}

// Plan resolves the evaluation boundary once, before any cache read. Ready
// becomes empty only after folding the effective baseline and all changes.
type Plan struct {
	header             api.BurndownReport
	calendar           calendar
	at                 time.Time
	lastSeq, beforeSeq int64
}

func Prepare(snapshot Snapshot, q Query) (Plan, error) {
	s, at := snapshot.Sprint, snapshot.At
	if s.CompletedAt != nil {
		at = *s.CompletedAt
	}
	if !q.Unit.Valid() || q.BeforeSeq < 0 || snapshot.LastSeq < 0 {
		return Plan{}, errors.New("invalid burndown parameters")
	}
	c, err := newCalendar(s, at, q.From)
	if err != nil {
		return Plan{}, err
	}
	r := api.BurndownReport{
		ProjectId: snapshot.ProjectID, Revision: snapshot.Revision, Sprint: s, Unit: q.Unit, AsOf: c.asOf.date(),
		Days: []api.BurndownDay{}, Events: []api.BurndownEvent{},
	}
	switch {
	case s.Tracking == api.SprintUntracked:
		r.State = api.BurnUntracked
	case s.State == api.SprintPlanned:
		r.State = api.BurnPlanned
	case at.Before(*s.BaselineAt):
		r.State = api.BurnScheduled
	default:
		r.State = api.BurnReady
	}
	return Plan{header: r, calendar: c, at: at, lastSeq: snapshot.LastSeq, beforeSeq: q.BeforeSeq}, nil
}

func (p Plan) State() api.BurndownState { return p.header.State }
func (p Plan) AsOf() string             { return p.header.AsOf }

// State is the reportable subset of M4's saved state. Nil means absent;
// a nil estimate on a present card is different from an explicit zero.
type State struct {
	ID         string        `json:"id"`
	Key        string        `json:"key"`
	Title      string        `json:"title"`
	Type       api.IssueType `json:"type"`
	ColumnName string        `json:"columnName"`
	Points     *int          `json:"points"`
	Done       bool          `json:"done"`
}

type Event struct {
	Seq           int64
	At            time.Time
	Source        string
	Action        api.BurndownAction
	Before, After *State
	Available     bool
}

// Scope is a constant-size tally of eligible baseline or planned cards.
type Scope struct {
	Issues, Points         int64
	openIssues, openPoints int64
}

func (s *Scope) Include(card *State) {
	if card == nil || card.Type != api.Task && card.Type != api.Story && card.Type != api.Bug {
		return
	}
	var points int64
	if card.Points != nil {
		points = int64(*card.Points)
	}
	s.Issues++
	s.Points += points
	if !card.Done {
		s.openIssues++
		s.openPoints += points
	}
}

func (s Scope) weights(unit api.BurndownUnit) (scope, open int64) {
	if unit == api.BurnIssues {
		return s.Issues, s.openIssues
	}
	return s.Points, s.openPoints
}

func (e Event) row(date day, scopeDelta, remainingDelta, remaining int64) api.BurndownEvent {
	card := e.After
	if card == nil {
		card = e.Before
	}
	r := api.BurndownEvent{
		Seq: e.Seq, Source: e.Source, Action: e.Action, OccurredAt: e.At.UTC(), Date: date.date(),
		IssueId: card.ID, Key: card.Key, Title: card.Title, Type: card.Type, Available: e.Available,
		ScopeDelta: scopeDelta, RemainingDelta: remainingDelta, Remaining: remaining,
	}
	if e.Before != nil {
		r.BeforeColumn = &e.Before.ColumnName
		r.BeforePoints = e.Before.Points
	}
	if e.After != nil {
		r.AfterColumn = &e.After.ColumnName
		r.AfterPoints = e.After.Points
	}
	return r
}

// Calculate consumes events in ascending sequence order. It retains only a
// window of daily deltas and a ring of the newest requested rows. Neither
// pagination cursor restricts the underlying arithmetic.
func (p Plan) Calculate(initial Scope, changes iter.Seq[Event]) api.BurndownReport {
	r, c := p.header, p.calendar
	if r.State != api.BurnReady {
		if r.State != api.BurnUntracked {
			r.PlannedIssues, r.PlannedPoints = initial.Issues, initial.Points
		}
		return r
	}
	deltas := make([]int64, c.through-c.from+1)
	t := &r.Totals
	t.StartingScope, t.InitialRemaining = initial.weights(r.Unit)
	t.Remaining = t.InitialRemaining
	members := initial.Issues
	var pageCount int64
	if changes == nil {
		changes = slices.Values([]Event(nil))
	}
	for e := range changes {
		if e.Seq > p.lastSeq {
			break
		}
		if e.At.After(p.at) {
			continue
		}
		var before, after Scope
		before.Include(e.Before)
		after.Include(e.After)
		if before.Issues+after.Issues == 0 {
			continue
		}
		oldScope, oldOpen := before.weights(r.Unit)
		newScope, newOpen := after.weights(r.Unit)
		scopeDelta, remainingDelta := newScope-oldScope, newOpen-oldOpen
		t.Remaining += remainingDelta
		if e.At.Before(*r.Sprint.BaselineAt) {
			members += after.Issues - before.Issues
			t.StartingScope += scopeDelta
			t.InitialRemaining += remainingDelta
			continue
		}
		t.ScopeChange += scopeDelta
		r.EventCount++
		d := civil(e.At.In(c.zone))
		if d <= c.through {
			// Changes on earlier pages contribute to the first closing value.
			deltas[max(0, d-c.from)] += remainingDelta
		}
		if p.beforeSeq != 0 && e.Seq >= p.beforeSeq {
			continue
		}
		row := e.row(d, scopeDelta, remainingDelta, t.Remaining)
		if pageCount < pageSize {
			r.Events = append(r.Events, row)
		} else {
			r.Events[pageCount%pageSize] = row
		}
		pageCount++
	}
	if members == 0 && r.EventCount == 0 {
		r.State = api.BurnEmpty
		return r
	}
	t.Completed = t.StartingScope + t.ScopeChange - t.Remaining
	if pageCount > pageSize {
		// The oldest retained value is at the next insertion slot.
		cut := pageCount % pageSize
		slices.Reverse(r.Events[:cut])
		slices.Reverse(r.Events[cut:])
		r.NextBefore = new(r.Events[pageSize-1].Seq)
	} else {
		slices.Reverse(r.Events)
	}
	c.chart(&r, deltas)
	return r
}
