package learning

import (
	"fmt"
	"slices"

	"learnpath/internal/skills"
)

// GapStatus classifies a required skill against the learner's profile.
type GapStatus string

// Gap statuses.
const (
	StatusMissing  GapStatus = "missing"  // effective level below required
	StatusMet      GapStatus = "met"      // declared or earned level is enough
	StatusExcluded GapStatus = "excluded" // learner removed it from the gap
)

// Requirement is one skill the goal needs, with the reasons it is needed.
type Requirement struct {
	SkillID  int
	Name     string
	Required Level
	Declared Level
	Earned   Level
	Status   GapStatus
	// Prereqs are the requirement's graph ancestors that are also required.
	Prereqs []int
	Reasons []string
}

// Effective is the level the learner has today.
func (r Requirement) Effective() Level { return max(r.Declared, r.Earned) }

// Analysis is the result of comparing a profile with its goal.
type Analysis struct {
	Goal         Goal
	Requirements []Requirement // in learning order: graph parents first
}

// Missing returns the requirements the learner still lacks.
func (a Analysis) Missing() []Requirement { return a.filter(StatusMissing) }

// Met returns the requirements already covered by the profile.
func (a Analysis) Met() []Requirement { return a.filter(StatusMet) }

// Excluded returns the requirements the learner removed.
func (a Analysis) Excluded() []Requirement { return a.filter(StatusExcluded) }

func (a Analysis) filter(s GapStatus) []Requirement {
	var out []Requirement
	for _, r := range a.Requirements {
		if r.Status == s {
			out = append(out, r)
		}
	}
	return out
}

// Analyze computes the skill gap for the profile's goal.
//
// Every goal target is required at its level. Every graph ancestor of a
// target is required at Beginner level, because skills.json places the
// target under it (e.g. Kubernetes sits under DevOps). Skills the learner
// added are required at Beginner level, with their ancestors. Order is the
// goal's target order with each target's ancestors placed before it, then
// the learner's extra skills; the result is deterministic.
func Analyze(g *skills.Graph, p Profile) (Analysis, error) {
	goal, ok := GoalByID(p.GoalID)
	if !ok {
		return Analysis{}, invalid("no goal selected")
	}

	var order []int
	reqs := map[int]*Requirement{}
	need := func(id int, lvl Level, reason string) {
		r, ok := reqs[id]
		if !ok {
			r = &Requirement{SkillID: id, Name: g.Name(id)}
			reqs[id] = r
			order = append(order, id)
		}
		r.Required = max(r.Required, lvl)
		if !slices.Contains(r.Reasons, reason) {
			r.Reasons = append(r.Reasons, reason)
		}
	}
	addWithAncestors := func(id int, lvl Level, reason string) {
		anc := g.Ancestors(id)
		for i, a := range anc {
			child := id
			if i+1 < len(anc) {
				child = anc[i+1]
			}
			need(a, Beginner, fmt.Sprintf("%s sits under %s in the skill graph", g.Name(child), g.Name(a)))
		}
		need(id, lvl, reason)
	}

	for _, t := range goal.Targets {
		addWithAncestors(t.SkillID, t.Level,
			fmt.Sprintf("goal %q needs %s at %s level", goal.Title, g.Name(t.SkillID), t.Level))
	}
	for _, id := range p.ExtraTargets {
		if _, ok := g.Skill(id); !ok {
			continue
		}
		addWithAncestors(id, Beginner, "you added "+g.Name(id))
	}

	a := Analysis{Goal: goal}
	for _, id := range order {
		r := reqs[id]
		r.Declared = p.DeclaredLevel(id)
		r.Earned = p.EarnedLevel(id)
		for _, anc := range g.Ancestors(id) {
			if _, ok := reqs[anc]; ok {
				r.Prereqs = append(r.Prereqs, anc)
			}
		}
		switch {
		case slices.Contains(p.Excluded, id):
			r.Status = StatusExcluded
		case r.Effective() >= r.Required:
			r.Status = StatusMet
		default:
			r.Status = StatusMissing
		}
		a.Requirements = append(a.Requirements, *r)
	}
	return a, nil
}
