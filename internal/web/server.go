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
}

// Option configures a Server.
type Option func(*Server)

// WithLimits overrides the adviser limits (used by tests).
func WithLimits(l adviser.Limits) Option { return func(s *Server) { s.limits = l } }

// WithClock overrides the clock (used by tests).
func WithClock(now func() time.Time) Option { return func(s *Server) { s.now = now } }

// WithLogger sets the logger.
func WithLogger(l *slog.Logger) Option { return func(s *Server) { s.log = l } }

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
	}
	for _, o := range opts {
		o(s)
	}
	s.modes = aiModes(s.limits)

	tmpl, err := template.New("").Funcs(template.FuncMap{
		"skillName": g.Name,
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
	s.mux.HandleFunc("POST /profile", s.handleProfile)
	s.mux.HandleFunc("POST /skills", s.handleSetSkill)
	s.mux.HandleFunc("POST /skills/{id}/remove", s.handleRemoveSkill)
	s.mux.HandleFunc("POST /goal", s.handleGoal)
	s.mux.HandleFunc("POST /goal/custom", s.handleCustomGoal)
	s.mux.HandleFunc("POST /targets", s.handleAddTarget)
	s.mux.HandleFunc("POST /targets/{id}/exclude", s.handleExclude)
	s.mux.HandleFunc("POST /targets/{id}/include", s.handleInclude)
	s.mux.HandleFunc("POST /steps/{id}/complete", s.handleComplete)
	s.mux.HandleFunc("POST /steps/{id}/undo", s.handleUndo)
	s.mux.HandleFunc("POST /ai", s.handleAIMode)
	s.mux.Handle("POST /ai/live", sameOrigin(http.HandlerFunc(s.handleLive)))
	s.mux.HandleFunc("POST /reset", s.handleReset)
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mux.ServeHTTP(w, r)
}

// change applies fn to the stored state and records how the path changed.
// Validation errors are shown on the page; other errors are 500s.
func (s *Server) change(w http.ResponseWriter, r *http.Request, cause string, fn func(*store.State) (string, error)) {
	s.changeIn(w, r, "", cause, fn)
}

// changeIn is change for an edit made inside a page section: the redirect
// asks the page to open that section and scrolls back to it.
func (s *Server) changeIn(w http.ResponseWriter, r *http.Request, section, cause string, fn func(*store.State) (string, error)) {
	s.update(w, r, section, nil, cause, fn)
}

// update applies fn and redirects. On a validation error, retry is added to
// the query so the page can show the form again with what was entered.
func (s *Server) update(w http.ResponseWriter, r *http.Request, section string, retry func() url.Values, cause string, fn func(*store.State) (string, error)) {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "form too large or malformed", http.StatusBadRequest)
		return
	}
	var msg string
	err := s.store.Update(func(st *store.State) error {
		_, before, beforeErr := learning.Plan(s.graph, st.Profile)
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
		_, after, afterErr := learning.Plan(s.graph, st.Profile)
		if beforeErr == nil && afterErr == nil {
			if rp := learning.Diff(cause, before, after); rp.Changed() {
				st.LastReplan = &rp
			}
		}
		return nil
	})
	q := url.Values{}
	switch {
	case errors.Is(err, learning.ErrInvalid):
		q.Set("err", err.Error())
		if retry != nil {
			for k, v := range retry() {
				q[k] = v
			}
			section = "confirm"
		}
	case err != nil:
		s.log.Error("update state", "err", err)
		http.Error(w, "could not save your change", http.StatusInternalServerError)
		return
	case msg != "":
		q.Set("msg", msg)
	}
	if section != "" {
		q.Set("open", section)
	}
	target := "/"
	if len(q) > 0 {
		target += "?" + q.Encode()
	}
	if section != "" {
		target += "#" + section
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

func (s *Server) handleGoal(w http.ResponseWriter, r *http.Request) {
	s.change(w, r, causeGoal, func(st *store.State) (string, error) {
		if err := st.Profile.SetGoal(r.FormValue("goal_id")); err != nil {
			return "", err
		}
		return s.goalMessage(st.Profile), nil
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
	s.update(w, r, "", retry, causeGoal, func(st *store.State) (string, error) {
		targets, err := confirmedTargets(r)
		if err != nil {
			return "", err
		}
		if err := st.Profile.SetCustomGoal(s.graph, r.PostFormValue("text"), targets); err != nil {
			return "", err
		}
		return s.goalMessage(st.Profile), nil
	})
}

// confirmedTargets reads the confirmation form: checked candidates
// ("skill" with a matching "level_<id>") and optional picks from the full
// skill list ("add_skill" paired by position with "add_level").
func confirmedTargets(r *http.Request) ([]learning.Target, error) {
	checked, adds, addLevels := r.PostForm["skill"], r.PostForm["add_skill"], r.PostForm["add_level"]
	if len(checked) > maxFormSkills || len(adds) > maxFormSkills || len(addLevels) > maxFormSkills {
		return nil, fmt.Errorf("%w: too many skills in one goal", learning.ErrInvalid)
	}
	var out []learning.Target
	for _, v := range checked {
		id, err := strconv.Atoi(v)
		if err != nil {
			return nil, fmt.Errorf("%w: bad skill id", learning.ErrInvalid)
		}
		lvl, err := formInt(r, "level_"+strconv.Itoa(id))
		if err != nil {
			return nil, err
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

// goalMessage confirms a goal switch and says how much earned work carried
// over; the roadmap itself shows which milestones.
func (s *Server) goalMessage(p learning.Profile) string {
	_, path, err := learning.Plan(s.graph, p)
	if err != nil {
		return "Goal changed."
	}
	msg := "Goal set: " + path.Goal.Title + "."
	switch n := path.Done(); n {
	case 0:
	case 1:
		msg += " 1 completed milestone carried over."
	default:
		msg += fmt.Sprintf(" %d completed milestones carried over.", n)
	}
	return msg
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

func (s *Server) handleComplete(w http.ResponseWriter, r *http.Request) {
	s.change(w, r, "step completed", func(st *store.State) (string, error) {
		id, err := pathID(r)
		if err != nil {
			return "", err
		}
		confirmed := r.FormValue("confirm") == "yes"
		if err := learning.CompleteStep(s.graph, &st.Profile, id, r.FormValue("evidence"), confirmed, s.now()); err != nil {
			return "", err
		}
		msg := s.graph.Name(id) + " is done."
		if _, path, err := learning.Plan(s.graph, st.Profile); err == nil {
			if next, ok := path.Next(); ok {
				msg += " Next: " + next.Name + "."
			} else if path.Complete() {
				msg += " Every step for this goal is done."
			}
		}
		return msg, nil
	})
}

func (s *Server) handleUndo(w http.ResponseWriter, r *http.Request) {
	s.change(w, r, "completion undone", func(st *store.State) (string, error) {
		id, err := pathID(r)
		if err != nil {
			return "", err
		}
		learning.UndoStep(&st.Profile, id)
		return "Marked " + s.graph.Name(id) + " as not done.", nil
	})
}

func (s *Server) handleAIMode(w http.ResponseWriter, r *http.Request) {
	s.change(w, r, "", func(st *store.State) (string, error) {
		m, ok := s.mode(r.FormValue("mode"))
		if !ok {
			return "", fmt.Errorf("%w: unknown AI mode", learning.ErrInvalid)
		}
		st.AIMode = m.Key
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
		q := url.Values{"err": {"The live Claude adviser is not configured. See the README."}}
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
	}, true)
}

// sameOrigin rejects cross-site form posts, like Go 1.25's
// http.CrossOriginProtection: Sec-Fetch-Site must be same-origin or none,
// or, for older browsers, Origin must match the request host. Requests
// with neither header are not from a browser form and are allowed.
func sameOrigin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		ip := net.ParseIP(strings.Trim(host, "[]"))
		if !strings.EqualFold(host, "localhost") && (ip == nil || !ip.IsLoopback()) {
			http.Error(w, "live adviser requires a local host", http.StatusForbidden)
			return
		}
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
