package learning

import (
	"slices"
	"strings"
	"time"

	"learnpath/internal/skills"
)

// StepStatus is the progress state of one path step.
type StepStatus string

// Step statuses.
const (
	StepDone   StepStatus = "done"   // completed, now or in an earlier plan
	StepReady  StepStatus = "ready"  // all graph prerequisites are done
	StepLocked StepStatus = "locked" // a prerequisite step is not done yet
)

// Step is one entry of a learning path.
type Step struct {
	Number   int
	SkillID  int
	Name     string
	From     Level // effective level when the step was planned
	To       Level
	Exercise Exercise
	Status   StepStatus
	// BlockedBy names unfinished prerequisite steps when Status is locked.
	BlockedBy []string
	Reasons   []string
	// Completion is set when Status is done.
	Completion *Completion
}

// Path is an ordered learning path.
type Path struct {
	Goal  Goal
	Steps []Step
}

// Next returns the first step that can be worked on now.
func (p Path) Next() (Step, bool) {
	for _, s := range p.Steps {
		if s.Status == StepReady {
			return s, true
		}
	}
	return Step{}, false
}

// Done counts completed steps.
func (p Path) Done() int {
	n := 0
	for _, s := range p.Steps {
		if s.Status == StepDone {
			n++
		}
	}
	return n
}

// Complete reports whether every step is done.
func (p Path) Complete() bool { return len(p.Steps) > 0 && p.Done() == len(p.Steps) }

// Step finds the step for a skill.
func (p Path) Step(skillID int) (Step, bool) {
	for _, s := range p.Steps {
		if s.SkillID == skillID {
			return s, true
		}
	}
	return Step{}, false
}

// BuildPath turns an analysis into an ordered path. A step exists for each
// non-excluded requirement whose declared level is too low; it is marked
// done when completed work already covers it, so earned progress shows up
// in every plan where it is still relevant. Exercises come from the starter
// set; BuildPathWith takes a catalog.
func BuildPath(a Analysis, p Profile) Path { return BuildPathWith(a, p, starter) }

// BuildPathWith is BuildPath with exercises from cat. The exercise text
// never affects the steps, their order or their status.
func BuildPathWith(a Analysis, p Profile, cat *Catalog) Path {
	path := Path{Goal: a.Goal}
	done := map[int]bool{}
	for _, r := range a.Requirements {
		if r.Status == StatusExcluded || r.Declared >= r.Required {
			continue
		}
		s := Step{
			Number:   len(path.Steps) + 1,
			SkillID:  r.SkillID,
			Name:     r.Name,
			From:     r.Effective(),
			To:       r.Required,
			Exercise: cat.For(r.SkillID, r.Name, r.Required),
			Reasons:  r.Reasons,
		}
		if r.Earned >= r.Required {
			s.Status = StepDone
			s.From = r.Declared
			s.Completion = latestCompletion(p, r.SkillID)
			done[r.SkillID] = true
		}
		path.Steps = append(path.Steps, s)
	}
	inPath := map[int]bool{}
	for _, s := range path.Steps {
		inPath[s.SkillID] = true
	}
	for i := range path.Steps {
		s := &path.Steps[i]
		if s.Status == StepDone {
			continue
		}
		s.Status = StepReady
		for _, pre := range a.prereqsOf(s.SkillID) {
			if inPath[pre] && !done[pre] {
				s.Status = StepLocked
				s.BlockedBy = append(s.BlockedBy, nameOf(path, pre))
			}
		}
	}
	return path
}

func (a Analysis) prereqsOf(id int) []int {
	for _, r := range a.Requirements {
		if r.SkillID == id {
			return r.Prereqs
		}
	}
	return nil
}

func nameOf(p Path, id int) string {
	if s, ok := p.Step(id); ok {
		return s.Name
	}
	return ""
}

func latestCompletion(p Profile, id int) *Completion {
	var best *Completion
	for i := range p.Completed {
		c := &p.Completed[i]
		if c.SkillID == id && (best == nil || c.At.After(best.At)) {
			cp := *c
			best = &cp
		}
	}
	return best
}

// Plan runs Analyze and BuildPath together, with the starter exercises.
func Plan(g *skills.Graph, p Profile) (Analysis, Path, error) { return PlanWith(g, p, starter) }

// PlanWith is Plan with exercises from cat.
func PlanWith(g *skills.Graph, p Profile, cat *Catalog) (Analysis, Path, error) {
	a, err := Analyze(g, p)
	if err != nil {
		return Analysis{}, Path{}, err
	}
	return a, BuildPathWith(a, p, cat), nil
}

// CompleteStep marks the step for skillID done after the learner confirms
// the pass check. Only ready steps can be completed, so the graph order is
// respected. The completion is stored on the profile by skill. It plans
// with the starter exercises, which have no checklists.
func CompleteStep(g *skills.Graph, p *Profile, skillID int, evidence string, confirmed bool, now time.Time) error {
	return CompleteStepWith(g, p, starter, skillID, Finish{Evidence: evidence, Confirmed: confirmed}, now)
}

// Finish is what the learner submits to finish a milestone.
type Finish struct {
	Evidence  string
	Confirmed bool
	// Generated is set when the learner works on an accepted generated
	// alternative instead of the built-in exercise. Alternatives have no
	// checklist, so the built-in one is not required for them.
	Generated bool
	// Exercise is the selected generated exercise, supplied by the caller.
	Exercise *ExerciseSnapshot
}

// CompleteStepWith is CompleteStep with exercises from cat. When the step's
// built-in exercise has mini-tasks and the learner is doing that exercise,
// every mini-task must be ticked (SetMiniTasks) as well as the pass check
// confirmed and evidence given. Earlier completions are never re-checked.
func CompleteStepWith(g *skills.Graph, p *Profile, cat *Catalog, skillID int, f Finish, now time.Time) error {
	_, path, err := PlanWith(g, *p, cat)
	if err != nil {
		return err
	}
	step, ok := path.Step(skillID)
	if !ok {
		return invalid("%s is not a step in the current path", g.Name(skillID))
	}
	switch step.Status {
	case StepDone:
		return invalid("%s is already done", step.Name)
	case StepLocked:
		return invalid("finish %s first", strings.Join(step.BlockedBy, ", "))
	}
	if tasks := step.Exercise.MiniTasks; !f.Generated && len(tasks) > 0 {
		done := len(p.Ticks(skillID, step.To, step.Exercise.ChecklistVariant()))
		if done < len(tasks) {
			return invalid("tick all %d mini-tasks before finishing (%d of %d done)", len(tasks), done, len(tasks))
		}
	}
	evidence, confirmed := f.Evidence, f.Confirmed
	if !confirmed {
		return invalid("confirm that the pass check succeeded")
	}
	evidence = strings.TrimSpace(evidence)
	if evidence == "" || len(evidence) > MaxEvidenceLen {
		return invalid("describe your evidence in 1-%d characters", MaxEvidenceLen)
	}
	snapshot := &ExerciseSnapshot{Outcome: step.Exercise.Outcome, Task: step.Exercise.Task, PassCheck: step.Exercise.PassCheck, Variant: step.Exercise.ChecklistVariant()}
	if f.Generated {
		snapshot = nil
		if f.Exercise != nil {
			copy := *f.Exercise
			snapshot = &copy
		}
	}
	p.Completed = append(p.Completed, Completion{
		SkillID:   skillID,
		Level:     step.To,
		Evidence:  evidence,
		Exercise:  snapshot,
		GoalID:    p.GoalID,
		GoalTitle: path.Goal.Title,
		At:        now.UTC(),
	})
	return nil
}

// UndoStep removes every completion for a skill.
func UndoStep(p *Profile, skillID int) {
	p.Completed = slices.DeleteFunc(p.Completed, func(c Completion) bool { return c.SkillID == skillID })
}
