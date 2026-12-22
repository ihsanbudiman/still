package issues

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"still/internal/api"
	"still/internal/change"
)

// A sprint is shared by every matching row. Gather partial metadata first
// so an undated row preceding a dated one cannot silently pick a default.
func (p *csvPlan) resolveSprints(ctx context.Context, tx *change.Tx, zone string) error {
	p.sprints = make(map[string]api.Sprint)
	var ordered []*csvItem
	first := make(map[string]*csvItem)
	for _, r := range p.rows {
		v := r.values
		name := v["sprint"]
		key := strings.ToLower(name)
		if name != "" {
			if _, err := configurationName(name, 100); err != nil || first[key] == nil && len(first) >= 128 {
				p.invalid(r.line, "sprint", "Use up to 128 sprints with names of 1–100 characters without controls.")
				continue
			}
			if !boardCard(r.issue.Type) {
				p.invalid(r.line, "sprint", "Only stories, tasks and bugs have a sprint. Sub-tasks inherit their parent's sprint.")
			}
			if first[key] == nil {
				first[key] = r
				ordered = append(ordered, r)
			}
		}
		switch strings.ToLower(v["sprintState"]) {
		case "closed", "complete", "completed":
			v["sprintState"] = "completed"
		case "future", "planned":
			v["sprintState"] = "planned"
		case "active":
			v["sprintState"] = "active"
		case "":
		default:
			p.invalid(r.line, "sprintState", "Choose planned, active or completed.")
		}
		for _, f := range []string{"sprintState", "sprintStart", "sprintEnd", "sprintTimezone", "sprintDays"} {
			if v[f] == "" {
				continue
			}
			if name == "" {
				p.invalid(r.line, f, "Provide the sprint name for this metadata.")
				continue
			}
			meta := first[key].values
			if meta[f] != "" && meta[f] != v[f] {
				p.invalid(r.line, f, "Use consistent metadata for the same sprint.")
				continue
			}
			meta[f] = v[f]
		}
	}
	p.Counts.Sprints = len(first)
	if len(first) == 0 {
		return nil
	}
	directory, err := sprintDirectory(ctx, tx, tx.ProjectID)
	if err != nil {
		return err
	}
	existing := make(map[string]api.Sprint)
	active := false
	for _, s := range directory {
		existing[strings.ToLower(s.Name)] = s
		active = active || s.State == api.SprintActive
	}
	for _, r := range ordered {
		key := strings.ToLower(r.values["sprint"])
		s := existing[key]
		if s.Id != "" {
			p.checkSprintMetadata(r, s)
		} else {
			s = p.newSprint(r, zone)
			if s.State == api.SprintActive {
				if active {
					p.invalid(r.line, "sprintState", "A project can have only one active sprint.")
				}
				active = true
			}
		}
		p.sprints[key] = s
	}
	// Resolve the entire sprint first: a later row can supply the state,
	// and an existing sprint can be referenced by name alone.
	for _, r := range p.rows {
		if r.issue.ColumnID != "" && !r.done && p.sprints[strings.ToLower(r.values["sprint"])].State == api.SprintCompleted {
			p.invalid(r.line, "sprint", "Completed sprints only accept finished issues. Set or map the status to a done column, or remove the sprint assignment and its metadata.")
		}
	}
	return nil
}

func csvSprintDays(days []int) string {
	if len(days) == 0 {
		return "none"
	}
	values := make([]string, len(days))
	for i, d := range days {
		values[i] = strconv.Itoa(d)
	}
	return strings.Join(values, ",")
}

func (p *csvPlan) checkSprintMetadata(r *csvItem, s api.Sprint) {
	if s.State == api.SprintCompleted && s.Tracking == api.SprintTracked {
		p.invalid(r.line, "sprint", "This completed sprint has frozen history. Use a distinct historical sprint name.")
	}
	for _, field := range []struct{ key, want string }{
		{"sprintState", string(s.State)}, {"sprintStart", valueOr(s.StartDate, "")}, {"sprintEnd", valueOr(s.EndDate, "")},
		{"sprintTimezone", s.Timezone}, {"sprintDays", csvSprintDays(s.NonWorkingDays)},
	} {
		if v := r.values[field.key]; v != "" && v != field.want {
			p.invalid(r.line, field.key, "The metadata disagrees with an existing sprint. Import does not change sprint settings.")
		}
	}
}

func (p *csvPlan) newSprint(r *csvItem, zone string) api.Sprint {
	v := r.values
	state := api.SprintState(v["sprintState"])
	if state == "" {
		state = api.SprintPlanned
	}
	if v["sprintTimezone"] != "" {
		zone = v["sprintTimezone"]
	}
	in := api.SprintFields{Name: v["sprint"], Timezone: zone, NonWorkingDays: []int{6, 7}}
	if start := v["sprintStart"]; start != "" {
		in.StartDate = &start
	}
	if end := v["sprintEnd"]; end != "" {
		in.EndDate = &end
	}
	if days := v["sprintDays"]; days != "" {
		in.NonWorkingDays = []int{}
		if days != "none" {
			for _, part := range strings.SplitN(days, ",", 8) {
				d, _ := strconv.Atoi(strings.TrimSpace(part))
				in.NonWorkingDays = append(in.NonWorkingDays, d)
			}
			slices.Sort(in.NonWorkingDays)
		}
	}
	// Use the normal sprint calendar validator. Actual activation timestamps
	// are assigned only at commit, never included in a stateless preview.
	s, err := prepareSprint(nil, in, false, time.Time{})
	if err != nil {
		p.invalid(r.line, "sprint", err.Error())
		return s
	}
	s.State, s.Tracking = state, api.SprintTracked
	if state != api.SprintPlanned && s.StartDate == nil {
		p.invalid(r.line, "sprintStart", "Active and completed sprints require a start and end date.")
		return s
	}
	switch state {
	case api.SprintCompleted:
		s.Tracking = api.SprintUntracked
		loc, _ := time.LoadLocation(zone)
		start, _ := time.Parse(time.DateOnly, *s.StartDate)
		end, _ := time.Parse(time.DateOnly, *s.EndDate)
		from, _ := sprintMidnight(start, loc)
		to, _ := sprintMidnight(end, loc)
		s.StartedAt, s.BaselineAt, s.CompletedAt = &from, &from, &to
		p.diagnostic("warning", r.line, "Sprint", "This completed sprint will have no burndown history.")
	case api.SprintActive:
		p.diagnostic("warning", r.line, "Sprint", "A new active sprint starts tracking at import, without earlier events.")
	default:
		p.diagnostic("warning", r.line, "Sprint", "A new planned sprint will be created.")
	}
	return s
}
