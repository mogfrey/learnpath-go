package web

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"learnpath/internal/learning"
	"learnpath/internal/store"
)

// handleSuggest reads "What do you already know?" and renders the Starting
// point menu again with the skills found, for the learner to check. It
// saves nothing: the state file is not written, and progress and readiness
// stay as they were until the learner confirms with POST /start. The text
// is answered in this response only, never put in a URL, a log or the
// state, and the response is not cached.
func (s *Server) handleSuggest(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "form too large or malformed", http.StatusBadRequest)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	s.render(w, r, s.storedAI, false, func(p *page, st store.State) { s.reviewStart(p, st, r) })
}

// reviewStart fills the Starting point menu from the posted form: the typed
// name and years, the ticks and levels as the learner left them, and the
// suggested skills. Every posted ID and level is checked as a save would;
// a bad field is reported and the saved profile is used instead.
func (s *Server) reviewStart(p *page, st store.State, r *http.Request) {
	form := r.PostForm
	p.Open = "start"
	p.StartName = clip(form.Get("name"), 4*learning.MaxNameLen)
	p.StartYears = clip(form.Get("years"), 4)
	sv := &suggestView{}
	p.Suggest = sv

	var errs []string
	draft := st.Profile
	draft.Skills = slices.Clone(st.Profile.Skills)
	if err := s.applySkillRows(r, &draft); err != nil {
		errs = append(errs, err.Error())
		draft = st.Profile
	}
	// Check name and years now, so "Confirm and save" does not fail later.
	if years, err := strconv.Atoi(form.Get("years")); err != nil {
		errs = append(errs, learning.ErrInvalid.Error()+": years must be a number")
	} else {
		check := draft // SetBasics only sets fields on this copy
		if err := check.SetBasics(form.Get("name"), years); err != nil {
			errs = append(errs, err.Error())
		}
	}

	goal := make([]int, 0, len(p.StartRows))
	for _, row := range p.StartRows {
		goal = append(goal, row.SkillID)
	}
	text, found, err := learning.SuggestKnown(s.graph, form.Get("about"), goal)
	if err != nil {
		errs = append(errs, err.Error())
		text = clip(form.Get("about"), 4*learning.MaxAboutLen)
	}
	sv.About = text
	sv.Err = strings.Join(errs, " ")

	shown := map[int]bool{}
	for _, f := range found {
		shown[f.SkillID] = true
		sv.Rows = append(sv.Rows, suggestRowFor(f, st.Profile.DeclaredLevel(f.SkillID), draft.DeclaredLevel(f.SkillID)))
	}
	// The goal's other skills, ticked and levelled as the learner left them.
	var rows []startRow
	for _, row := range p.StartRows {
		if shown[row.SkillID] {
			continue
		}
		row.Level = draft.DeclaredLevel(row.SkillID)
		if row.Level != learning.None {
			row.Pick = row.Level
		} else if l, err := strconv.Atoi(form.Get("level_" + strconv.Itoa(row.SkillID))); err == nil && learning.Level(l).Valid() {
			row.Pick = learning.Level(l)
		}
		rows = append(rows, row)
	}
	p.StartRows = rows
	p.ManualOpen = len(sv.Rows) == 0 || sv.Err != ""
}

// suggestRowFor decides how a suggestion starts: before is the saved level,
// now the level in the form being edited. A goal skill the learner plainly
// said they know is ticked; a stated level wins, otherwise a level already
// there is kept and a new one starts at the conservative Beginner. Hedged,
// bare or off-goal mentions start unticked unless already in the profile.
func suggestRowFor(f learning.Suggestion, before, now learning.Level) suggestRow {
	row := suggestRow{SkillID: f.SkillID, Name: f.Name, Pick: f.Level, Checked: f.Preselect() || now != learning.None}
	if now != learning.None && !(f.Relevant && f.Basis == learning.LevelStated) {
		row.Pick = now
	}
	notes := []string{"“" + f.Evidence + "”"}
	switch {
	case !f.Relevant:
		notes = append(notes, "not needed for this goal")
	case before == learning.None:
		notes = append(notes, "new")
	case row.Checked && row.Pick != before:
		notes = append(notes, "was "+levelLabel(before))
	default:
		notes = append(notes, "already saved")
	}
	switch {
	case f.Basis == learning.Unsure:
		notes = append(notes, "you sounded unsure")
	case f.Basis == learning.MentionOnly && !row.Checked:
		notes = append(notes, "only mentioned")
	case f.Basis != learning.LevelStated && now == learning.None:
		notes = append(notes, "level not stated, check it")
	}
	if f.Common {
		notes = append(notes, "also an everyday word")
	}
	row.Note = strings.Join(notes, " · ")
	return row
}

// pickedNames lists the ticked goal rows for the folded menu's label.
func pickedNames(rows []startRow) string {
	var names []string
	for _, row := range rows {
		if row.Level != learning.None {
			names = append(names, row.Name)
		}
	}
	return strings.Join(names, ", ")
}

// clip bounds echoed form text to n bytes of valid UTF-8.
func clip(s string, n int) string {
	if len(s) > n {
		s = s[:n] // a rune cut in half is dropped below
	}
	return strings.ToValidUTF8(s, "")
}

// levelLabel capitalises a level for display: "Intermediate".
func levelLabel(l learning.Level) string {
	s := l.String()
	return strings.ToUpper(s[:1]) + s[1:]
}
