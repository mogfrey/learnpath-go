package web

import (
	"bytes"
	"context"
	"net/http"
	"slices"

	"learnpath/internal/adviser"
	"learnpath/internal/learning"
	"learnpath/internal/skills"
	"learnpath/internal/store"
)

// page is the view model for index.html.
type page struct {
	State  store.State
	Skills []skills.Skill
	// Goals are the choices in the goal switcher: the catalog, plus the
	// saved custom goal if there is one.
	Goals    []goalOption
	Levels   []learning.Level
	Modes    []aiMode
	Mode     aiMode
	Analysis learning.Analysis
	Path     learning.Path
	Next     *learning.Step
	// Start lists goal requirements the learner's declared profile skills
	// already meet, so they are the starting point rather than milestones.
	Start []learning.Requirement
	// Replan explains the last skill or gap edit. Goal switches never set
	// it: their effect is visible in the roadmap itself.
	Replan *learning.Replan
	AI     adviser.Outcome
	// LiveName names the configured live adviser; "" when none is set up.
	LiveName string
	// LiveResult is true when AI came from the explicit live button.
	LiveResult bool
	History    []historyItem
	PlanErr    string
	Msg, Err   string
	// GapOpen expands the gap details after a gap edit, so the learner
	// lands back on the controls they just used.
	GapOpen bool
	// Describe is set while the learner is describing a goal in their own
	// words. It holds the matches to confirm; nothing is saved yet.
	Describe *proposal
	// carried maps a done step's skill to the goal it was earned under,
	// when that is not the current goal.
	carried map[int]string
}

type goalOption struct {
	ID, Label string
}

// proposal is an unconfirmed custom goal.
type proposal struct {
	Text       string
	Candidates []learning.Candidate
	Err        string
	// AddRows is how many "add a skill" pickers to show.
	AddRows []int
}

type historyItem struct {
	learning.Completion
	Name string
	Goal string
}

// CarriedFrom names the earlier goal a completed step was earned under, or
// "" when it was earned under the current goal.
func (p page) CarriedFrom(skillID int) string { return p.carried[skillID] }

// startingPoint returns the requirements met by declared skills alone. It
// mirrors BuildPath, which makes no step for them; it adds no planning logic.
func startingPoint(a learning.Analysis) []learning.Requirement {
	var out []learning.Requirement
	for _, r := range a.Requirements {
		if r.Status != learning.StatusExcluded && r.Declared >= r.Required {
			out = append(out, r)
		}
	}
	return out
}

// goalTitle names the goal a completion was earned under.
func goalTitle(c learning.Completion) string {
	if c.GoalTitle != "" {
		return c.GoalTitle
	}
	if g, ok := learning.GoalByID(c.GoalID); ok {
		return g.Title
	}
	if c.GoalID == learning.CustomGoalID {
		return "your own goal"
	}
	return c.GoalID
}

// earnedElsewhere reports whether a completion was earned under a goal other
// than the current one. Two custom goals share an ID, so titles decide.
func earnedElsewhere(c learning.Completion, current learning.Goal) bool {
	if c.GoalID != current.ID {
		return true
	}
	return c.GoalTitle != "" && c.GoalTitle != current.Title
}

func (s *Server) goalOptions(p learning.Profile) []goalOption {
	var out []goalOption
	for _, g := range learning.Goals() {
		out = append(out, goalOption{g.ID, string(g.Kind) + ": " + g.Title})
	}
	if p.Custom != nil {
		c := p
		c.GoalID = learning.CustomGoalID
		if g, ok := c.Goal(s.graph); ok {
			out = append(out, goalOption{g.ID, "your own: " + g.Title})
		}
	}
	return out
}

// describe runs the deterministic matcher for a goal description from the
// query string. It reads state but never changes it.
func (s *Server) describe(text string) *proposal {
	pr := &proposal{Text: text, AddRows: []int{0, 1}}
	clean, cands, err := learning.Propose(s.graph, text)
	if err != nil {
		pr.Err = err.Error()
		return pr
	}
	pr.Text, pr.Candidates = clean, cands
	if len(cands) == 0 {
		pr.AddRows = []int{0, 1, 2}
	}
	return pr
}

// handleIndex renders the page with the stored, simulated-or-off AI mode.
// A GET never calls the live adviser.
func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, func(ctx context.Context, st store.State, path learning.Path) adviser.Outcome {
		return s.consult(ctx, st.AIMode, st.Profile, path)
	}, false)
}

// render loads the state, plans, asks ai for the adviser outcome and writes
// the page. live marks an outcome from the live adviser button.
func (s *Server) render(w http.ResponseWriter, r *http.Request, ai func(context.Context, store.State, learning.Path) adviser.Outcome, live bool) {
	st, err := s.store.Load()
	if err != nil {
		s.log.Error("load state", "err", err)
		http.Error(w, "could not load saved state", http.StatusInternalServerError)
		return
	}
	q := r.URL.Query()
	p := page{
		State:   st,
		Skills:  s.graph.All(),
		Goals:   s.goalOptions(st.Profile),
		Levels:  learning.Levels,
		Modes:   s.modes,
		Msg:     q.Get("msg"),
		Err:     q.Get("err"),
		GapOpen: q.Get("open") == "gap",
		carried: map[int]string{},
	}
	if q.Has("describe") {
		p.Describe = s.describe(q.Get("describe"))
	}
	// Older saved states may hold a goal-switch replan; it is not shown.
	if rp := st.LastReplan; rp != nil && rp.FromGoal == rp.ToGoal {
		p.Replan = rp
	}
	p.Mode, _ = s.mode(st.AIMode)

	a, path, err := learning.Plan(s.graph, st.Profile)
	if err != nil {
		p.PlanErr = err.Error()
	} else {
		p.Analysis, p.Path = a, path
		p.Start = startingPoint(a)
		if next, ok := path.Next(); ok {
			p.Next = &next
		}
		for _, step := range path.Steps {
			if c := step.Completion; c != nil && earnedElsewhere(*c, path.Goal) {
				p.carried[step.SkillID] = goalTitle(*c)
			}
		}
		p.AI = ai(r.Context(), st, path)
		p.LiveResult = live
	}
	if s.live != nil {
		p.LiveName = s.live.Name
	}

	for _, c := range st.Profile.Completed {
		p.History = append(p.History, historyItem{Completion: c, Name: s.graph.Name(c.SkillID), Goal: goalTitle(c)})
	}
	slices.Reverse(p.History) // newest first

	// Render to a buffer so a template error never sends half a page.
	var buf bytes.Buffer
	if err := s.tmpl.ExecuteTemplate(&buf, "index.html", p); err != nil {
		s.log.Error("render", "err", err)
		http.Error(w, "could not render page", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = buf.WriteTo(w)
}
