package learning

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"learnpath/internal/skills"
)

// CustomGoalID is the goal ID used once the learner confirms a goal they
// described in their own words.
const CustomGoalID = "custom"

// Limits for a described goal.
const (
	MaxGoalTextLen   = 300 // characters of free text
	MaxCustomTargets = 8   // confirmed target skills
)

// CustomGoal is a goal the learner confirmed from their own description.
// Only the text and the confirmed targets are stored; titles are derived
// from the skill graph when the goal is shown.
type CustomGoal struct {
	Text    string   `json:"text"`
	Targets []Target `json:"targets"`
}

// Goal resolves the profile's goal: a catalog goal, or the confirmed custom
// goal. Custom targets that are no longer valid (for example after a manual
// edit of the state file) are skipped.
func (p Profile) Goal(g *skills.Graph) (Goal, bool) {
	if p.GoalID != CustomGoalID {
		return GoalByID(p.GoalID)
	}
	if p.Custom == nil {
		return Goal{}, false
	}
	var targets []Target
	var names []string
	for _, t := range p.Custom.Targets {
		if _, ok := g.Skill(t.SkillID); !ok || !t.Level.Valid() {
			continue
		}
		targets = append(targets, t)
		names = append(names, g.Name(t.SkillID))
	}
	if len(targets) == 0 {
		return Goal{}, false
	}
	short := joinNames(names)
	return Goal{
		ID:          CustomGoalID,
		Kind:        KindCustom,
		Title:       "Learn " + short,
		Short:       short,
		Description: "Your words: “" + p.Custom.Text + "”",
		Targets:     targets,
	}, true
}

// joinNames lists up to three names in plain English.
func joinNames(names []string) string {
	switch n := len(names); {
	case n == 1:
		return names[0]
	case n <= 3:
		return strings.Join(names[:n-1], ", ") + " and " + names[n-1]
	default:
		return strings.Join(names[:3], ", ") + fmt.Sprintf(" and %d more", n-3)
	}
}

// CleanGoalText validates free text describing a goal. Control characters
// become spaces (newlines are kept as sentence breaks), invalid UTF-8 is
// dropped, and the result must be 1-MaxGoalTextLen characters.
func CleanGoalText(s string) (string, error) {
	s = strings.ToValidUTF8(s, "")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.Map(func(r rune) rune {
		if r != '\n' && unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if s == "" || utf8.RuneCountInString(s) > MaxGoalTextLen {
		return "", invalid("describe your goal in 1-%d characters", MaxGoalTextLen)
	}
	return s, nil
}

// SetCustomGoal stores a confirmed custom goal and selects it. Every target
// must be a skill in the graph at a valid level. Duplicate skills are merged
// at the higher level. Completions are kept.
func (p *Profile) SetCustomGoal(g *skills.Graph, text string, targets []Target) error {
	text, err := CleanGoalText(text)
	if err != nil {
		return err
	}
	var merged []Target
	at := map[int]int{}
	for _, t := range targets {
		if _, ok := g.Skill(t.SkillID); !ok {
			return invalid("unknown skill %d", t.SkillID)
		}
		if !t.Level.Valid() {
			return invalid("level must be beginner, intermediate or advanced")
		}
		if i, ok := at[t.SkillID]; ok {
			merged[i].Level = max(merged[i].Level, t.Level)
			continue
		}
		at[t.SkillID] = len(merged)
		merged = append(merged, t)
	}
	if len(merged) == 0 {
		return invalid("pick at least one skill for your goal")
	}
	if len(merged) > MaxCustomTargets {
		return invalid("pick at most %d skills for one goal", MaxCustomTargets)
	}
	p.Custom = &CustomGoal{Text: text, Targets: merged}
	p.GoalID = CustomGoalID
	return nil
}
