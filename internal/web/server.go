// Package web serves the single-page HTML interface. Every action is a
// plain HTML form that posts and redirects back to the page.
package web

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"learnpath/internal/adviser"
	"learnpath/internal/learning"
	"learnpath/internal/skills"
	"learnpath/internal/store"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

// aiMode is one choice in the AI panel. Every mode is labelled honestly:
// none of them calls a real model.
type aiMode struct {
	Key      string
	Label    string
	Provider adviser.Provider
}

func aiModes(limits adviser.Limits) []aiMode {
	return []aiMode{
		{store.AIOff, "Off: graph-only plan", adviser.Provider{Name: "none"}},
		{store.AIFixture, "Demo adviser (simulated fixture text, no model called)",
			adviser.Provider{Name: "demo fixture adviser", Simulated: true, Adviser: adviser.Fixture{}}},
		{store.AIOutage, "Simulate AI service failure (503)",
			adviser.Provider{Name: "simulated outage", Simulated: true, Adviser: adviser.Outage{}}},
		{store.AITimeout, "Simulate AI timeout (answers after the " + limits.Timeout.String() + " limit)",
			adviser.Provider{Name: "simulated slow adviser", Simulated: true, Adviser: adviser.Fixture{Delay: 2 * limits.Timeout}}},
	}
}

// Server is the HTTP handler for the app.
type Server struct {
	graph  *skills.Graph
	store  *store.Store
	limits adviser.Limits
	modes  []aiMode
	tmpl   *template.Template
	now    func() time.Time
	log    *slog.Logger
	mux    *http.ServeMux

	// live is the opt-in real adviser. It is consulted only by an explicit
	// POST /ai/live, never on page loads or other form posts.
	live       *adviser.Provider
	liveLimits adviser.Limits
	liveBusy   sync.Mutex // one live request at a time

	// catalog supplies every step's built-in exercise.
	catalog *learning.Catalog
	// gen drafts alternative exercises, only on an explicit POST to
	// /steps/{id}/alternative. genName labels its output.
	gen     adviser.ExerciseWriter
	genName string
	// pending is the latest unaccepted draft. It lives in memory only, so
	// accepting posts a token and never model text from the browser.
	pendingMu sync.Mutex
	pending   *pendingAlt
}

// Option configures a Server.
type Option func(*Server)

// WithLimits overrides the adviser limits (used by tests).
func WithLimits(l adviser.Limits) Option { return func(s *Server) { s.limits = l } }

// WithClock overrides the clock (used by tests).
func WithClock(now func() time.Time) Option { return func(s *Server) { s.now = now } }

// WithLogger sets the logger.
func WithLogger(l *slog.Logger) Option { return func(s *Server) { s.log = l } }

// WithCatalog sets the exercise catalog. Without it the server uses the
// hand-written starter set.
func WithCatalog(c *learning.Catalog) Option { return func(s *Server) { s.catalog = c } }

// WithExerciseWriter enables "Generate another exercise" on the active
// milestone. name labels the generated text, for example
// "local Ollama (qwen3:4b)". It uses the live limits' timeout.
func WithExerciseWriter(name string, w adviser.ExerciseWriter) Option {
	return func(s *Server) { s.gen, s.genName = w, name }
}

// LiveLimits bound a live adviser call. The timeout stays well inside the
// HTTP server's WriteTimeout.
var LiveLimits = adviser.Limits{
	Timeout:         8 * time.Second,
	MaxSteps:        adviser.DefaultLimits.MaxSteps,
	MaxTipChars:     adviser.DefaultLimits.MaxTipChars,
	MaxSummaryChars: adviser.DefaultLimits.MaxSummaryChars,
}

// WithLiveAdviser enables the "Get live tips" button for a real provider.
// Without this option no live adviser exists and nothing leaves the machine.
func WithLiveAdviser(p adviser.Provider, lim adviser.Limits) Option {
	return func(s *Server) {
		p.Simulated = false
		s.live, s.liveLimits = &p, lim
	}
}

// New builds the server and parses its templates.
func New(g *skills.Graph, st *store.Store, opts ...Option) (*Server, error) {
	s := &Server{
		graph:      g,
		store:      st,
		limits:     adviser.DefaultLimits,
		liveLimits: LiveLimits,
		now:        time.Now,
		log:        slog.Default(),
		mux:        http.NewServeMux(),
		catalog:    learning.StarterCatalog(),
	}
	for _, o := range opts {
		o(s)
	}
	if s.catalog == nil {
		s.catalog = learning.StarterCatalog()
	}
	s.modes = aiModes(s.limits)

	tmpl, err := template.New("").Funcs(template.FuncMap{
		"skillName":  g.Name,
		"plural":     plural,
		"levelLabel": levelLabel,
	}).ParseFS(templateFS, "templates/*.html")
	if err != nil {
		return nil, err
	}
	s.tmpl = tmpl

	static, err := fs.Sub(staticFS, "static")
	if err != nil {
		return nil, err
	}
	s.mux.Handle("GET /static/", http.StripPrefix("/static/", http.FileServerFS(static)))
	s.mux.HandleFunc("GET /{$}", s.handleIndex)
	s.mux.HandleFunc("GET /record.md", s.handleExport)
	s.mux.HandleFunc("POST /profile", s.handleProfile)
	s.mux.HandleFunc("POST /start", s.handleStart)
	s.mux.HandleFunc("POST /start/suggest", s.handleSuggest)
	s.mux.HandleFunc("POST /skills", s.handleSetSkill)
	s.mux.HandleFunc("POST /skills/{id}/remove", s.handleRemoveSkill)
	s.mux.HandleFunc("POST /skills/edit", s.handleEditSkills)
	s.mux.HandleFunc("POST /goal", s.handleGoal)
	s.mux.HandleFunc("POST /goal/custom", s.handleCustomGoal)
	s.mux.HandleFunc("POST /targets", s.handleAddTarget)
	s.mux.HandleFunc("POST /targets/{id}/exclude", s.handleExclude)
	s.mux.HandleFunc("POST /targets/{id}/include", s.handleInclude)
	s.mux.Handle("POST /steps/{id}/complete", sameOriginForm(http.HandlerFunc(s.handleComplete)))
	s.mux.Handle("POST /steps/{id}/checklist", sameOriginForm(http.HandlerFunc(s.handleChecklist)))
	s.mux.HandleFunc("POST /steps/{id}/undo", s.handleUndo)
	s.mux.Handle("POST /steps/{id}/alternative", sameOrigin(http.HandlerFunc(s.handleGenerate)))
	s.mux.Handle("POST /steps/{id}/alternative/use", sameOrigin(http.HandlerFunc(s.handleUseAlternative)))
	s.mux.Handle("POST /steps/{id}/alternative/reset", sameOrigin(http.HandlerFunc(s.handleResetAlternative)))
	s.mux.HandleFunc("POST /ai", s.handleAIMode)
	s.mux.Handle("POST /ai/live", sameOrigin(http.HandlerFunc(s.handleLive)))
	s.mux.HandleFunc("POST /reset", s.handleReset)
	s.mux.HandleFunc("POST /sample/keep", s.handleSampleKeep)
	s.mux.HandleFunc("POST /sample/own", s.handleSampleOwn)
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

// plan runs the deterministic planner with the server's exercise catalog.
func (s *Server) plan(p learning.Profile) (learning.Analysis, learning.Path, error) {
	return learning.PlanWith(s.graph, p, s.catalog)
}

// change applies fn to the stored state and records how the path changed.
// Validation errors are shown on the page; other errors are 500s.
func (s *Server) change(w http.ResponseWriter, r *http.Request, cause string, fn func(*store.State) (string, error)) {
	s.save(w, r, &saveOpts{cause: cause}, fn)
}

// changeIn is change for an edit made inside a page section: the redirect
// asks the page to open that section and scrolls back to it.
func (s *Server) changeIn(w http.ResponseWriter, r *http.Request, section, cause string, fn func(*store.State) (string, error)) {
	s.save(w, r, &saveOpts{section: section, cause: cause}, fn)
}

// update is change with a retry query for validation errors, so the page
// can show the form again with what was entered.
func (s *Server) update(w http.ResponseWriter, r *http.Request, section string, retry func() url.Values, cause string, fn func(*store.State) (string, error)) {
	s.save(w, r, &saveOpts{section: section, retry: retry, cause: cause}, fn)
}

// saveOpts shapes the redirect after a change.
type saveOpts struct {
	cause string
	// section is opened (?open=) and scrolled to (#) after the change.
	section string
	// retry adds query values after a validation error. An "open" value
	// reopens that section; otherwise the custom-goal confirmation (or the
	// skills editor, when it sets "edit") reopens.
	retry func() url.Values
	// extra is added to the query after a successful change; fn may fill
	// it, for example with an undo target. anchor overrides the scroll
	// target on success.
	extra  url.Values
	anchor string
	// keptErr is a validation error fn found after making a change worth
	// keeping: the change is saved and the page reports keptErr like any
	// other validation error. Finishing a milestone uses it to keep the
	// mini-task ticks it was sent when finishing itself is refused.
	keptErr error
}

// save applies fn and redirects back to the page.
func (s *Server) save(w http.ResponseWriter, r *http.Request, o *saveOpts, fn func(*store.State) (string, error)) {
	cause, section, retry := o.cause, o.section, o.retry
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "form too large or malformed", http.StatusBadRequest)
		return
	}
	var msg string
	err := s.store.Update(func(st *store.State) error {
		_, before, beforeErr := s.plan(st.Profile)
		m, err := fn(st)
		if err != nil {
			return err
		}
		msg = m
		if cause == causeGoal {
			// A goal switch is shown directly in the roadmap (carried-over
			// milestones stay done), not as a separate "What changed" card.
			st.LastReplan = nil
			return nil
		}
		_, after, afterErr := s.plan(st.Profile)
		if beforeErr == nil && afterErr == nil {
			if rp := learning.Diff(cause, before, after); rp.Changed() {
				st.LastReplan = &rp
			}
		}
		return nil
	})
	if err == nil && o.keptErr != nil {
		err = o.keptErr
	}
	q := url.Values{}
	anchor := section
	switch {
	case errors.Is(err, learning.ErrInvalid):
		q.Set("err", err.Error())
		if retry != nil {
			for k, v := range retry() {
				q[k] = v
			}
			switch {
			case q.Has("open"):
				section = q.Get("open")
			case !q.Has("edit"): // the skills editor reopens itself
				section = "confirm"
			}
			anchor = section
		}
	case err != nil:
		s.log.Error("update state", "err", err)
		http.Error(w, "could not save your change", http.StatusInternalServerError)
		return
	default:
		if msg != "" {
			q.Set("msg", msg)
		}
		for k, v := range o.extra {
			q[k] = v
		}
		if o.anchor != "" {
			anchor = o.anchor
		}
	}
	if section != "" {
		q.Set("open", section)
	}
	target := "/"
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	if anchor != "" {
		target += "#" + anchor
	}
	http.Redirect(w, r, target, http.StatusSeeOther)
}

const (
	// causeGoal marks a goal switch, preset or custom.
	causeGoal = "goal changed"
	// maxFormBytes bounds every form post; the largest form is the custom
	// goal confirmation.
	maxFormBytes = 64 << 10
	// maxFormSkills bounds the skill fields read from one confirmation.
	maxFormSkills = 2 * learning.MaxCandidates
)

func pathID(r *http.Request) (int, error) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil {
		return 0, fmt.Errorf("%w: bad skill id", learning.ErrInvalid)
	}
	return id, nil
}

func formInt(r *http.Request, key string) (int, error) {
	v, err := strconv.Atoi(r.FormValue(key))
	if err != nil {
		return 0, fmt.Errorf("%w: %s must be a number", learning.ErrInvalid, key)
	}
	return v, nil
}

func (s *Server) handleProfile(w http.ResponseWriter, r *http.Request) {
	s.change(w, r, "profile updated", func(st *store.State) (string, error) {
		years, err := formInt(r, "years")
		if err != nil {
			return "", err
		}
		return "Profile saved.", st.Profile.SetBasics(r.FormValue("name"), years)
	})
}

func (s *Server) handleSetSkill(w http.ResponseWriter, r *http.Request) {
	s.change(w, r, "skills changed", func(st *store.State) (string, error) {
		id, err := formInt(r, "skill_id")
		if err != nil {
			return "", err
		}
		lvl, err := formInt(r, "level")
		if err != nil {
			return "", err
		}
		if err := st.Profile.SetSkill(s.graph, id, learning.Level(lvl)); err != nil {
			return "", err
		}
		return "Saved " + s.graph.Name(id) + " at " + learning.Level(lvl).String() + " level.", nil
	})
}

func (s *Server) handleRemoveSkill(w http.ResponseWriter, r *http.Request) {
	s.change(w, r, "skills changed", func(st *store.State) (string, error) {
		id, err := pathID(r)
		if err != nil {
			return "", err
		}
		st.Profile.RemoveSkill(id)
		return "Removed " + s.graph.Name(id) + " from your skills. Completed steps are kept.", nil
	})
}

// handleEditSkills saves the skills dialog in one change. Each "row" is a
// skill shown in the dialog: checked rows ("known") are saved at their
// "level_<id>", unchecked rows are removed. Declared skills not shown are
// left alone, as are completions. An optional "add_id"/"add_level" pair
// adds another skill. Any invalid field rejects the whole save.
func (s *Server) handleEditSkills(w http.ResponseWriter, r *http.Request) {
	retry := func() url.Values { return url.Values{"edit": {"skills"}} }
	s.update(w, r, "", retry, "skills changed", func(st *store.State) (string, error) {
		if err := s.applySkillRows(r, &st.Profile); err != nil {
			return "", err
		}
		if r.PostFormValue("add_id") != "" {
			id, err := formInt(r, "add_id")
			if err != nil {
				return "", err
			}
			if err := s.setSkillFrom(r, &st.Profile, id, "add_level"); err != nil {
				return "", err
			}
		}
		return "Skills saved. Your path is updated.", nil
	})
}

// applySkillRows saves the skill rows a form showed: each "row" is a skill
// ID; ticked rows ("known") are saved at "level_<id>", unticked rows are
// removed. Declared skills the form did not show are left alone, and
// completions are never touched.
func (s *Server) applySkillRows(r *http.Request, p *learning.Profile) error {
	rows := r.PostForm["row"]
	if len(rows) > len(s.graph.All()) {
		return fmt.Errorf("%w: too many skills", learning.ErrInvalid)
	}
	known := map[string]bool{}
	for _, id := range r.PostForm["known"] {
		known[id] = true
	}
	for _, raw := range rows {
		id, err := strconv.Atoi(raw)
		if err != nil {
			return fmt.Errorf("%w: bad skill id", learning.ErrInvalid)
		}
		if !known[raw] {
			p.RemoveSkill(id)
			continue
		}
		if err := s.setSkillFrom(r, p, id, "level_"+raw); err != nil {
			return err
		}
	}
	return nil
}

// setSkillFrom declares a skill at the level in the form field lvlKey; an
// empty field ("Not added") means intermediate.
func (s *Server) setSkillFrom(r *http.Request, p *learning.Profile, id int, lvlKey string) error {
	if r.PostFormValue(lvlKey) == "" {
		return p.SetSkill(s.graph, id, learning.Intermediate)
	}
	lvl, err := formInt(r, lvlKey)
	if err != nil {
		return err
	}
	return p.SetSkill(s.graph, id, learning.Level(lvl))
}

// handleStart saves the Starting point menu in one change: name, years and
// the goal's skill rows. Skills outside the goal stay as they were. A
// validation error rejects the whole save and reopens the menu.
func (s *Server) handleStart(w http.ResponseWriter, r *http.Request) {
	o := &saveOpts{cause: "profile updated", retry: func() url.Values { return url.Values{"open": {"start"}} }}
	s.save(w, r, o, func(st *store.State) (string, error) {
		aBefore, before, beforeErr := s.plan(st.Profile)
		years, err := formInt(r, "years")
		if err != nil {
			return "", err
		}
		if err := st.Profile.SetBasics(r.PostFormValue("name"), years); err != nil {
			return "", err
		}
		if err := s.applySkillRows(r, &st.Profile); err != nil {
			return "", err
		}
		aAfter, after, afterErr := s.plan(st.Profile)
		if beforeErr != nil || afterErr != nil {
			return "Profile saved.", nil
		}
		return profileMessage(aBefore, aAfter, before, after), nil
	})
}

// readyOf counts the goal requirements met, out of those not removed.
func readyOf(a learning.Analysis) (ready, total int) {
	for _, r := range a.Requirements {
		switch r.Status {
		case learning.StatusMet:
			ready++
			total++
		case learning.StatusMissing:
			total++
		}
	}
	return ready, total
}

// profileMessage says how a profile edit changed readiness and the roadmap.
func profileMessage(aBefore, aAfter learning.Analysis, before, after learning.Path) string {
	readiness := ""
	was, _ := readyOf(aBefore)
	if now, total := readyOf(aAfter); now != was {
		readiness = fmt.Sprintf("Readiness went from %d to %d of %d skills. ", was, now, total)
	}
	added, removed := 0, 0
	for _, st := range after.Steps {
		if _, ok := before.Step(st.SkillID); !ok {
			added++
		}
	}
	for _, st := range before.Steps {
		if _, ok := after.Step(st.SkillID); !ok {
			removed++
		}
	}
	var parts []string
	if added > 0 {
		parts = append(parts, plural(added, "milestone")+" added")
	}
	if removed > 0 {
		parts = append(parts, plural(removed, "milestone")+" no longer needed")
	}
	if len(parts) == 0 {
		return "Profile saved. " + readiness + "Your roadmap stays the same."
	}
	return "Profile saved. " + readiness + strings.Join(parts, ", ") + "."
}

// plural formats a count with a noun: "1 milestone", "2 milestones".
func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}

func (s *Server) handleGoal(w http.ResponseWriter, r *http.Request) {
	o := &saveOpts{cause: causeGoal}
	s.save(w, r, o, func(st *store.State) (string, error) {
		prev := st.Profile
		if err := st.Profile.SetGoal(r.FormValue("goal_id")); err != nil {
			return "", err
		}
		// SetGoal keeps the saved custom goal, so any previous goal can
		// be restored.
		return s.goalMessage(prev, st.Profile, true, o), nil
	})
}

// handleCustomGoal saves a goal the learner confirmed after describing it.
// Every skill ID and level is checked here and again by SetCustomGoal; the
// proposal shown before this step changed nothing.
func (s *Server) handleCustomGoal(w http.ResponseWriter, r *http.Request) {
	retry := func() url.Values {
		text := r.PostFormValue("text")
		if limit := 4 * learning.MaxGoalTextLen; len(text) > limit {
			text = text[:limit] // still too long, so the page reports it
		}
		return url.Values{"describe": {text}}
	}
	o := &saveOpts{cause: causeGoal, retry: retry}
	s.save(w, r, o, func(st *store.State) (string, error) {
		prev := st.Profile
		targets, err := confirmedTargets(r.PostForm)
		if err != nil {
			return "", err
		}
		if err := st.Profile.SetCustomGoal(s.graph, r.PostFormValue("text"), targets); err != nil {
			return "", err
		}
		// A new custom goal replaces the saved one, so only a preset can
		// be restored.
		return s.goalMessage(prev, st.Profile, prev.GoalID != learning.CustomGoalID, o), nil
	})
}

// confirmedTargets reads the confirmation form: checked candidates
// ("skill" with a matching "level_<id>") and optional picks from the full
// skill list ("add_skill" paired by position with "add_level"). The same
// fields arrive as a POST to save, or as a GET query to preview the path.
func confirmedTargets(form url.Values) ([]learning.Target, error) {
	checked, adds, addLevels := form["skill"], form["add_skill"], form["add_level"]
	if len(checked) > maxFormSkills || len(adds) > maxFormSkills || len(addLevels) > maxFormSkills {
		return nil, fmt.Errorf("%w: too many skills in one goal", learning.ErrInvalid)
	}
	var out []learning.Target
	for _, v := range checked {
		id, err := strconv.Atoi(v)
		if err != nil {
			return nil, fmt.Errorf("%w: bad skill id", learning.ErrInvalid)
		}
		key := "level_" + strconv.Itoa(id)
		lvl, err := strconv.Atoi(form.Get(key))
		if err != nil {
			return nil, fmt.Errorf("%w: %s must be a number", learning.ErrInvalid, key)
		}
		out = append(out, learning.Target{SkillID: id, Level: learning.Level(lvl)})
	}
	for i, v := range adds {
		if v == "" {
			continue // an unused "add a skill" row
		}
		id, err := strconv.Atoi(v)
		if err != nil {
			return nil, fmt.Errorf("%w: bad skill id", learning.ErrInvalid)
		}
		if i >= len(addLevels) {
			return nil, fmt.Errorf("%w: level missing for an added skill", learning.ErrInvalid)
		}
		lvl, err := strconv.Atoi(addLevels[i])
		if err != nil {
			return nil, fmt.Errorf("%w: level must be a number", learning.ErrInvalid)
		}
		out = append(out, learning.Target{SkillID: id, Level: learning.Level(lvl)})
	}
	return out, nil
}

// goalMessage confirms a goal switch and says how much finished work
// carried over and how much stays in the record only; the roadmap itself
// shows which milestones. It offers Undo when the previous goal can be
// restored, and a record link when some work is parked.
func (s *Server) goalMessage(prev, p learning.Profile, undoable bool, o *saveOpts) string {
	_, before, beforeErr := s.plan(prev)
	_, path, err := s.plan(p)
	if err != nil {
		return "Goal changed."
	}
	o.extra = url.Values{}
	if undoable && prev.GoalID != "" && prev.GoalID != p.GoalID {
		o.extra.Set("undo_goal", prev.GoalID)
	}
	if beforeErr == nil && samePath(before, path) {
		return "Goal updated. It uses the same roadmap, so nothing was reset."
	}
	kept := path.Done()
	parked := map[int]bool{}
	for _, c := range p.Completed {
		if st, ok := path.Step(c.SkillID); !ok || st.Status != learning.StepDone {
			parked[c.SkillID] = true
		}
	}
	msg := "New roadmap ready. " + plural(kept, "finished milestone") + " carried over"
	switch n := len(parked); n {
	case 0:
	case 1:
		msg += ", 1 more stays in your record"
	default:
		msg += fmt.Sprintf(", %d more stay in your record", n)
	}
	if len(parked) > 0 {
		o.extra.Set("record", "1")
	}
	return msg + "."
}

func (s *Server) handleAddTarget(w http.ResponseWriter, r *http.Request) {
	s.changeIn(w, r, "gap", "skill added to the gap", func(st *store.State) (string, error) {
		id, err := formInt(r, "skill_id")
		if err != nil {
			return "", err
		}
		return "Added " + s.graph.Name(id) + " to the gap.", st.Profile.AddTarget(s.graph, id)
	})
}

func (s *Server) handleExclude(w http.ResponseWriter, r *http.Request) {
	s.changeIn(w, r, "gap", "skill removed from the gap", func(st *store.State) (string, error) {
		id, err := pathID(r)
		if err != nil {
			return "", err
		}
		st.Profile.Exclude(id)
		return "Removed " + s.graph.Name(id) + " from the gap.", nil
	})
}

func (s *Server) handleInclude(w http.ResponseWriter, r *http.Request) {
	s.changeIn(w, r, "gap", "skill restored to the gap", func(st *store.State) (string, error) {
		id, err := pathID(r)
		if err != nil {
			return "", err
		}
		st.Profile.Include(id)
		return "Restored " + s.graph.Name(id) + " to the gap.", nil
	})
}

// handleComplete records a finished milestone after its pass check. The
// notice sits on the roadmap with an Undo; errors reopen the roadmap.
//
// The form names the level and exercise it was rendered for; a stale tab
// is refused without changes. When it carries the milestone's checklist,
// the ticks are saved first, and kept even if finishing is then refused
// (for example with 2 of 3 ticked or no evidence).
func (s *Server) handleComplete(w http.ResponseWriter, r *http.Request) {
	o := &saveOpts{cause: "step completed", anchor: "roadmap",
		retry: func() url.Values { return url.Values{"open": {"roadmap"}} }}
	s.save(w, r, o, func(st *store.State) (string, error) {
		id, err := pathID(r)
		if err != nil {
			return "", err
		}
		f := learning.Finish{Evidence: r.FormValue("evidence"), Confirmed: r.FormValue("confirm") == "yes"}
		ticked := false
		if _, path, err := s.plan(st.Profile); err == nil {
			if step, ok := path.Step(id); ok {
				ex := shownExercise(*st, path.Goal, step)
				if err := renderedFor(r, step, ex); err != nil {
					return "", err
				}
				f.Generated = ex.Generated
				if ex.Generated {
					f.Exercise = &learning.ExerciseSnapshot{Outcome: ex.Outcome, Task: ex.Task, PassCheck: ex.PassCheck, Generated: true, Source: ex.Source, Variant: ex.Variant}
				}
				if r.PostFormValue("checklist") != "" {
					if err := s.saveTicks(r, st, step, ex); err != nil {
						return "", err
					}
					ticked = true
				}
			}
		}
		if err := learning.CompleteStepWith(s.graph, &st.Profile, s.catalog, id, f, s.now()); err != nil {
			if ticked && errors.Is(err, learning.ErrInvalid) {
				o.keptErr = err
				return "", nil
			}
			return "", err
		}
		o.extra = url.Values{"at": {"path"}, "undo_step": {strconv.Itoa(id)}}
		a, path, err := s.plan(st.Profile)
		if err == nil && path.Complete() {
			return "Milestone finished. Every milestone for this goal is done.", nil
		}
		ready, total := readyOf(a)
		for _, req := range a.Requirements {
			if req.SkillID == id && req.Status == learning.StatusMet {
				return fmt.Sprintf("Milestone finished. %s now meets this goal: %d of %d skills ready.", req.Name, ready, total), nil
			}
		}
		return "Milestone finished and saved to your record.", nil
	})
}

func (s *Server) handleUndo(w http.ResponseWriter, r *http.Request) {
	o := &saveOpts{cause: "completion undone", anchor: "roadmap", extra: url.Values{"at": {"path"}}}
	s.save(w, r, o, func(st *store.State) (string, error) {
		id, err := pathID(r)
		if err != nil {
			return "", err
		}
		learning.UndoStep(&st.Profile, id)
		return "Marked " + s.graph.Name(id) + " as not done.", nil
	})
}

// handleAIMode stores the simulated adviser mode. With tip=1 (the current
// milestone's "Get a tip" while tips are off) the redirect shows the tip.
func (s *Server) handleAIMode(w http.ResponseWriter, r *http.Request) {
	o := &saveOpts{}
	s.save(w, r, o, func(st *store.State) (string, error) {
		m, ok := s.mode(r.FormValue("mode"))
		if !ok {
			return "", fmt.Errorf("%w: unknown AI mode", learning.ErrInvalid)
		}
		st.AIMode = m.Key
		if r.FormValue("tip") == "1" {
			o.extra, o.anchor = url.Values{"tip": {"1"}}, "current"
			return "", nil
		}
		return "AI mode: " + m.Label + ".", nil
	})
}

func (s *Server) handleReset(w http.ResponseWriter, r *http.Request) {
	s.change(w, r, "", func(st *store.State) (string, error) {
		*st = store.Sample()
		return "Loaded the synthetic demo learner.", nil
	})
}

func (s *Server) mode(key string) (aiMode, bool) {
	for _, m := range s.modes {
		if m.Key == key {
			return m, true
		}
	}
	return aiMode{}, false
}

// consult asks the selected adviser for tips on the unfinished steps.
func (s *Server) consult(ctx context.Context, mode string, p learning.Profile, path learning.Path) adviser.Outcome {
	m, ok := s.mode(mode)
	if !ok {
		m = s.modes[0]
	}
	return s.consultWith(ctx, m.Provider, s.limits, p, path)
}

// consultWith builds the adviser request from catalog skill names and the
// unfinished steps, then asks p. Outcome errors are fixed strings, never a
// provider's response body, so they are safe to log and show.
func (s *Server) consultWith(ctx context.Context, p adviser.Provider, lim adviser.Limits, prof learning.Profile, path learning.Path) adviser.Outcome {
	req := adviser.Request{YearsExperience: prof.YearsExperience, Goal: path.Goal.Title}
	for _, sl := range prof.Skills {
		req.Known = append(req.Known, adviser.Known{SkillID: sl.SkillID, Name: s.graph.Name(sl.SkillID), Level: sl.Level.String()})
	}
	for _, st := range path.Steps {
		if st.Status != learning.StepDone {
			req.Steps = append(req.Steps, adviser.StepBrief{SkillID: st.SkillID, Name: st.Name, Task: st.Exercise.Task})
		}
	}
	if len(req.Steps) == 0 {
		return adviser.Outcome{Status: adviser.StatusOff, Provider: p.Name, Simulated: p.Simulated}
	}
	out := adviser.Consult(ctx, p, req, lim)
	if out.Status == adviser.StatusFailed {
		s.log.Warn("adviser failed; showing graph-based plan only", "provider", p.Name, "err", out.Err)
	}
	return out
}

// handleLive asks the live adviser once, on an explicit button press, and
// renders the page with that answer. Nothing is saved: the plan, progress,
// goal and AI mode stay as they were, and the next GET shows the stored
// mode again. There are no retries.
func (s *Server) handleLive(w http.ResponseWriter, r *http.Request) {
	if s.live == nil {
		q := url.Values{"err": {"The live adviser is not configured. See the README."}}
		http.Redirect(w, r, "/?"+q.Encode()+"#ai", http.StatusSeeOther)
		return
	}
	if !s.liveBusy.TryLock() {
		q := url.Values{"err": {"A live adviser request is already running. Try again in a moment."}}
		http.Redirect(w, r, "/?"+q.Encode()+"#ai", http.StatusSeeOther)
		return
	}
	defer s.liveBusy.Unlock()
	live := *s.live
	s.render(w, r, func(ctx context.Context, st store.State, path learning.Path) adviser.Outcome {
		out := s.consultWith(ctx, live, s.liveLimits, st.Profile, path)
		s.log.Info("live adviser consulted", "provider", live.Name, "status", out.Status, "tips", len(out.Advice.Tips), "duration", out.Duration)
		return out
	}, true, nil)
}

// sameOrigin guards the routes that can reach a model: the request must be
// addressed to a loopback host and pass sameOriginForm.
func sameOrigin(next http.Handler) http.Handler {
	guarded := sameOriginForm(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		ip := net.ParseIP(strings.Trim(host, "[]"))
		if !strings.EqualFold(host, "localhost") && (ip == nil || !ip.IsLoopback()) {
			http.Error(w, "this action requires a local host", http.StatusForbidden)
			return
		}
		guarded.ServeHTTP(w, r)
	})
}

// sameOriginForm rejects cross-site form posts, like Go 1.25's
// http.CrossOriginProtection: Sec-Fetch-Site must be same-origin or none,
// or, for older browsers, Origin must match the request host. Requests
// with neither header are not from a browser form and are allowed.
func sameOriginForm(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch site := r.Header.Get("Sec-Fetch-Site"); site {
		case "same-origin", "none":
			next.ServeHTTP(w, r)
			return
		case "":
		default:
			http.Error(w, "cross-origin request refused", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || u.Host != r.Host {
				http.Error(w, "cross-origin request refused", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
