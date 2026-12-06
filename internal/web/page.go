package web

import (
	"bytes"
	"net/http"
	"slices"

	"learnpath/internal/adviser"
	"learnpath/internal/learning"
	"learnpath/internal/skills"
	"learnpath/internal/store"
)

// page is the view model for index.html.
type page struct {
	State    store.State
	Skills   []skills.Skill
	Goals    []learning.Goal
	Levels   []learning.Level
	Modes    []aiMode
	Mode     aiMode
	Analysis learning.Analysis
	Path     learning.Path
	Next     *learning.Step
	// Start lists goal requirements the learner's declared profile skills
	// already meet, so they are the starting point rather than milestones.
	Start    []learning.Requirement
	AI       adviser.Outcome
	History  []historyItem
	PlanErr  string
	Msg, Err string
	// GapOpen expands the gap details after a gap edit, so the learner
	// lands back on the controls they just used.
	GapOpen bool
}

type historyItem struct {
	learning.Completion
	Name string
	Goal string
}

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

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	st, err := s.store.Load()
	if err != nil {
		s.log.Error("load state", "err", err)
		http.Error(w, "could not load saved state", http.StatusInternalServerError)
		return
	}
	p := page{
		State:   st,
		Skills:  s.graph.All(),
		Goals:   learning.Goals(),
		Levels:  learning.Levels,
		Modes:   s.modes,
		Msg:     r.URL.Query().Get("msg"),
		Err:     r.URL.Query().Get("err"),
		GapOpen: r.URL.Query().Get("open") == "gap",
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
		p.AI = s.consult(r.Context(), st.AIMode, st.Profile, path)
	}

	for _, c := range st.Profile.Completed {
		h := historyItem{Completion: c, Name: s.graph.Name(c.SkillID), Goal: c.GoalID}
		if g, ok := learning.GoalByID(c.GoalID); ok {
			h.Goal = g.Title
		}
		p.History = append(p.History, h)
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
