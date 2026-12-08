// Package learning holds the deterministic core: learner profiles, goals,
// gap analysis, learning paths and progress. Nothing here calls an AI.
package learning

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"learnpath/internal/skills"
)

// Level is a coarse proficiency level.
type Level int

// Proficiency levels. None means the learner has not declared the skill.
const (
	None Level = iota
	Beginner
	Intermediate
	Advanced
)

// Levels lists the selectable levels, lowest first.
var Levels = []Level{Beginner, Intermediate, Advanced}

func (l Level) String() string {
	switch l {
	case None:
		return "none"
	case Beginner:
		return "beginner"
	case Intermediate:
		return "intermediate"
	case Advanced:
		return "advanced"
	}
	return fmt.Sprintf("level(%d)", int(l))
}

// Valid reports whether l is a level a learner can hold.
func (l Level) Valid() bool { return l >= Beginner && l <= Advanced }

// SkillLevel is a skill the learner declares, with a self-assessed level.
type SkillLevel struct {
	SkillID int   `json:"skill_id"`
	Level   Level `json:"level"`
}

// ExerciseSnapshot preserves the exercise shown when evidence was recorded.
type ExerciseSnapshot struct {
	Outcome   string `json:"outcome"`
	Task      string `json:"task"`
	PassCheck string `json:"pass_check"`
	Generated bool   `json:"generated,omitempty"`
	Source    string `json:"source,omitempty"`
	Variant   string `json:"variant,omitempty"`
}

// Completion records a finished path step. Completions are keyed by skill,
// not by step position, so they survive goal and profile changes.
type Completion struct {
	SkillID  int               `json:"skill_id"`
	Level    Level             `json:"level"`
	Evidence string            `json:"evidence"`
	Exercise *ExerciseSnapshot `json:"exercise,omitempty"`
	GoalID   string            `json:"goal_id"`
	// GoalTitle is the goal's title when the step was completed; a custom
	// goal can be replaced later, so its ID alone does not name it.
	GoalTitle string    `json:"goal_title,omitempty"`
	At        time.Time `json:"at"`
}

// Profile is everything the app stores about one learner.
type Profile struct {
	Name            string       `json:"name"`
	YearsExperience int          `json:"years_experience"`
	Skills          []SkillLevel `json:"skills"`
	GoalID          string       `json:"goal_id"`
	// Custom is the learner's own confirmed goal, selected when GoalID is
	// CustomGoalID. It is kept when switching to a preset, so the learner
	// can switch back.
	Custom *CustomGoal `json:"custom_goal,omitempty"`
	// ExtraTargets are skills the learner added to the gap on top of the goal.
	ExtraTargets []int `json:"extra_targets,omitempty"`
	// Excluded are skills the learner removed from the gap.
	Excluded  []int        `json:"excluded,omitempty"`
	Completed []Completion `json:"completed,omitempty"`
	// Checklists are saved mini-task ticks, one entry per skill, level and
	// exercise variant. They are kept when a milestone is finished, undone
	// or left by a goal switch; they never count as a completion.
	Checklists []ChecklistProgress `json:"checklists,omitempty"`
}

// Validation limits.
const (
	MaxNameLen     = 80
	MaxYears       = 60
	MaxEvidenceLen = 500
)

// ErrInvalid wraps every validation failure so callers can map it to 400.
var ErrInvalid = errors.New("invalid input")

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

// SetBasics validates and sets the name and years of experience.
func (p *Profile) SetBasics(name string, years int) error {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > MaxNameLen {
		return invalid("name must be 1-%d characters", MaxNameLen)
	}
	if years < 0 || years > MaxYears {
		return invalid("years of experience must be 0-%d", MaxYears)
	}
	p.Name, p.YearsExperience = name, years
	return nil
}

// SetSkill adds or updates a declared skill.
func (p *Profile) SetSkill(g *skills.Graph, id int, lvl Level) error {
	if _, ok := g.Skill(id); !ok {
		return invalid("unknown skill %d", id)
	}
	if !lvl.Valid() {
		return invalid("level must be beginner, intermediate or advanced")
	}
	for i := range p.Skills {
		if p.Skills[i].SkillID == id {
			p.Skills[i].Level = lvl
			return nil
		}
	}
	p.Skills = append(p.Skills, SkillLevel{SkillID: id, Level: lvl})
	return nil
}

// RemoveSkill removes a declared skill. Completions are kept.
func (p *Profile) RemoveSkill(id int) {
	p.Skills = slices.DeleteFunc(p.Skills, func(s SkillLevel) bool { return s.SkillID == id })
}

// SetGoal changes the goal to a catalog goal, or back to the saved custom
// goal. Completions are kept.
func (p *Profile) SetGoal(id string) error {
	_, ok := GoalByID(id)
	if id == CustomGoalID {
		ok = p.Custom != nil
	}
	if !ok {
		return invalid("unknown goal %q", id)
	}
	p.GoalID = id
	return nil
}

// AddTarget adds a skill to the gap analysis on top of the goal.
// It also clears any exclusion of that skill.
func (p *Profile) AddTarget(g *skills.Graph, id int) error {
	if _, ok := g.Skill(id); !ok {
		return invalid("unknown skill %d", id)
	}
	p.Excluded = slices.DeleteFunc(p.Excluded, func(x int) bool { return x == id })
	if !slices.Contains(p.ExtraTargets, id) {
		p.ExtraTargets = append(p.ExtraTargets, id)
	}
	return nil
}

// Exclude removes a skill from the gap analysis. If it was an extra target
// it is simply dropped; otherwise it is remembered as excluded.
func (p *Profile) Exclude(id int) {
	if slices.Contains(p.ExtraTargets, id) {
		p.ExtraTargets = slices.DeleteFunc(p.ExtraTargets, func(x int) bool { return x == id })
		return
	}
	if !slices.Contains(p.Excluded, id) {
		p.Excluded = append(p.Excluded, id)
	}
}

// Include reverses Exclude.
func (p *Profile) Include(id int) {
	p.Excluded = slices.DeleteFunc(p.Excluded, func(x int) bool { return x == id })
}

// DeclaredLevel is the level the learner declared for a skill.
func (p *Profile) DeclaredLevel(id int) Level {
	for _, s := range p.Skills {
		if s.SkillID == id {
			return s.Level
		}
	}
	return None
}

// EarnedLevel is the highest level reached by completing path steps.
func (p *Profile) EarnedLevel(id int) Level {
	best := None
	for _, c := range p.Completed {
		if c.SkillID == id && c.Level > best {
			best = c.Level
		}
	}
	return best
}

// EffectiveLevel combines declared and earned levels.
func (p *Profile) EffectiveLevel(id int) Level {
	return max(p.DeclaredLevel(id), p.EarnedLevel(id))
}
