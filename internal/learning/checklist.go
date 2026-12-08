package learning

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"learnpath/internal/skills"
)

// ChecklistFile is the expected file name of the mini-task checklists: the
// offline catalog (EnrichedFile) row for row, with one mini_tasks array
// added to each exercise and nothing else changed.
const ChecklistFile = "skills.checklists.json"

// MiniTaskIDs are the IDs every checklist has, in this order.
var MiniTaskIDs = []string{"setup", "build", "verify"}

// Bounds on one mini-task's text, in characters after trimming.
const (
	MinMiniTaskChars = 20
	MaxMiniTaskChars = 240
)

// ErrBadChecklists wraps every problem found in the checklist artifact.
var ErrBadChecklists = errors.New(ChecklistFile + " is not a valid checklist catalog")

// ErrStalePage rejects a form rendered for another exercise, level or
// checklist than the one the saved plan shows now, such as a tab left open
// across a goal switch or an exercise change. It changes nothing.
var ErrStalePage = fmt.Errorf("%w: that page showed a different exercise or level; nothing was changed. Reload and try again", ErrInvalid)

// MiniTask is one checkable part of an exercise.
type MiniTask struct {
	ID   string
	Text string
}

// ChecklistVariant identifies an exercise's checklist: a hash of the whole
// exercise text and its mini-tasks, so ticks saved for one version of an
// exercise never count for a changed one. It is "" when the exercise has no
// mini-tasks.
func (e Exercise) ChecklistVariant() string {
	if len(e.MiniTasks) == 0 {
		return ""
	}
	h := sha256.New()
	for _, s := range []string{e.Outcome, e.Task, e.PassCheck} {
		fmt.Fprintf(h, "%d:%s;", len(s), s)
	}
	for _, t := range e.MiniTasks {
		fmt.Fprintf(h, "%d:%s;%d:%s;", len(t.ID), t.ID, len(t.Text), t.Text)
	}
	return "builtin-" + hex.EncodeToString(h.Sum(nil))[:16]
}

// ChecklistProgress is the learner's ticks on one checklist. It belongs to
// one skill at one level and one exercise variant; a goal switch keeps it
// wherever the same skill, level and exercise come back.
type ChecklistProgress struct {
	SkillID int    `json:"skill_id"`
	Level   Level  `json:"level"`
	Variant string `json:"variant"`
	// Done lists the ticked mini-task IDs in checklist order.
	Done []string  `json:"done"`
	At   time.Time `json:"at"`
}

// Ticks returns the mini-task IDs ticked on a checklist.
func (p Profile) Ticks(skillID int, lvl Level, variant string) []string {
	if variant == "" {
		return nil
	}
	for _, c := range p.Checklists {
		if c.SkillID == skillID && c.Level == lvl && c.Variant == variant {
			return slices.Clone(c.Done)
		}
	}
	return nil
}

// SetMiniTasks saves exactly which mini-tasks of a step's built-in exercise
// are ticked. The step must be in the current path and not finished or
// locked, and lvl and variant must be what the page showed (otherwise
// ErrStalePage). Unticking is allowed until the milestone is finished.
// Saving the same ticks again changes nothing. Ticks never change the gap,
// the path or completion; CompleteStepWith reads them.
func SetMiniTasks(g *skills.Graph, p *Profile, cat *Catalog, skillID int, lvl Level, variant string, done []string, now time.Time) error {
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
	if lvl != step.To || variant == "" || variant != step.Exercise.ChecklistVariant() {
		return ErrStalePage
	}
	if len(done) > len(step.Exercise.MiniTasks) {
		return invalid("too many mini-tasks")
	}
	ticked := map[string]bool{}
	for _, id := range done {
		if !slices.ContainsFunc(step.Exercise.MiniTasks, func(t MiniTask) bool { return t.ID == id }) {
			return invalid("unknown mini-task")
		}
		ticked[id] = true
	}
	var ordered []string
	for _, t := range step.Exercise.MiniTasks {
		if ticked[t.ID] {
			ordered = append(ordered, t.ID)
		}
	}
	i := slices.IndexFunc(p.Checklists, func(c ChecklistProgress) bool {
		return c.SkillID == skillID && c.Level == lvl && c.Variant == variant
	})
	switch {
	case i >= 0 && slices.Equal(p.Checklists[i].Done, ordered):
		// Same ticks again: nothing to change.
	case i >= 0 && len(ordered) == 0:
		p.Checklists = slices.Delete(p.Checklists, i, i+1)
	case i >= 0:
		p.Checklists[i].Done, p.Checklists[i].At = ordered, now.UTC()
	case len(ordered) > 0:
		p.Checklists = append(p.Checklists, ChecklistProgress{SkillID: skillID, Level: lvl, Variant: variant, Done: ordered, At: now.UTC()})
	}
	return nil
}

// checklistNode is one entry of skills.checklists.json.
type checklistNode struct {
	ID       int                `json:"id"`
	Name     string             `json:"name"`
	ParentID *int               `json:"parent_id"`
	Exercise *checklistExercise `json:"exercise"`
}

type checklistExercise struct {
	Outcome   string         `json:"outcome"`
	Task      string         `json:"task"`
	PassCheck string         `json:"pass_check"`
	MiniTasks []miniTaskJSON `json:"mini_tasks"`
}

type miniTaskJSON struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// ParseChecklists checks the checklist artifact against the offline catalog
// it extends and returns that catalog with mini-tasks. The enriched file is
// validated first (ParseEnriched). Every checklist row must then repeat its
// enriched row exactly (ID, name, parent, outcome, task and pass check, in
// the same order) and add exactly the mini-tasks setup, build and verify,
// each with its own text of MinMiniTaskChars-MaxMiniTaskChars characters.
// A text that repeats another (ignoring case and punctuation) is rejected,
// as are unknown fields. Nothing is filled in for a missing row.
func ParseChecklists(graphJSON, enrichedJSON, checklistsJSON []byte) (*Catalog, error) {
	base, err := ParseEnriched(graphJSON, enrichedJSON)
	if err != nil {
		return nil, err
	}
	var prior []enrichedNode
	if err := decodeStrict(enrichedJSON, &prior); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadCatalog, err)
	}
	var nodes []checklistNode
	if err := decodeStrict(checklistsJSON, &nodes); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadChecklists, err)
	}
	if len(nodes) != len(prior) {
		return nil, fmt.Errorf("%w: %d entries, %s has %d", ErrBadChecklists, len(nodes), EnrichedFile, len(prior))
	}
	byID := make(map[int]Exercise, len(nodes))
	seen := map[string]string{} // normalised mini-task text → skill name
	for i, n := range nodes {
		was := prior[i]
		if n.ID != was.ID || n.Name != was.Name || !sameParent(n.ParentID, was.ParentID) {
			return nil, fmt.Errorf("%w: entry %d is %d %q, %s has %d %q with the same parent at that position",
				ErrBadChecklists, i, n.ID, n.Name, EnrichedFile, was.ID, was.Name)
		}
		if n.Exercise == nil {
			return nil, fmt.Errorf("%w: %q has no exercise", ErrBadChecklists, n.Name)
		}
		x := n.Exercise
		if x.Outcome != was.Exercise.Outcome || x.Task != was.Exercise.Task || x.PassCheck != was.Exercise.PassCheck {
			return nil, fmt.Errorf("%w: %q exercise differs from %s; only mini_tasks may be added", ErrBadChecklists, n.Name, EnrichedFile)
		}
		if len(x.MiniTasks) != len(MiniTaskIDs) {
			return nil, fmt.Errorf("%w: %q has %d mini-tasks, want %d (%s)", ErrBadChecklists, n.Name, len(x.MiniTasks), len(MiniTaskIDs), strings.Join(MiniTaskIDs, ", "))
		}
		tasks := make([]MiniTask, len(x.MiniTasks))
		for j, t := range x.MiniTasks {
			if t.ID != MiniTaskIDs[j] {
				return nil, fmt.Errorf("%w: %q mini-task %d is %q, want %q", ErrBadChecklists, n.Name, j+1, t.ID, MiniTaskIDs[j])
			}
			text := strings.TrimSpace(t.Text)
			if err := checkText(text, MaxMiniTaskChars); err != nil {
				return nil, fmt.Errorf("%w: %q mini-task %s %v", ErrBadChecklists, n.Name, t.ID, err)
			}
			if utf8.RuneCountInString(text) < MinMiniTaskChars {
				return nil, fmt.Errorf("%w: %q mini-task %s is shorter than %d characters", ErrBadChecklists, n.Name, t.ID, MinMiniTaskChars)
			}
			key := normaliseText(text)
			if other, dup := seen[key]; dup {
				return nil, fmt.Errorf("%w: %q mini-task %s repeats a mini-task of %q", ErrBadChecklists, n.Name, t.ID, other)
			}
			seen[key] = n.Name
			tasks[j] = MiniTask{ID: t.ID, Text: text}
		}
		e := base.byID[n.ID]
		e.MiniTasks = tasks
		byID[n.ID] = e
	}
	return &Catalog{byID: byID, source: SourceEnriched, checklists: len(byID)}, nil
}

// LoadCatalogs picks the catalog for the app from the embedded assets. The
// checklist artifact extends the offline catalog, so it needs that file
// beside it; when it is absent the offline catalog is used without
// checklists, and when both are absent the starter set (LoadCatalog). A
// present artifact must be valid: nothing falls back silently.
func LoadCatalogs(graphJSON, enrichedJSON []byte, hasEnriched bool, checklistsJSON []byte, hasChecklists bool) (*Catalog, error) {
	switch {
	case hasChecklists && !hasEnriched:
		return nil, fmt.Errorf("%w: it extends %s, which is missing", ErrBadChecklists, EnrichedFile)
	case hasChecklists:
		return ParseChecklists(graphJSON, enrichedJSON, checklistsJSON)
	}
	return LoadCatalog(graphJSON, enrichedJSON, hasEnriched)
}

// normaliseText folds case and collapses everything but letters, digits
// and underscores to single spaces, to catch a reworded duplicate.
func normaliseText(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '_'
	}), " ")
}
