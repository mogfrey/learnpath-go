package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"

	"learnpath/internal/learning"
	"learnpath/internal/store"
)

// firstVisit reports whether st is still the untouched first-run sample:
// the learner has not chosen to keep it and has changed nothing (profile,
// skills, goal, gap edits, completions or accepted exercises). Only then is
// the "This is a sample plan" callout shown, and only then may "Make my
// own" replace the profile, so it can never clear the learner's own edits.
func firstVisit(st store.State) bool {
	if st.SampleKept || len(st.Alternatives) > 0 {
		return false
	}
	got, err1 := json.Marshal(st.Profile)
	want, err2 := json.Marshal(learning.SampleProfile())
	return err1 == nil && err2 == nil && bytes.Equal(got, want)
}

// FirstVisit feeds the template's sample callout.
func (p page) FirstVisit() bool { return firstVisit(p.State) }

// handleSampleKeep is "Use the sample": it only hides the callout. The
// sample plan and everything else stay as they are.
func (s *Server) handleSampleKeep(w http.ResponseWriter, r *http.Request) {
	s.change(w, r, "", func(st *store.State) (string, error) {
		st.SampleKept = true
		return "Using the sample plan. Reset it any time from the account menu.", nil
	})
}

// errNotFirstVisit refuses "Make my own" once anything was changed, for
// example from a second tab or a stale page.
var errNotFirstVisit = fmt.Errorf("%w: this plan already has your changes, so nothing was cleared. "+
	"Edit it with Starting point and the goal instead", learning.ErrInvalid)

// handleSampleOwn is "Make my own": on an untouched sample it removes the
// synthetic name, years and skills (there is nothing else to remove) and
// opens a blank goal dialog and Starting point. The goal stays until the learner picks their own.
func (s *Server) handleSampleOwn(w http.ResponseWriter, r *http.Request) {
	o := &saveOpts{section: "start", extra: url.Values{"goal": {"new"}}, retry: func() url.Values { return url.Values{"open": {"start"}} }}
	s.save(w, r, o, func(st *store.State) (string, error) {
		if !firstVisit(*st) {
			return "", errNotFirstVisit
		}
		st.Profile = learning.Profile{GoalID: st.Profile.GoalID}
		st.SampleKept = false
		return "Sample cleared. Add what you already know, then change the goal to yours.", nil
	})
}
