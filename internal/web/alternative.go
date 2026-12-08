package web

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"learnpath/internal/adviser"
	"learnpath/internal/learning"
	"learnpath/internal/store"
)

// pendingAlt is a generated exercise the learner has seen but not accepted.
// It is keyed to the milestone it was generated for, so it can never be
// applied to another goal, skill or level.
type pendingAlt struct {
	Token   string
	Goal    learning.Goal
	SkillID int
	Level   learning.Level
	Text    adviser.ExerciseText
	Source  string
	// Diff says what the draft produces instead of the exercise it would
	// replace, derived from both texts; "" when the draft names no
	// deliverable of its own.
	Diff string
}

// altView is the generated-exercise state of the active milestone card.
type altView struct {
	// Name labels the generator; "" when none is configured, and then no
	// generate button is shown.
	Name string
	// Chosen is the accepted alternative shown in place of the built-in.
	Chosen *store.Alternative
	// Draft is a fresh, unaccepted alternative (GET ?alt=<token>).
	Draft *pendingAlt
	// Err is the fixed reason generation failed (GET ?alt_err=).
	Err string
	// Same is set when the draft was refused as a repeat of the exercise
	// the learner has (GET ?alt_same=1), not because generation failed.
	Same bool
}

// newToken returns a random, URL-safe draft token.
func newToken() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// activeStep plans p and returns the step skillID if it is the milestone
// that can be worked on now. Only that step offers alternatives.
func (s *Server) activeStep(p learning.Profile, skillID int) (learning.Analysis, learning.Path, learning.Step, error) {
	a, path, err := s.plan(p)
	if err != nil {
		return a, path, learning.Step{}, err
	}
	next, ok := path.Next()
	if !ok || next.SkillID != skillID {
		return a, path, learning.Step{}, fmt.Errorf("%w: %s is not the current milestone", learning.ErrInvalid, s.graph.Name(skillID))
	}
	return a, path, next, nil
}

// altRedirect sends the learner back to the current milestone card.
func altRedirect(w http.ResponseWriter, r *http.Request, q url.Values) {
	http.Redirect(w, r, "/?"+q.Encode()+"#current", http.StatusSeeOther)
}

// handleGenerate asks the configured generator for one alternative exercise
// for the active milestone, on an explicit button press only. It saves
// nothing: the draft is kept in memory and the redirect shows it beside the
// built-in exercise. A reload of that page shows the same draft and does
// not call the model again. Failures leave the built-in exercise in place.
func (s *Server) handleGenerate(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		altRedirect(w, r, url.Values{"err": {err.Error()}, "open": {"roadmap"}})
		return
	}
	if s.gen == nil {
		altRedirect(w, r, url.Values{"alt_err": {"No exercise generator is configured. See the README to enable local Ollama."}})
		return
	}
	if !s.liveBusy.TryLock() {
		altRedirect(w, r, url.Values{"alt_err": {"Another AI request is already running. Try again in a moment."}})
		return
	}
	defer s.liveBusy.Unlock()

	st, err := s.store.Load()
	if err != nil {
		s.log.Error("load state", "err", err)
		http.Error(w, "could not load saved state", http.StatusInternalServerError)
		return
	}
	a, path, step, err := s.activeStep(st.Profile, id)
	if err != nil {
		altRedirect(w, r, url.Values{"err": {err.Error()}, "open": {"roadmap"}})
		return
	}
	req := adviser.ExerciseRequest{
		Goal: path.Goal.Title, Skill: step.Name, From: step.From.String(), To: step.To.String(),
		Current: adviser.ExerciseText{Outcome: step.Exercise.Outcome, Task: step.Exercise.Task, PassCheck: step.Exercise.PassCheck},
	}
	// The title is short ("Learn Python"); the learner's confirmed words say
	// what for. Only that text goes, never their name or completion evidence.
	if path.Goal.Kind == learning.KindCustom && st.Profile.Custom != nil {
		req.GoalWords = st.Profile.Custom.Text
	}
	req.BuildsOn = page{Analysis: a}.BuildsOn(step.SkillID)
	for _, sl := range st.Profile.Skills {
		req.Known = append(req.Known, adviser.Known{Name: s.graph.Name(sl.SkillID), Level: sl.Level.String()})
	}
	// The draft must also differ from an alternative the learner already
	// uses here; "What's different" compares with the exercise shown now.
	shown := req.Current
	if c, ok := st.AlternativeFor(path.Goal, step.SkillID, step.To); ok {
		shown = adviser.ExerciseText{Outcome: c.Outcome, Task: c.Task, PassCheck: c.PassCheck, Deliverable: c.Deliverable}
		req.Avoid = []adviser.ExerciseText{shown}
	}
	text, err := adviser.Alternative(r.Context(), s.gen, req, s.liveLimits.Timeout)
	if err != nil {
		q := url.Values{"alt_err": {err.Error()}}
		if same := (*adviser.SameExerciseError)(nil); errors.As(err, &same) {
			// Not retried automatically: one press, one model call.
			q.Set("alt_same", "1")
			s.log.Info("generated exercise repeated the current one; not offered", "generator", s.genName, "skill", step.Name, "reason", same.Reason)
		} else {
			s.log.Warn("exercise generator failed; built-in exercise kept", "generator", s.genName, "skill", step.Name, "err", err)
		}
		altRedirect(w, r, q)
		return
	}
	token, err := newToken()
	if err != nil {
		http.Error(w, "could not create a draft", http.StatusInternalServerError)
		return
	}
	s.pendingMu.Lock()
	s.pending = &pendingAlt{Token: token, Goal: path.Goal, SkillID: step.SkillID, Level: step.To, Text: text, Source: s.genName,
		Diff: adviser.Difference(text, shown, req.SkillNames())}
	s.pendingMu.Unlock()
	s.log.Info("alternative exercise generated", "generator", s.genName, "skill", step.Name)
	altRedirect(w, r, url.Values{"alt": {token}})
}

// draft returns the pending draft for token if it still belongs to path's
// active milestone.
func (s *Server) draft(token string, path learning.Path, next *learning.Step) *pendingAlt {
	if token == "" || next == nil {
		return nil
	}
	s.pendingMu.Lock()
	defer s.pendingMu.Unlock()
	d := s.pending
	if d == nil || d.Token != token || d.Goal.ID != path.Goal.ID || d.Goal.Title != path.Goal.Title ||
		d.SkillID != next.SkillID || d.Level != next.To {
		return nil
	}
	cp := *d
	return &cp
}

// handleUseAlternative saves the pending draft as this milestone's exercise
// for the current goal and level. The form carries only the draft token, so
// the saved text is exactly what was generated and shown.
func (s *Server) handleUseAlternative(w http.ResponseWriter, r *http.Request) {
	o := &saveOpts{cause: "exercise chosen", anchor: "current",
		retry: func() url.Values { return url.Values{"open": {"roadmap"}} }}
	s.save(w, r, o, func(st *store.State) (string, error) {
		id, err := pathID(r)
		if err != nil {
			return "", err
		}
		_, path, step, err := s.activeStep(st.Profile, id)
		if err != nil {
			return "", err
		}
		d := s.draft(r.PostFormValue("token"), path, &step)
		if d == nil {
			return "", fmt.Errorf("%w: that generated exercise has expired; generate another or keep the built-in one", learning.ErrInvalid)
		}
		st.SetAlternative(path.Goal, store.Alternative{
			SkillID: d.SkillID, Level: d.Level, Outcome: d.Text.Outcome, Task: d.Text.Task,
			PassCheck: d.Text.PassCheck, Deliverable: d.Text.Deliverable, Source: d.Source, At: s.now().UTC(),
		})
		s.pendingMu.Lock()
		if s.pending != nil && s.pending.Token == d.Token {
			s.pending = nil
		}
		s.pendingMu.Unlock()
		o.extra = url.Values{"at": {"path"}}
		return "Using the generated exercise for this milestone. The built-in one is a click away.", nil
	})
}

// errStaleReset rejects a reset form rendered for a different goal, skill
// or level than the one saved now, such as a tab left open across a goal
// switch.
var errStaleReset = fmt.Errorf("%w: that page was for a different goal or level; nothing was changed", learning.ErrInvalid)

// handleResetAlternative goes back to the built-in exercise for this
// milestone. The form carries the goal ID, goal title and level it was
// rendered for; it only clears the alternative when they match the saved
// plan now, so a stale tab cannot clear another goal's choice.
func (s *Server) handleResetAlternative(w http.ResponseWriter, r *http.Request) {
	o := &saveOpts{cause: "exercise reset", anchor: "current", extra: url.Values{"at": {"path"}},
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
		lvl, err := strconv.Atoi(r.PostFormValue("level"))
		if err != nil || r.PostFormValue("goal_id") != path.Goal.ID ||
			r.PostFormValue("goal_title") != path.Goal.Title || learning.Level(lvl) != step.To {
			return "", errStaleReset
		}
		if _, ok := st.AlternativeFor(path.Goal, id, step.To); !ok {
			return "", fmt.Errorf("%w: %s already uses the built-in exercise", learning.ErrInvalid, step.Name)
		}
		st.ClearAlternative(path.Goal, id, step.To)
		return "Back to the built-in exercise for " + step.Name + ".", nil
	})
}

// exerciseView is what a milestone shows: the built-in exercise, or the
// accepted generated alternative for this goal and level.
type exerciseView struct {
	learning.Exercise
	// Generated is set when the text is an accepted alternative; Source
	// names its generator.
	Generated bool
	Source    string
	// Variant identifies the exercise shown, so a form rendered for one
	// exercise cannot finish or tick another (see renderedFor).
	Variant string
}

// ExerciseOf returns the exercise a step shows on this page.
func (p page) ExerciseOf(step learning.Step) exerciseView {
	if step.Status == learning.StepDone {
		return completionExercise(step.Completion)
	}
	return shownExercise(p.State, p.Path.Goal, step)
}

// shownExercise returns the exercise a step shows for goal: the accepted
// generated alternative for this goal and level, or the built-in exercise.
// An alternative carries no mini-tasks, so it never shows or inherits the
// built-in checklist's ticks.
func shownExercise(st store.State, goal learning.Goal, step learning.Step) exerciseView {
	if a, ok := st.AlternativeFor(goal, step.SkillID, step.To); ok {
		return exerciseView{
			Exercise:  learning.Exercise{Outcome: a.Outcome, Task: a.Task, PassCheck: a.PassCheck},
			Generated: true, Source: a.Source, Variant: generatedVariant(a),
		}
	}
	v := step.Exercise.ChecklistVariant()
	if v == "" {
		v = "builtin"
	}
	return exerciseView{Exercise: step.Exercise, Variant: v}
}

// altFor builds the card's generated-exercise state from the query.
func (s *Server) altFor(q url.Values, st store.State, path learning.Path, next *learning.Step) altView {
	v := altView{Name: s.genName, Err: q.Get("alt_err"), Same: q.Get("alt_same") == "1"}
	if s.gen == nil {
		v.Name = ""
	}
	if next == nil {
		return v
	}
	if a, ok := st.AlternativeFor(path.Goal, next.SkillID, next.To); ok {
		v.Chosen = &a
	}
	v.Draft = s.draft(q.Get("alt"), path, next)
	return v
}

// completionExercise never reconstructs historical context from current choices.
func completionExercise(c *learning.Completion) exerciseView {
	if c == nil || c.Exercise == nil || c.Exercise.Outcome == "" || c.Exercise.Task == "" || c.Exercise.PassCheck == "" {
		return exerciseView{Exercise: learning.Exercise{Outcome: "Exercise not saved", Task: "Exercise details were not saved for this completion.", PassCheck: "Evidence check was not saved for this completion."}}
	}
	x := c.Exercise
	return exerciseView{Exercise: learning.Exercise{Outcome: x.Outcome, Task: x.Task, PassCheck: x.PassCheck}, Generated: x.Generated, Source: x.Source, Variant: x.Variant}
}
