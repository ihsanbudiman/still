package change

import (
	"math/rand/v2"
	"reflect"
	"testing"
)

// Reconstruct both reporting units after each generated mutation. The
// oracle counts the final states directly, without replaying the events.
func TestSprintEventDeltasMatchRecount(t *testing.T) {
	type totals struct{ scope, open, points, remaining int }
	weight := func(s *sprintState) totals {
		if s == nil {
			return totals{}
		}
		v := totals{scope: 1}
		if s.Points != nil {
			v.points = int(*s.Points)
		}
		if !s.Done {
			v.open, v.remaining = 1, v.points
		}
		return v
	}
	rng := rand.New(rand.NewPCG(41, 29))
	var cards [12]*sprintState
	var got totals
	for step := range 1000 {
		index := rng.IntN(len(cards))
		before := cards[index]
		var after *sprintState
		if rng.IntN(5) != 0 {
			after = &sprintState{Done: rng.IntN(2) == 1}
			if n := int32(rng.IntN(6) - 1); n >= 0 {
				after.Points = &n
			}
		}
		events := appendSprintEvents(nil, before, after)
		var actions []string
		switch {
		case before == nil && after != nil:
			actions = []string{"add"}
		case before != nil && after == nil:
			actions = []string{"remove"}
		case before != nil && after != nil:
			if !reflect.DeepEqual(before.Points, after.Points) {
				actions = append(actions, "estimate")
			}
			if !before.Done && after.Done {
				actions = append(actions, "complete")
			}
			if before.Done && !after.Done {
				actions = append(actions, "reopen")
			}
		}
		if len(events) != len(actions) {
			t.Fatalf("step %d: got %d events, want %v", step, len(events), actions)
		}
		state := before
		for j, event := range events {
			if event.Action != actions[j] || !reflect.DeepEqual(event.Before, state) {
				t.Fatalf("step %d: discontinuous %s (expected %s)", step, event.Action, actions[j])
			}
			from, to := weight(event.Before), weight(event.After)
			got.scope += to.scope - from.scope
			got.open += to.open - from.open
			got.points += to.points - from.points
			got.remaining += to.remaining - from.remaining
			state = event.After
		}
		cards[index] = after
		var want totals
		for _, card := range cards {
			if card == nil {
				continue
			}
			want.scope++
			if !card.Done {
				want.open++
			}
			if card.Points != nil {
				want.points += int(*card.Points)
				if !card.Done {
					want.remaining += int(*card.Points)
				}
			}
		}
		if got != want || !reflect.DeepEqual(state, after) {
			t.Fatalf("step %d: replay %+v, recount %+v", step, got, want)
		}
	}
}
