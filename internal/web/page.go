package web

import (
	"bytes"
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"learnpath/internal/adviser"
	"learnpath/internal/learning"
	"learnpath/internal/skills"
	"learnpath/internal/store"
)

// page is the view model for index.html. Everything after PlanErr is a
// display value derived from Analysis and Path; none of it plans.
type page struct {
	State  store.State
	Skills []skills.Skill
	// Goals are the choices in the goal dialog: the catalog, plus the saved
	// custom goal if there is one.
	Goals    []goalOption
	Levels   []learning.Level
	Modes    []aiMode
	Mode     aiMode
	Analysis learning.Analysis
	Path     learning.Path
	Next     *learning.Step
	AI       adviser.Outcome
	// LiveName names the configured live adviser; "" when none is set up.
	LiveName string
	// LiveLabel is the short live provider label used in tips and buttons.
	LiveLabel string
	// LiveResult is true when AI came from the explicit live button.
	LiveResult bool
	// History lists every completion, newest first.
	History []historyItem
	// Parked counts completions that give no credit in the current path;
	// they stay in the learning record.
	Parked int
	// EditSkills opens the full skills editor (GET ?edit=skills). SkillRows
	// are its rows: declared skills, then goal suggestions.
	EditSkills bool
	SkillRows  []skillRow
	// Owner is the learner's first name, "" when none is saved.
	Owner   string
	PlanErr string
	Err     string
	// Open names the disclosure a redirect asked to reopen: "start",
	// "roadmap", "record", "ai" or "gap".
	Open string
	// Describe is set while the learner is describing a goal in their own
	// words. It holds the matches to confirm; nothing is saved yet.
	Describe *proposal
	// GoalDialog opens the "Change goal" modal (GET ?goal=edit, ?preset=
	// or ?describe=). It previews; it never saves.
	GoalDialog *goalDialog

	// Initials label the account menu.
	Initials string
	// Notice is the confirmation line after a change, with its undo.
	Notice *notice
	// Ready is the readiness strip: one item per goal requirement that is
	// not removed, in learning order. ReadyCount counts the met ones.
	Ready      []readyItem
	ReadyCount int
	// Removed are requirements the learner took out of this goal.
	Removed []learning.Requirement
	// StartRows are the goal-relevant skills in the Starting point menu.
	// OtherSaved names declared skills outside this goal; that form never
	// touches them. StartChips are the declared skills shown on the closed
	// menu, StartMore counts the ones left off.
	StartRows  []startRow
	OtherSaved []string
	StartChips []learning.SkillLevel
	StartMore  int
	// Covered are goal requirements the declared profile already meets, so
	// BuildPath gives them no milestone.
	Covered []learning.Requirement
	// StartName and StartYears fill the menu's fields: the saved values,
	// or what was typed when the menu comes back from a suggestion.
	StartName, StartYears string
	// StartPicked names the ticked goal rows; ManualOpen unfolds them.
	StartPicked string
	ManualOpen  bool
	// Suggest is the review after "Suggest skills" (POST /start/suggest).
	// It is rendered in that response only and saves nothing.
	Suggest *suggestView
	// Alt is the active milestone's generated-exercise state.
	Alt altView
	// CatalogSource names where built-in exercises come from.
	CatalogSource string
	// ShowTip is set once the learner asked for a tip on the next step
	// (GET ?tip=1, or the live button); Tip is what to show.
	ShowTip bool
	Tip     tipView

	// carried maps a done step's skill to the goal it was earned under,
	// when that is not the current goal.
	carried map[int]string
}

type goalOption struct {
	ID, Title, Kind string
	Current         bool
}

// skillRow is one row of the full skills editor. Level is the declared
// level, 0 when the skill is not in the profile yet.
type skillRow struct {
	SkillID int
	Name    string
	Level   learning.Level
}

// startRow is one goal skill in the Starting point menu. Level is the
// declared level (0 when not declared); Pick is the level its select shows.
type startRow struct {
	SkillID int
	Name    string
	Level   learning.Level
	Pick    learning.Level
}

// suggestView is the Starting point review of skills found in what the
// learner wrote. About is shown back in the textarea, escaped.
type suggestView struct {
	About string
	Err   string
	Rows  []suggestRow
}

// suggestRow is one suggested skill: ticked and at Pick when the form is
// sent as it is. Note quotes the evidence and says what saving changes.
type suggestRow struct {
	SkillID int
	Name    string
	Checked bool
	Pick    learning.Level
	Note    string
}

// readyItem is one chip of the readiness strip.
type readyItem struct {
	SkillID    int
	Name       string
	Ready      bool
	Have, Need learning.Level
	// Source says what made a ready skill ready: "known" when the declared
	// level meets the need (no milestone), "earned" when only a finished
	// milestone does. It is "" while the skill is not ready.
	Source string
	// ClosesWith is the outcome of the milestone that reaches the level.
	ClosesWith string
	Reasons    []string
}

// notice is the line confirming a change. Path notices sit above the
// current milestone, others under the goal.
type notice struct {
	Text string
	Path bool
	// UndoStep is the skill whose completion Undo removes (0: none).
	UndoStep int
	// UndoGoal is the goal Undo switches back to ("": none).
	UndoGoal string
	// Record offers a link to the learning record.
	Record bool
}

// tipView is the inline tip on the current milestone.
type tipView struct {
	// State is "shown", "failed" or "none" (no tip for this step).
	State string
	Text  string
	// Live is true for an answer (or failure) from the live adviser.
	Live bool
	// Err is the adviser's fixed error message, never a response body.
	Err string
}

// skillRows lists declared skills, then goal requirements whose declared
// level is too low, for the full skills editor.
func skillRows(g *skills.Graph, p learning.Profile, a learning.Analysis) []skillRow {
	var out []skillRow
	seen := map[int]bool{}
	for _, s := range p.Skills {
		out = append(out, skillRow{SkillID: s.SkillID, Name: g.Name(s.SkillID), Level: s.Level})
		seen[s.SkillID] = true
	}
	for _, r := range a.Requirements {
		if r.Status != learning.StatusExcluded && r.Declared < r.Required && !seen[r.SkillID] {
			seen[r.SkillID] = true
			out = append(out, skillRow{SkillID: r.SkillID, Name: r.Name})
		}
	}
	return out
}

// startMenu builds the Starting point rows from the goal's requirements and
// names the declared skills the form leaves alone.
func startMenu(g *skills.Graph, p learning.Profile, a learning.Analysis) (rows []startRow, other []string) {
	inGoal := map[int]bool{}
	for _, r := range a.Requirements {
		if r.Status == learning.StatusExcluded {
			continue
		}
		inGoal[r.SkillID] = true
		pick := r.Declared
		if pick == learning.None {
			pick = r.Required
		}
		rows = append(rows, startRow{SkillID: r.SkillID, Name: r.Name, Level: r.Declared, Pick: pick})
	}
	for _, s := range p.Skills {
		if !inGoal[s.SkillID] {
			other = append(other, g.Name(s.SkillID))
		}
	}
	return rows, other
}

// maxStartChips caps the skill chips on the closed Starting point menu.
const maxStartChips = 6

// startChips returns the declared skills for the closed Starting point
// menu, at most maxStartChips, and how many were left off.
func startChips(p learning.Profile) ([]learning.SkillLevel, int) {
	if len(p.Skills) > maxStartChips {
		return p.Skills[:maxStartChips], len(p.Skills) - maxStartChips
	}
	return p.Skills, 0
}

// covered returns the requirements the declared profile already meets.
// It is BuildPath's skip rule, so each one is a skill with no milestone.
func covered(a learning.Analysis) []learning.Requirement {
	var out []learning.Requirement
	for _, r := range a.Requirements {
		if r.Status != learning.StatusExcluded && r.Declared >= r.Required {
			out = append(out, r)
		}
	}
	return out
}

// readiness turns the analysis into the strip's chips. A requirement is
// ready when declared or earned work meets its level, exactly as Analyze
// decided; ClosesWith names the milestone that would close the rest.
func readiness(a learning.Analysis, path learning.Path) (items []readyItem, ready int, removed []learning.Requirement) {
	for _, r := range a.Requirements {
		if r.Status == learning.StatusExcluded {
			removed = append(removed, r)
			continue
		}
		it := readyItem{SkillID: r.SkillID, Name: r.Name, Ready: r.Status == learning.StatusMet,
			Have: r.Effective(), Need: r.Required, Reasons: r.Reasons}
		switch {
		case !it.Ready:
		case r.Declared >= r.Required:
			it.Source = "known"
		default:
			it.Source = "earned"
		}
		if it.Ready {
			ready++
		}
		if step, ok := path.Step(r.SkillID); ok && !it.Ready {
			it.ClosesWith = step.Exercise.Outcome
		}
		items = append(items, it)
	}
	return items, ready, removed
}

// noticeFrom reads the confirmation line from the redirect query. Undo
// links are offered only while they still apply.
func noticeFrom(q url.Values, p learning.Profile, path learning.Path) *notice {
	msg := q.Get("msg")
	if msg == "" {
		return nil
	}
	n := &notice{Text: msg, Path: q.Get("at") == "path", Record: q.Get("record") == "1"}
	if id, err := strconv.Atoi(q.Get("undo_step")); err == nil && p.EarnedLevel(id) > learning.None {
		n.UndoStep = id
	}
	if g := q.Get("undo_goal"); g != "" && g != p.GoalID {
		if _, ok := learning.GoalByID(g); ok || (g == learning.CustomGoalID && p.Custom != nil) {
			n.UndoGoal = g
		}
	}
	if n.Path && len(path.Steps) == 0 {
		n.Path = false
	}
	return n
}

// tipFor turns the adviser outcome into the inline tip for the next step.
func tipFor(out adviser.Outcome, next *learning.Step, live bool) tipView {
	t := tipView{State: "none", Live: live}
	if next == nil {
		return t
	}
	switch out.Status {
	case adviser.StatusOK:
		if text := out.TipFor(next.SkillID); text != "" {
			t.State, t.Text = "shown", text
		}
	case adviser.StatusFailed:
		t.State, t.Err = "failed", out.Err
	}
	return t
}

// proposal is an unconfirmed custom goal.
type proposal struct {
	Text       string
	Candidates []learning.Candidate
	Err        string
	// AddRows are the "add a skill" pickers, with any pick from a preview.
	AddRows []addRow
}

// addRow is one "add a skill" picker; SkillID 0 is "None".
type addRow struct {
	SkillID int
	Level   learning.Level
}

// goalDialog is the "Change goal" modal. Opening it, picking a sample goal
// or previewing a description reads the state and never saves it; only the
// POSTs to /goal and /goal/custom change the goal.
type goalDialog struct {
	// Text fills the goal textarea.
	Text string
	// Preset is the catalog (or saved custom) goal being previewed, "" when
	// none; Apply posts it to /goal.
	Preset  string
	Preview *goalPreview
	// Hint replaces the preview when there is nothing to plan yet.
	Hint string
	Err  string
}

// goalPreview summarises the path a goal would give, planned on a copy of
// the profile by learning.Plan. It adds no planning logic of its own.
type goalPreview struct {
	Title       string
	Steps, Done int
	Complete    bool
	// Same is true when the path equals the current one.
	Same bool
	// Kept names the completions that give credit in the previewed path;
	// Parked names the rest, which stay in the learning record.
	Kept, Parked []string
}

// goalDialogFor builds the modal from the query: ?preset=<id> previews a
// sample goal, ?describe=<text> previews the matched skills (or the ones
// ticked when ?pick is set). Unknown goals are reported, never replaced.
func (s *Server) goalDialogFor(prof learning.Profile, q url.Values, pr *proposal) *goalDialog {
	d := &goalDialog{Hint: "Write a goal or pick one below to preview the roadmap."}
	switch {
	case q.Get("goal") == "edit" && !q.Has("preset") && pr == nil:
		_, path, err := s.plan(prof)
		if err != nil {
			d.Err = err.Error()
			return d
		}
		d.Preset = prof.GoalID
		d.Text = path.Goal.Title
		if prof.GoalID == learning.CustomGoalID && prof.Custom != nil {
			d.Text = prof.Custom.Text
		}
		d.Preview = s.preview(prof, prof)
	case q.Has("preset"):
		d.Preset = q.Get("preset")
		next := prof // SetGoal only sets GoalID on this copy
		if err := next.SetGoal(d.Preset); err != nil {
			d.Err, d.Preset = err.Error(), ""
			return d
		}
		d.Preview = s.preview(prof, next)
		d.Text = d.Preview.Title
	case pr != nil:
		d.Text = pr.Text
		if pr.Err != "" {
			d.Hint = ""
			return d
		}
		var targets []learning.Target
		for _, c := range pr.Candidates {
			if c.Selected {
				targets = append(targets, learning.Target{SkillID: c.SkillID, Level: c.Level})
			}
		}
		for _, a := range pr.AddRows {
			if a.SkillID != 0 {
				targets = append(targets, learning.Target{SkillID: a.SkillID, Level: a.Level})
			}
		}
		if len(targets) == 0 {
			d.Hint = "Tick or add at least one skill, then update the preview."
			return d
		}
		next := prof // SetCustomGoal replaces the Custom pointer on this copy
		if err := next.SetCustomGoal(s.graph, pr.Text, targets); err != nil {
			d.Err = err.Error()
			return d
		}
		d.Preview = s.preview(prof, next)
	}
	return d
}

// applyPicks sets the proposal's ticks, levels and add rows from a
// "Update preview" query, so the modal shows exactly what was previewed.
func applyPicks(pr *proposal, q url.Values) error {
	if _, err := confirmedTargets(q); err != nil {
		return err
	}
	ticked := map[string]bool{}
	for _, v := range q["skill"] {
		ticked[v] = true
	}
	for i := range pr.Candidates {
		c := &pr.Candidates[i]
		id := strconv.Itoa(c.SkillID)
		c.Selected = ticked[id]
		if l, err := strconv.Atoi(q.Get("level_" + id)); err == nil && learning.Level(l).Valid() {
			c.Level = learning.Level(l)
		}
	}
	adds, levels := q["add_skill"], q["add_level"]
	for i := range pr.AddRows {
		if i >= len(adds) || adds[i] == "" {
			continue
		}
		id, _ := strconv.Atoi(adds[i]) // validated above
		l, _ := strconv.Atoi(levels[i])
		pr.AddRows[i] = addRow{SkillID: id, Level: learning.Level(l)}
	}
	return nil
}

// samePath reports whether two paths have the same goal and steps.
func samePath(a, b learning.Path) bool {
	if a.Goal.ID != b.Goal.ID || a.Goal.Title != b.Goal.Title || !slices.Equal(a.Goal.Targets, b.Goal.Targets) || len(a.Steps) != len(b.Steps) {
		return false
	}
	for i, step := range a.Steps {
		if step.SkillID != b.Steps[i].SkillID || step.To != b.Steps[i].To {
			return false
		}
	}
	return true
}

// preview plans next and compares it with the current profile's path.
func (s *Server) preview(cur, next learning.Profile) *goalPreview {
	_, path, err := s.plan(next)
	if err != nil {
		return &goalPreview{Title: "this goal"}
	}
	pv := &goalPreview{Title: path.Goal.Title, Steps: len(path.Steps), Done: path.Done(), Complete: path.Complete()}
	if _, curPath, err := s.plan(cur); err == nil {
		pv.Same = samePath(curPath, path)
	}
	pv.Kept, pv.Parked = s.credit(path, next.Completed)
	return pv
}

// credit splits completions into those that give credit in path and those
// that stay in the record only, named as the record names them.
func (s *Server) credit(path learning.Path, done []learning.Completion) (kept, parked []string) {
	inPath := map[int]learning.Level{}
	for _, step := range path.Steps {
		inPath[step.SkillID] = step.To
	}
	for _, c := range done {
		name := s.graph.Name(c.SkillID) + " · " + c.Level.String()
		if level, ok := inPath[c.SkillID]; ok && c.Level >= level {
			kept = append(kept, name)
		} else {
			parked = append(parked, name)
		}
	}
	return kept, parked
}

type historyItem struct {
	learning.Completion
	Name string
	Goal string
	// InPlan is true when it gives credit in the current roadmap.
	InPlan bool
}

// firstName returns the first word of a display name.
func firstName(name string) string {
	if f := strings.Fields(name); len(f) > 0 {
		return f[0]
	}
	return ""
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

// WhyStep says in one sentence why a milestone is on the path, from the
// analysis alone: the goal needs the skill, an unfinished later milestone
// builds on it in the graph, or the learner added it.
func (p page) WhyStep(skillID int) string {
	var req learning.Requirement
	found := false
	var later []string
	for _, r := range p.Analysis.Requirements {
		if r.SkillID == skillID {
			req, found = r, true
		}
		if r.Status == learning.StatusMissing && slices.Contains(r.Prereqs, skillID) {
			later = append(later, r.Name)
		}
	}
	if !found {
		return ""
	}
	target := slices.ContainsFunc(p.Analysis.Goal.Targets, func(t learning.Target) bool { return t.SkillID == skillID })
	builds := ""
	switch len(later) {
	case 0:
	case 1:
		builds = later[0] + " builds on " + req.Name
	default:
		builds = joinWords(later) + " build on " + req.Name
	}
	switch {
	case target && builds != "":
		return "Your goal needs " + req.Name + " at " + req.Required.String() + " level, and " + builds + "."
	case target:
		return "Your goal needs " + req.Name + " at " + req.Required.String() + " level; this closes that gap."
	case builds != "":
		return builds + " in the skill graph, so this comes first."
	default:
		return "You added " + req.Name + " to this goal."
	}
}

// joinWords lists names as "A", "A and B" or "A, B and C".
func joinWords(names []string) string {
	if len(names) < 2 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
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
	pr := &proposal{Text: text, AddRows: make([]addRow, 2)}
	clean, cands, err := learning.Propose(s.graph, text)
	if err != nil {
		pr.Err = err.Error()
		return pr
	}
	pr.Text, pr.Candidates = clean, cands
	if len(cands) == 0 {
		pr.AddRows = make([]addRow, 3)
	}
	for i := range pr.AddRows {
		pr.AddRows[i].Level = learning.Intermediate
	}
	return pr
}

// handleIndex renders the page with the stored, simulated-or-off AI mode.
// A GET never calls the live adviser.
func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, s.storedAI, false, nil)
}

// storedAI consults the stored, simulated-or-off AI mode.
func (s *Server) storedAI(ctx context.Context, st store.State, path learning.Path) adviser.Outcome {
	return s.consult(ctx, st.AIMode, st.Profile, path)
}

// render loads the state, plans, asks ai for the adviser outcome and writes
// the page. live marks an outcome from the live adviser button. start, if
// set, fills the Starting point menu from a posted form; it may only change
// the view model, never the state.
func (s *Server) render(w http.ResponseWriter, r *http.Request, ai func(context.Context, store.State, learning.Path) adviser.Outcome, live bool, start func(*page, store.State)) {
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
		Err:      q.Get("err"),
		Open:     q.Get("open"),
		Initials: initials(st.Profile.Name),
		Owner:    firstName(st.Profile.Name),
		ShowTip:  q.Get("tip") == "1" || live,
		carried:  map[int]string{},

		CatalogSource: s.catalog.Source(),
	}
	if q.Has("describe") {
		p.Describe = s.describe(q.Get("describe"))
	}
	if p.Describe != nil || q.Has("preset") || (q.Get("goal") == "edit" || q.Get("goal") == "new") {
		pickErr := ""
		if p.Describe != nil && p.Describe.Err == "" && q.Has("pick") {
			if err := applyPicks(p.Describe, q); err != nil {
				pickErr = err.Error()
			}
		}
		p.GoalDialog = s.goalDialogFor(st.Profile, q, p.Describe)
		if pickErr != "" {
			p.GoalDialog.Preview, p.GoalDialog.Hint, p.GoalDialog.Err = nil, "", pickErr
		}
	}
	p.Mode, _ = s.mode(st.AIMode)
	p.EditSkills = q.Get("edit") == "skills"

	a, path, err := s.plan(st.Profile)
	if err != nil {
		p.PlanErr = err.Error()
		p.SkillRows = skillRows(s.graph, st.Profile, learning.Analysis{})
	} else {
		p.Analysis, p.Path = a, path
		if next, ok := path.Next(); ok {
			p.Next = &next
		}
		for _, step := range path.Steps {
			if c := step.Completion; c != nil && earnedElsewhere(*c, path.Goal) {
				p.carried[step.SkillID] = goalTitle(*c)
			}
		}
		p.SkillRows = skillRows(s.graph, st.Profile, a)
		p.Ready, p.ReadyCount, p.Removed = readiness(a, path)
		p.StartRows, p.OtherSaved = startMenu(s.graph, st.Profile, a)
		p.StartChips, p.StartMore = startChips(st.Profile)
		p.Covered = covered(a)
		p.StartName, p.StartYears = st.Profile.Name, strconv.Itoa(st.Profile.YearsExperience)
		p.ManualOpen = p.Open == "start" && p.Err != ""
		if start != nil {
			start(&p, st)
		}
		p.StartPicked = pickedNames(p.StartRows)
		p.Alt = s.altFor(q, st, path, p.Next)
		// The readiness details name the exercise the milestone shows.
		for i := range p.Ready {
			if step, ok := path.Step(p.Ready[i].SkillID); ok && p.Ready[i].ClosesWith != "" {
				p.Ready[i].ClosesWith = p.ExerciseOf(step).Outcome
			}
		}
		p.AI = ai(r.Context(), st, path)
		p.LiveResult = live
		if p.ShowTip {
			p.Tip = tipFor(p.AI, p.Next, live)
		}
	}
	p.Notice = noticeFrom(q, st.Profile, path)
	if s.live != nil {
		p.LiveName, p.LiveLabel = s.live.Name, s.live.Label
		if p.LiveLabel == "" {
			p.LiveLabel = s.live.Name
		}
	}

	credited := map[int]learning.Level{}
	for _, step := range p.Path.Steps {
		if step.Status == learning.StepDone {
			credited[step.SkillID] = step.To
		}
	}
	for _, c := range st.Profile.Completed {
		level, ok := credited[c.SkillID]
		h := historyItem{Completion: c, Name: s.graph.Name(c.SkillID), Goal: goalTitle(c), InPlan: ok && c.Level >= level}
		if !h.InPlan {
			p.Parked++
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
