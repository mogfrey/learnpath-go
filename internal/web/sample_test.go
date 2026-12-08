package web_test

import (
	"net/url"
	"os"
	"testing"
)

// TestSampleCallout: the synthetic first-run learner is marked as an
// example with links to the two existing controls that make the page the
// learner's own. Both links open real controls. Switching presets keeps the
// callout (the profile is still synthetic); saving an own starting point or
// an own goal removes it, without deleting finished work; the demo reset
// brings it back.
func TestSampleCallout(t *testing.T) {
	c := newClient(t)
	page := c.get("/")
	if _, err := os.Stat(c.state); !os.IsNotExist(err) {
		t.Fatalf("first render wrote state: %v", err)
	}
	note := between(t, page, `<section class="sample-note" id="sample-note"`, "</section>")
	inOrder(t, note, "This is a sample plan", "made-up learner", "Nothing here is your data.",
		`action="/sample/keep"`, "Use the sample", `action="/sample/own"`, "Make my own")
	inOrder(t, page, `id="goal-title"`, `id="sample-note"`, `<details class="pop start" id="start"`)

	// Keeping the sample hides the callout without changing the profile.
	page = c.post("/sample/keep", nil)
	mustNotContain(t, page, `id="sample-note"`)
	mustContain(t, page, "Run my containers on Kubernetes")
	// A stale make-own submission cannot clear the kept sample or work.
	before := c.saved()
	page = c.post("/sample/own", nil)
	mustContain(t, page, "nothing was cleared")
	if c.saved() != before {
		t.Fatal("stale make-own changed kept sample")
	}

	c.post("/reset", nil)
	complete(c, "177")
	before = c.saved()
	page = c.post("/sample/own", nil)
	mustContain(t, page, "nothing was cleared")
	if c.saved() != before {
		t.Fatal("make-own changed completed work")
	}
	page = c.post("/goal", url.Values{"goal_id": {"k8s-stack"}})

	// An own starting point ends the example and keeps finished work.
	form := startForm(t, page)
	form.Set("name", "Test Learner")
	page = c.post("/start", form)
	mustNotContain(t, page, `id="sample-note"`, "synthetic sample learner, not your data")
	mustContain(t, c.saved(), `"evidence": "done 177"`)
	if p := c.get("/"); p != c.get("/") || between(t, p, `id="goal-title"`, `class="hero-card"`) == "" {
		t.Fatal("page not stable")
	}
	mustNotContain(t, c.get("/"), `id="sample-note"`)

	// A pristine sample can be cleared, opening an empty starting point and
	// leaving the own-goal text blank. Repeating the stale action is refused.
	c.post("/reset", nil)
	page = c.post("/sample/own", nil)
	mustContain(t, page, "Sample cleared.", `<details class="pop start" id="start" open>`)
	mustNotContain(t, page, `id="sample-note"`)
	goal := page
	mustContain(t, goal, `placeholder="For example: Deploy my first app to Kubernetes" autofocus></textarea>`)
	before = c.saved()
	c.post("/sample/own", nil)
	if c.saved() != before {
		t.Fatal("repeated make-own changed state")
	}

	// An own goal on an otherwise untouched sample also ends it.
	c.post("/reset", nil)
	mustContain(t, c.get("/"), `id="sample-note"`)
	page = c.post("/goal/custom", url.Values{"text": {"Build a small Flask app"}, "skill": {"58"}, "level_58": {"2"}})
	mustNotContain(t, page, `id="sample-note"`)
}
