package web

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"learnpath/internal/learning"
	"learnpath/internal/store"
)

// checklistView is the mini-task checklist of a milestone that can be
// worked on now. It is shown only inside that milestone's open exercise.
type checklistView struct {
	SkillID int
	// Level and Variant are what the form was rendered for; the server
	// refuses the form when they no longer match the saved plan.
	Level   learning.Level
	Variant string
	Items   []checkItem
	Done    int
	Total   int
}

type checkItem struct {
	ID, Text string
	Done     bool
}

// ChecklistOf returns the checklist a step shows, or nil when it shows
// none: the step is finished or locked, its exercise has no mini-tasks, or
// the learner uses a generated alternative (which has no checklist).
func (p page) ChecklistOf(step learning.Step) *checklistView {
	ex := p.ExerciseOf(step)
	if step.Status != learning.StepReady || ex.Generated || len(ex.MiniTasks) == 0 {
		return nil
	}
	ticked := map[string]bool{}
	for _, id := range p.State.Profile.Ticks(step.SkillID, step.To, ex.Variant) {
		ticked[id] = true
	}
	v := &checklistView{SkillID: step.SkillID, Level: step.To, Variant: ex.Variant, Total: len(ex.MiniTasks)}
	for _, t := range ex.MiniTasks {
		v.Items = append(v.Items, checkItem{ID: t.ID, Text: t.Text, Done: ticked[t.ID]})
		if ticked[t.ID] {
			v.Done++
		}
	}
	return v
}

// tickCount is a count of saved ticks on a checklist.
type tickCount struct{ Done, Total int }

// BuiltinTicks counts the saved ticks on a step's built-in checklist; Total
// is 0 when the built-in exercise has none. A card showing a generated
// alternative uses it to say those ticks are kept, not lost.
func (p page) BuiltinTicks(step learning.Step) tickCount {
	v := step.Exercise.ChecklistVariant()
	if v == "" {
		return tickCount{}
	}
	return tickCount{len(p.State.Profile.Ticks(step.SkillID, step.To, v)), len(step.Exercise.MiniTasks)}
}

// generatedVariant identifies an accepted alternative by its text, source
// and time, so a later alternative for the same step is a new variant.
func generatedVariant(a store.Alternative) string {
	h := sha256.New()
	for _, s := range []string{a.Outcome, a.Task, a.PassCheck, a.Source, a.At.UTC().Format("2006-01-02T15:04:05.999999999Z")} {
		fmt.Fprintf(h, "%d:%s;", len(s), s)
	}
	return "generated-" + hex.EncodeToString(h.Sum(nil))[:16]
}

// renderedFor refuses a milestone form whose hidden level or variant was
// rendered for a different step than the saved plan shows now. The page
// always sends both; a form without them (an older page or a script) is
// checked only by the rules in learning.
func renderedFor(r *http.Request, step learning.Step, ex exerciseView) error {
	if v := r.PostFormValue("variant"); v != "" && v != ex.Variant {
		return learning.ErrStalePage
	}
	if l := r.PostFormValue("level"); l != "" && l != strconv.Itoa(int(step.To)) {
		return learning.ErrStalePage
	}
	return nil
}

// saveTicks applies the posted checklist ("checklist" = the variant it was
// rendered for, "task" = the ticked IDs) to the step's built-in exercise.
func (s *Server) saveTicks(r *http.Request, st *store.State, step learning.Step, ex exerciseView) error {
	tasks := r.PostForm["task"]
	if len(tasks) > len(learning.MiniTaskIDs) {
		return fmt.Errorf("%w: too many mini-tasks", learning.ErrInvalid)
	}
	if ex.Generated {
		return learning.ErrStalePage // the page showed the built-in checklist; this step now uses an alternative
	}
	lvl, err := strconv.Atoi(r.PostFormValue("level"))
	if err != nil {
		return learning.ErrStalePage
	}
	return learning.SetMiniTasks(s.graph, &st.Profile, s.catalog, step.SkillID, learning.Level(lvl),
		r.PostFormValue("checklist"), tasks, s.now())
}

// handleChecklist saves which mini-tasks of a milestone are ticked, on an
// explicit "Save ticks" press. The form names the level and exercise
// variant it was rendered for, so a stale tab cannot tick another
// exercise. Ticks change no readiness, path or completion.
func (s *Server) handleChecklist(w http.ResponseWriter, r *http.Request) {
	o := &saveOpts{cause: "checklist saved", anchor: "current", extra: url.Values{"at": {"path"}},
		retry: func() url.Values { return url.Values{"open": {"roadmap"}} }}
	s.save(w, r, o, func(st *store.State) (string, error) {
		id, err := pathID(r)
		if err != nil {
			return "", err
		}
		_, path, err := s.plan(st.Profile)
		if err != nil {
			return "", err
		}
		step, ok := path.Step(id)
		if !ok {
			return "", fmt.Errorf("%w: %s is not in this roadmap", learning.ErrInvalid, s.graph.Name(id))
		}
		ex := shownExercise(*st, path.Goal, step)
		if err := renderedFor(r, step, ex); err != nil {
			return "", err
		}
		if err := s.saveTicks(r, st, step, ex); err != nil {
			return "", err
		}
		if next, ok := path.Next(); !ok || next.SkillID != id {
			// Saved from a milestone row: reopen it.
			o.anchor = "step-" + strconv.Itoa(id)
			o.extra.Set("open", o.anchor)
		}
		done := len(st.Profile.Ticks(id, step.To, ex.Variant))
		return fmt.Sprintf("Mini-tasks saved for %s: %d of %d done.", step.Name, done, len(ex.MiniTasks)), nil
	})
}
