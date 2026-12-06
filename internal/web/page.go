package web

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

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
	// Describe is set while the learner is describing a goal in their own
	// words. It holds the matches to confirm; nothing is saved yet.
	Describe *proposal

	// Display values derived from the plan above; none of them plans.
	// Initials label the profile avatar.
	Initials string
	// Pct is the rounded share of done milestones (100 when the profile
	// already covers the goal); RingOffset draws it on the progress ring.
	Pct        int
	RingOffset string
	Remaining  int
	Carried    int
	// Known is what the learner knows: declared skills, plus skills earned
	// by completions. Suggest lists goal requirements the learner could
	// declare as known at the required level.
	Known   []chip
	Suggest []chip
	// NeedShown is the first part of Analysis.Missing; NeedMore counts the rest.
	NeedShown []learning.Requirement
	NeedMore  int

	// carried maps a done step's skill to the goal it was earned under,
	// when that is not the current goal.
	carried map[int]string
}

type goalOption struct {
	ID, Title, Kind string
	Current         bool
}

// chip is one skill in the "You already know" and editor lists.
type chip struct {
	SkillID  int
	Name     string
	Level    learning.Level
	Declared bool // in the saved profile, so it can be removed there
	Earned   bool // a completion raised it above the declared level
}

// ringCircumference is 2πr for the progress ring (r = 30 in a 72 viewBox).
const ringCircumference = 2 * math.Pi * 30

// maxNeedChips is how many still-to-learn skills the snapshot lists.
const maxNeedChips = 8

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

// BuildsOn names the required graph ancestors of a step's skill, as the
// analysis computed them.
func (p page) BuildsOn(skillID int) []string {
	names := map[int]string{}
	var prereqs []int
	for _, r := range p.Analysis.Requirements {
		names[r.SkillID] = r.Name
		if r.SkillID == skillID {
			prereqs = r.Prereqs
		}
	}
	var out []string
	for _, id := range prereqs {
		out = append(out, names[id])
	}
	return out
}

// initials returns up to two capital letters from a display name.
func initials(name string) string {
	var out []rune
	for _, w := range strings.Fields(name) {
		r, _ := utf8.DecodeRuneInString(w)
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			out = append(out, unicode.ToUpper(r))
		}
		if len(out) == 2 {
			break
		}
	}
	if len(out) == 0 {
		return "?"
	}
	return string(out)
}

// knownChips lists declared skills, then skills known only from completions.
func knownChips(g *skills.Graph, p learning.Profile) []chip {
	var out []chip
	seen := map[int]bool{}
	for _, s := range p.Skills {
		earned := p.EarnedLevel(s.SkillID)
		out = append(out, chip{SkillID: s.SkillID, Name: g.Name(s.SkillID), Level: max(s.Level, earned), Declared: true, Earned: earned > s.Level})
		seen[s.SkillID] = true
	}
	for _, c := range p.Completed {
		if seen[c.SkillID] {
			continue
		}
		seen[c.SkillID] = true
		out = append(out, chip{SkillID: c.SkillID, Name: g.Name(c.SkillID), Level: p.EarnedLevel(c.SkillID), Earned: true})
	}
	return out
}

// suggestions are goal requirements whose declared level is too low.
// Declaring one at its required level removes its milestone, exactly as
// the profile form would.
func suggestions(a learning.Analysis) []chip {
	var out []chip
	for _, r := range a.Requirements {
		if r.Status != learning.StatusExcluded && r.Declared < r.Required {
			out = append(out, chip{SkillID: r.SkillID, Name: r.Name, Level: r.Required})
		}
	}
	return out
}

// percent rounds done/total to a whole percentage, half up.
func percent(done, total int) int {
	if total == 0 {
		return 100
	}
	return (done*200 + total) / (2 * total)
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
		out = append(out, goalOption{g.ID, g.Title, string(g.Kind), g.ID == p.GoalID})
	}
	if p.Custom != nil {
		c := p
		c.GoalID = learning.CustomGoalID
		if g, ok := c.Goal(s.graph); ok {
			out = append(out, goalOption{g.ID, g.Title, "your own", p.GoalID == learning.CustomGoalID})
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
		State:    st,
		Skills:   s.graph.All(),
		Goals:    s.goalOptions(st.Profile),
		Levels:   learning.Levels,
		Modes:    s.modes,
		Msg:      q.Get("msg"),
		Err:      q.Get("err"),
		Initials: initials(st.Profile.Name),
		Known:    knownChips(s.graph, st.Profile),
		carried:  map[int]string{},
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
		p.Pct = percent(path.Done(), len(path.Steps))
		p.RingOffset = fmt.Sprintf("%.2f", ringCircumference*(1-float64(p.Pct)/100))
		p.Remaining = len(path.Steps) - path.Done()
		p.Carried = len(p.carried)
		p.Suggest = suggestions(a)
		p.NeedShown = a.Missing()
		if n := len(p.NeedShown); n > maxNeedChips {
			p.NeedShown, p.NeedMore = p.NeedShown[:maxNeedChips], n-maxNeedChips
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
