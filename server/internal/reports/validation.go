package reports

import (
	"reflect"

	"still/internal/api"
)

// Accepts checks report-specific invariants in addition to the store's key,
// version and checksum. Always compare to the authorized database snapshot.
func (p Plan) Accepts(r api.BurndownReport) bool {
	h, c := p.header, p.calendar
	if r.ProjectId != h.ProjectId || r.Revision != h.Revision || r.AsOf != h.AsOf || r.Unit != h.Unit ||
		!reflect.DeepEqual(r.Sprint, h.Sprint) || r.Days == nil || r.Events == nil ||
		r.PlannedIssues < 0 || r.PlannedPoints < 0 || r.EventCount < 0 || r.EventCount > p.lastSeq {
		return false
	}
	if h.State != api.BurnReady || r.State == api.BurnEmpty {
		if h.State == api.BurnReady {
			h.State = api.BurnEmpty
		}
		if h.State == api.BurnPlanned || h.State == api.BurnScheduled {
			h.PlannedIssues, h.PlannedPoints = r.PlannedIssues, r.PlannedPoints
		}
		return reflect.DeepEqual(r, h)
	}
	t := r.Totals
	if r.State != api.BurnReady || r.PlannedIssues != 0 || r.PlannedPoints != 0 || t.StartingScope < 0 ||
		t.InitialRemaining < 0 || t.InitialRemaining > t.StartingScope || t.Completed < 0 || t.Remaining < 0 ||
		t.Completed != t.StartingScope+t.ScopeChange-t.Remaining {
		return false
	}

	// Rebuild just the bounded calendar scaffold. Actuals are supplied by
	// history, but their presence, dates and final value are deterministic.
	h.Totals = t
	c.chart(&h, make([]int64, c.through-c.from+1))
	if len(h.Days) != len(r.Days) || !reflect.DeepEqual(h.FirstDate, r.FirstDate) || !reflect.DeepEqual(h.LastDate, r.LastDate) ||
		!reflect.DeepEqual(h.NextFrom, r.NextFrom) || !reflect.DeepEqual(h.PreviousFrom, r.PreviousFrom) {
		return false
	}
	for i, d := range r.Days {
		want := h.Days[i]
		if d.Date != want.Date || d.NonWorking != want.NonWorking || d.Guideline != want.Guideline || (d.Remaining == nil) != (want.Remaining == nil) {
			return false
		}
		if d.Remaining != nil && (*d.Remaining < 0 || d.Date == r.AsOf && *d.Remaining != t.Remaining) {
			return false
		}
	}

	// M4 reserves a contiguous sequence; folded rows are a prefix.
	last := p.lastSeq
	if p.beforeSeq != 0 {
		last = min(last, p.beforeSeq-1)
	}
	n := max(0, last-(p.lastSeq-r.EventCount))
	if int64(len(r.Events)) != min(n, pageSize) || (r.NextBefore != nil) != (n > pageSize) {
		return false
	}
	if r.NextBefore != nil && *r.NextBefore != last-pageSize+1 {
		return false
	}
	for i, e := range r.Events {
		if e.Seq != last-int64(i) || !e.Action.Valid() || e.IssueId == "" || e.Key == "" || e.Title == "" || e.Source == "" ||
			e.Type != api.Task && e.Type != api.Story && e.Type != api.Bug || e.Remaining < 0 ||
			e.OccurredAt.Before(*h.Sprint.BaselineAt) || e.OccurredAt.After(p.at) || e.Date != civil(e.OccurredAt.In(c.zone)).date() {
			return false
		}
		if e.Seq == p.lastSeq && e.Remaining != t.Remaining || i > 0 && e.Remaining+r.Events[i-1].RemainingDelta != r.Events[i-1].Remaining {
			return false
		}
	}
	return true
}
