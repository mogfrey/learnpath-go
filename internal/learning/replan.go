package learning

// Replan explains how a path changed after the goal or profile changed.
type Replan struct {
	Cause       string   `json:"cause"`
	FromGoal    string   `json:"from_goal"`
	ToGoal      string   `json:"to_goal"`
	CarriedOver []string `json:"carried_over,omitempty"` // done steps credited in the new path
	Added       []string `json:"added,omitempty"`        // steps new in this path
	Dropped     []string `json:"dropped,omitempty"`      // steps no longer needed
	// KeptHistory are dropped steps the learner had completed; the
	// completions stay on the profile and count again if needed later.
	KeptHistory []string `json:"kept_history,omitempty"`
	Next        string   `json:"next,omitempty"`
}

// Changed reports whether the path differs in any way worth showing.
func (r Replan) Changed() bool {
	return r.FromGoal != r.ToGoal || len(r.Added) > 0 || len(r.Dropped) > 0
}

// Diff compares two paths. Completed work is never deleted by a replan.
func Diff(cause string, before, after Path) Replan {
	r := Replan{Cause: cause, FromGoal: before.Goal.Title, ToGoal: after.Goal.Title}
	for _, s := range after.Steps {
		if _, ok := before.Step(s.SkillID); !ok {
			r.Added = append(r.Added, s.Name)
		}
		if s.Status == StepDone {
			r.CarriedOver = append(r.CarriedOver, s.Name)
		}
	}
	for _, s := range before.Steps {
		if _, ok := after.Step(s.SkillID); ok {
			continue
		}
		r.Dropped = append(r.Dropped, s.Name)
		if s.Status == StepDone {
			r.KeptHistory = append(r.KeptHistory, s.Name)
		}
	}
	if next, ok := after.Next(); ok {
		r.Next = next.Name
	}
	return r
}
