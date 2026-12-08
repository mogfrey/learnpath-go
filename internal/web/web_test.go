package web_test

import (
	"bytes"
	"fmt"
	"html"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"learnpath"
	"learnpath/internal/adviser"
	"learnpath/internal/skills"
	"learnpath/internal/store"
	"learnpath/internal/web"
)

type client struct {
	t     *testing.T
	srv   *httptest.Server
	c     *http.Client
	state string // path of the JSON state file
}

func newClient(t *testing.T) *client {
	t.Helper()
	g, err := skills.Parse(bytes.NewReader(learnpath.SkillsJSON))
	if err != nil {
		t.Fatal(err)
	}
	lim := adviser.DefaultLimits
	lim.Timeout = 50 * time.Millisecond
	state := filepath.Join(t.TempDir(), "state.json")
	h, err := web.New(g, store.New(state),
		web.WithLimits(lim),
		web.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
		web.WithClock(func() time.Time { return time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC) }),
	)
	if err != nil {
		t.Fatal(err)
	}
	srv := &httptest.Server{URL: "http://localhost"}
	return &client{t: t, srv: srv, c: &http.Client{Transport: handlerTransport{h}}, state: state}
}

type handlerTransport struct{ handler http.Handler }

func (tr handlerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	w := httptest.NewRecorder()
	tr.handler.ServeHTTP(w, r)
	resp := w.Result()
	resp.Request = r
	return resp, nil
}

// post submits a form, follows the redirect and returns the page body.
func (c *client) post(path string, form url.Values) string {
	c.t.Helper()
	resp, err := c.c.PostForm(c.srv.URL+path, form)
	if err != nil {
		c.t.Fatal(err)
	}
	return c.body(resp)
}

// location posts a form without following the redirect and returns where
// it points.
func (c *client) location(path string, form url.Values) string {
	c.t.Helper()
	nc := *c.c
	nc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := nc.PostForm(c.srv.URL+path, form)
	if err != nil {
		c.t.Fatal(err)
	}
	resp.Body.Close()
	return resp.Header.Get("Location")
}

var (
	formActionRE  = regexp.MustCompile(`^<form method="post" action="([^"]+)"`)
	hiddenInputRE = regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)">`)
)

// submit posts the rendered form that contains marker the way a browser
// would: to its own action, with its hidden fields plus the fields in
// extra (what the learner typed or the button pressed). It proves the
// controls on the page are wired to real routes and values.
func (c *client) submit(page, marker string, extra url.Values) string {
	c.t.Helper()
	i := strings.Index(page, marker)
	if i < 0 {
		c.t.Fatalf("no control %q on the page", marker)
	}
	start := strings.LastIndex(page[:i], "<form ")
	end := strings.Index(page[i:], "</form>")
	if start < 0 || end < 0 {
		c.t.Fatalf("control %q is not inside a form", marker)
	}
	return c.postForm(page[start:i+end], extra)
}

// submitByID posts the form with the given id, as a button outside it with
// form="<id>" does.
func (c *client) submitByID(page, id string) string {
	c.t.Helper()
	i := strings.Index(page, ` id="`+id+`"`)
	if i < 0 {
		c.t.Fatalf("no form with id %q", id)
	}
	start := strings.LastIndex(page[:i], "<form ")
	end := strings.Index(page[i:], "</form>")
	return c.postForm(page[start:i+end], nil)
}

func (c *client) postForm(form string, extra url.Values) string {
	c.t.Helper()
	m := formActionRE.FindStringSubmatch(form)
	if m == nil {
		c.t.Fatalf("not a POST form: %.80s", form)
	}
	vals := url.Values{}
	for _, h := range hiddenInputRE.FindAllStringSubmatch(form, -1) {
		vals.Add(html.UnescapeString(h[1]), html.UnescapeString(h[2]))
	}
	for k, v := range extra {
		vals[k] = v
	}
	return c.post(html.UnescapeString(m[1]), vals)
}

func (c *client) get(path string) string {
	c.t.Helper()
	resp, err := c.c.Get(c.srv.URL + path)
	if err != nil {
		c.t.Fatal(err)
	}
	return c.body(resp)
}

func (c *client) body(resp *http.Response) string {
	c.t.Helper()
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		c.t.Fatalf("%s %s: status %d: %s", resp.Request.Method, resp.Request.URL, resp.StatusCode, b)
	}
	return string(b)
}

func mustContain(t *testing.T, body string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(body, w) {
			t.Errorf("page does not contain %q", w)
		}
	}
}

func mustNotContain(t *testing.T, body string, bans ...string) {
	t.Helper()
	for _, b := range bans {
		if strings.Contains(body, b) {
			t.Errorf("page contains %q", b)
		}
	}
}

// between returns the part of page from the start marker to the end marker.
func between(t *testing.T, page, start, end string) string {
	t.Helper()
	_, rest, ok := strings.Cut(page, start)
	if !ok {
		t.Fatalf("%q not found", start)
	}
	block, _, _ := strings.Cut(rest, end)
	return block
}

// inOrder fails unless each marker appears in page after the previous one.
func inOrder(t *testing.T, page string, markers ...string) {
	t.Helper()
	at := 0
	for _, m := range markers {
		i := strings.Index(page[at:], m)
		if i < 0 {
			t.Fatalf("%q missing or out of order (expected after offset %d)", m, at)
		}
		at += i + len(m)
	}
}

// stepBlock returns the roadmap entry for one skill.
func stepBlock(t *testing.T, page string, skillID string) string {
	t.Helper()
	_, rest, ok := strings.Cut(page, `id="step-`+skillID+`"`)
	if !ok {
		t.Fatalf("no roadmap entry for skill %s", skillID)
	}
	block, _, _ := strings.Cut(rest, "</li>")
	return block
}

// progress returns the roadmap's milestone count line.
func progress(t *testing.T, page string) string {
	t.Helper()
	return between(t, page, `id="roadmap-count">`, "</p>")
}

// current returns the current milestone card.
func current(t *testing.T, page string) string {
	t.Helper()
	return between(t, page, `<article id="current"`, "</article>")
}

// titleHTML is the goal heading as rendered: the title is the link that
// opens the "Change goal" dialog.
func titleHTML(title string) string {
	return `<h1 id="goal-title"><a class="goal-link" id="describe" href="/?goal=edit#goal-dialog">` + title + ` <span class="goal-pen">`
}

var readyCountRE = regexp.MustCompile(`id="ready-count">(\d+) of (\d+) skills ready`)

// readyCount returns the readiness strip's "N of M skills ready".
func readyCount(t *testing.T, page string) (int, int) {
	t.Helper()
	m := readyCountRE.FindStringSubmatch(page)
	if m == nil {
		t.Fatal("no readiness count on the page")
	}
	n, _ := strconv.Atoi(m[1])
	total, _ := strconv.Atoi(m[2])
	return n, total
}

// readyItem returns one skill's line in the readiness details.
func readyItem(t *testing.T, page, skillID string) string {
	t.Helper()
	return between(t, page, `id="ready-`+skillID+`"`, "</li>")
}

func complete(c *client, id string) string {
	c.t.Helper()
	return c.post("/steps/"+id+"/complete", url.Values{"evidence": {"done " + id}, "confirm": {"yes"}})
}

// saved returns the raw state file.
func (c *client) saved() string {
	c.t.Helper()
	b, err := os.ReadFile(c.state)
	if err != nil {
		c.t.Fatal(err)
	}
	return string(b)
}

// declared reports the saved level of a declared skill, 0 when absent.
func (c *client) declared(id int) int {
	c.t.Helper()
	m := regexp.MustCompile(`"skill_id": ` + strconv.Itoa(id) + `,\s+"level": (\d)`).FindStringSubmatch(between(c.t, c.saved(), `"skills"`, "]"))
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

// TestHeroFlow walks the demo scenario through the HTTP interface.
func TestHeroFlow(t *testing.T) {
	c := newClient(t)

	// 1-2. Sample profile and gap: Kubernetes plus its graph parent DevOps.
	page := c.get("/")
	mustContain(t, page,
		"Run my containers on Kubernetes",
		"Kubernetes sits under DevOps in the skill graph",
		"Locked until you finish: DevOps",
		"SIMULATED: fixture text, no model called",
	)
	mustContain(t, current(t, c.get("/?tip=1")), "AI tip (simulated)")

	// Kubernetes cannot be completed before DevOps.
	page = c.post("/steps/88/complete", url.Values{"evidence": {"pods up"}, "confirm": {"yes"}})
	mustContain(t, page, "finish DevOps first")

	// 3-4. Complete the first step.
	page = c.post("/steps/177/complete", url.Values{"evidence": {"delivery diagram"}, "confirm": {"yes"}})
	mustContain(t, page, "Milestone finished. DevOps now meets this goal: 3 of 4 skills ready.")
	mustContain(t, progress(t, page), "1 of 2 milestones done")

	// Change the goal; earned progress is kept and shown in the roadmap.
	page = c.post("/goal", url.Values{"goal_id": {"platform-role"}})
	mustContain(t, page, "New roadmap ready. 1 finished milestone carried over.",
		"earned under Run my containers on Kubernetes")
	mustContain(t, progress(t, page), "1 of 6 milestones done")
	mustContain(t, stepBlock(t, page, "177"), "Done", "Carried over from Run my containers on Kubernetes")
	for _, id := range []string{"152", "1183", "134", "97"} {
		mustContain(t, stepBlock(t, page, id), "Upcoming")
	}

	// 5. Simulated AI failure: visible, and the graph-based next step remains.
	page = c.post("/ai", url.Values{"mode": {"outage"}})
	mustContain(t, page,
		"AI adviser failed",
		"503 Service Unavailable",
		"Next step from the skill graph:</b> Kubernetes",
	)
	mustContain(t, progress(t, page), "1 of 6 milestones done")
	page = c.get("/?tip=1")
	mustContain(t, current(t, page), "Tips aren’t available right now (simulated failure).", "Your next action is the same", "the task and evidence check above")
	mustNotContain(t, page, `class="tip-box"`)

	page = c.post("/ai", url.Values{"mode": {"timeout"}})
	mustContain(t, page, "timed out", "Next step from the skill graph:</b> Kubernetes")

	page = c.post("/ai", url.Values{"mode": {"off"}})
	mustContain(t, page, "Adviser off")

	// State survives a fresh GET (persisted to the JSON file).
	mustContain(t, c.get("/"), "Platform engineer", "delivery diagram")
}

// TestRoadmapStates checks the text states of the milestones and where a
// rejected completion is reported.
func TestRoadmapStates(t *testing.T) {
	c := newClient(t)

	page := c.get("/")
	mustContain(t, stepBlock(t, page, "177"), `id="current"`, "Next · milestone 1 of 2", `action="/steps/177/complete"`)
	mustContain(t, stepBlock(t, page, "88"), "Upcoming", "builds on DevOps", "Locked until you finish: DevOps")
	mustNotContain(t, stepBlock(t, page, "88"), `action="/steps/88/complete"`) // locked

	// A rejected completion is reported on the current milestone, beside
	// its evidence form, and the redirect returns to the roadmap.
	if loc := c.location("/steps/177/complete", url.Values{"evidence": {"diagram"}}); !strings.Contains(loc, "open=roadmap") || !strings.HasSuffix(loc, "#roadmap") {
		t.Errorf("rejected completion redirect = %q", loc)
	}
	page = c.post("/steps/177/complete", url.Values{"evidence": {"diagram"}})
	mustContain(t, stepBlock(t, page, "177"), `role="alert">invalid input: confirm that the pass check`, `name="evidence"`)

	page = c.post("/steps/177/complete", url.Values{"evidence": {"delivery diagram"}, "confirm": {"yes"}})
	mustContain(t, stepBlock(t, page, "177"), "Done", "delivery diagram", `action="/steps/177/undo"`)
	mustContain(t, stepBlock(t, page, "88"), `id="current"`)

	page = c.post("/goal", url.Values{"goal_id": {"platform-role"}})
	mustContain(t, stepBlock(t, page, "177"), "Done")

	page = c.post("/steps/88/complete", url.Values{"evidence": {"pods up"}, "confirm": {"yes"}})
	mustContain(t, stepBlock(t, page, "88"), "Done")
}

// TestRoadmapProgress checks the computed progress: the count line and its
// progress bar (the only progress indicator), one current milestone,
// carried-over badges and the goal flag. Adviser status never touches it.
func TestRoadmapProgress(t *testing.T) {
	check := func(page string, done, total int, nextID string) {
		t.Helper()
		mustContain(t, progress(t, page), fmt.Sprintf("%d of %d milestones done", done, total))
		mustContain(t, between(t, page, `<div class="roadmap-progress">`, "</div>"),
			fmt.Sprintf(`<progress id="roadmap-bar" class="bar" max="%d" value="%d" aria-labelledby="roadmap-count">%d of %d</progress>`, total, done, done, total))
		if strings.Contains(page, `class="dash`) {
			t.Error("the old card dashes duplicate the roadmap progress bar")
		}
		if n := strings.Count(page, `class="ms is-done"`); n != done {
			t.Errorf("%d done milestones, want %d", n, done)
		}
		if n := strings.Count(page, `<li id="step-`); n != total {
			t.Errorf("%d milestones, want %d", n, total)
		}
		if n := strings.Count(page, `id="current"`); nextID == "" && n != 0 || nextID != "" && n != 1 {
			t.Errorf("%d current milestones, want next %q", n, nextID)
		}
		if nextID == "" {
			return
		}
		mustContain(t, stepBlock(t, page, nextID), `id="current"`)
		mustNotContain(t, progress(t, page), "Adviser", "adviser", "simulated")
	}

	c := newClient(t)
	check(c.get("/"), 0, 2, "177")
	page := complete(c, "177")
	check(page, 1, 2, "88")
	page = c.post("/goal", url.Values{"goal_id": {"platform-role"}})
	check(page, 1, 6, "88")
	if n := strings.Count(page, `class="tag tag-carried">Carried over`); n != 1 {
		t.Errorf("%d carried-over milestones, want 1", n)
	}

	// A failing adviser does not touch the progress; its state lives in
	// the tucked-away panel, still labelled as simulated.
	page = c.post("/ai", url.Values{"mode": {"outage"}})
	check(page, 1, 6, "88")
	mustContain(t, between(t, page, `id="ai"`, "</details>"), "AI adviser failed", "simulated outage")
	c.post("/ai", url.Values{"mode": {"fixture"}})

	c.post("/goal", url.Values{"goal_id": {"k8s-stack"}})
	page = complete(c, "88")
	check(page, 2, 2, "")
	mustContain(t, page, "Milestone finished. Every milestone for this goal is done.",
		"Goal reached: Run my containers on Kubernetes")
	// With nothing current, the notice sits by the goal flag.
	mustContain(t, between(t, page, `id="finish"`, "</li>"), `class="notice ok"`)
}

// TestGoalFirstLayout checks the reference hierarchy: one centred column
// with the goal, the Starting point menu, readiness, the roadmap, then the
// record and the tip details, every secondary control collapsed, no
// sidebar, judge controls, invented time metric or script.
func TestGoalFirstLayout(t *testing.T) {
	c := newClient(t)
	page := c.get("/")
	mustContain(t, page, "family=Fraunces", "family=IBM+Plex+Sans", "family=IBM+Plex+Mono",
		`<a class="skip" href="#main">`, `<header class="topbar">`, `<main id="main" class="col">`,
		`<p class="eyebrow">Your goal</p>`, titleHTML("Run my containers on Kubernetes"),
		`<span class="sr-only"> (change goal)</span></span></a></h1>`,
		`<p class="goal-sub">Say it in your own words. Change it any time: finished milestones carry over.</p>`,
		`<h2 id="roadmap-title">Your roadmap</h2>`)
	// First visit: the example callout says whose starting point this is;
	// it goes once the learner changes their skills (see TestSampleCallout).
	mustContain(t, page, `id="sample-note" aria-labelledby="sample-head"`, "This is a sample plan", "Nothing here is your data.")
	mustNotContain(t, c.post("/skills", url.Values{"skill_id": {"177"}, "level": {"1"}}), `id="sample-note"`)
	page = c.post("/reset", nil)
	mustContain(t, page, `id="sample-note"`)
	inOrder(t, page, `class="topbar"`, `class="brand"`, `<details class="pop account">`, `class="avatar"`,
		`id="goal-title"`, `id="describe"`, `<details class="pop start" id="start">`, "Starting point",
		`<details class="ready" id="gap">`, `id="roadmap"`, `id="step-177"`, `id="current"`, `id="step-88"`,
		`id="finish"`, `<details id="record" class="quiet-fold">`, `<details id="ai" class="quiet-fold">`)
	mustContain(t, page, `aria-label="Account and tip settings">SL</summary>`) // from the saved name
	mustNotContain(t, page, "<script", "onclick", "<aside", "judge", "Judge", " h to go", "hours",
		`ms-row" open`, `class="kpi"`, `class="snapshot"`)

	// One primary action on the roadmap: the current milestone's.
	if n := strings.Count(between(t, page, `id="roadmap"`, "</section>"), "btn primary"); n != 1 {
		t.Errorf("roadmap has %d primary buttons, want 1", n)
	}
	// The record counts real completions and lists them once opened.
	mustContain(t, page, "Learning record · 0 finished milestones kept across goals", "Finished milestones will be listed here.")
	page = c.submit(page, `action="/steps/177/complete"`, url.Values{"evidence": {"diagram"}, "confirm": {"yes"}})
	rec := between(t, page, `id="record"`, "</details>")
	mustContain(t, rec, "Learning record · 1 finished milestone kept across goals", "DevOps · beginner", "“diagram”", "In this roadmap")
}

// TestCollapsedControls checks that every secondary control is a closed
// native disclosure until asked for, and that each ?open= value (used by
// redirects and menu links) opens exactly its own.
func TestCollapsedControls(t *testing.T) {
	c := newClient(t)
	folds := map[string]string{
		"start":  `<details class="pop start" id="start"`,
		"gap":    `<details class="ready" id="gap"`,
		"record": `<details id="record" class="quiet-fold"`,
		"ai":     `<details id="ai" class="quiet-fold"`,
	}
	page := c.get("/")
	for name, marker := range folds {
		mustContain(t, page, marker+">")
		if strings.Contains(page, marker+" open>") {
			t.Errorf("%s open on a plain GET", name)
		}
	}
	mustContain(t, page, `<details class="pop account">`)
	// The tip is not shown until asked for.
	mustNotContain(t, current(t, page), `class="tip-box"`, `class="tip-fail"`)
	mustContain(t, current(t, page), `<a class="tip-btn" href="/?tip=1#current">`, "Get a tip", "· simulated")

	for name, marker := range folds {
		page := c.get("/?open=" + name)
		mustContain(t, page, marker+" open>")
		for other, m := range folds {
			if other != name && strings.Contains(page, m+" open>") {
				t.Errorf("?open=%s also opened %s", name, other)
			}
		}
	}
	// The account menu links to the tucked-away views.
	menu := between(t, page, `<details class="pop account">`, "</details>")
	mustContain(t, menu, `href="/?edit=skills"`, `href="/?open=record#record"`, `href="/?open=ai#ai"`, `action="/reset"`)
}

// TestRoadmapLayout checks the connected roadmap: one current milestone with
// task, success check, evidence and one primary action, and quiet closed
// rows for the rest with their prerequisites one click away.
func TestRoadmapLayout(t *testing.T) {
	c := newClient(t)
	page := c.get("/")

	for _, id := range []string{"177", "88"} {
		mustContain(t, stepBlock(t, page, id), `class="rail"`, `class="dot-col"`)
	}
	mustContain(t, stepBlock(t, page, "177"), `class="dot dot-now"`)
	mustContain(t, stepBlock(t, page, "88"), `class="dot dot-todo"`)

	// Goal skills the declared profile already meets head the path as
	// covered, with no milestone of their own and no invented savings.
	cov := between(t, page, `id="covered"`, "</ul>")
	inOrder(t, page, `id="roadmap"`, `id="covered"`, `id="step-177"`)
	mustContain(t, cov, "No milestone needed, thanks to what you already know",
		`<span class="covered-name">Docker</span> <span class="muted small">· you know it at intermediate</span>`,
		`<span class="covered-name">Linux</span> <span class="muted small">· you know it at intermediate; this goal needs beginner</span>`)
	mustNotContain(t, cov, "saved", "skip")
	for _, id := range []string{"13", "204"} {
		mustNotContain(t, page, `id="step-`+id+`"`)
	}

	// The current milestone leads with its outcome and why it is next, then
	// one task and one evidence check, then the evidence form with one main
	// action; nothing before the form hides. Skill and level metadata are
	// folded away after it.
	cur := current(t, page)
	inOrder(t, cur, `class="now-label">Next · milestone 1 of 2`, `<span class="ex-src" id="ex-src">Built-in exercise</span>`,
		`id="now-title" class="now-title">Map how your Docker app gets to production`,
		`<span class="strong">Why this step: </span>Kubernetes builds on DevOps in the skill graph, so this comes first.`,
		"Your task", "Evidence check", "It worked when: ",
		`action="/steps/177/complete"`, `name="evidence"`, `name="confirm" value="yes" required`,
		`class="btn primary go">Finish milestone`, "Get a tip",
		`<details class="now-meta">`, "DevOps · none → beginner · built-in exercise from the hand-written starter set</p>", "Required because Kubernetes sits under DevOps in the skill graph.")
	if strings.Contains(between(t, cur, `id="now-title"`, `class="now-form"`), "<details") {
		t.Error("current milestone hides its task or success check")
	}
	if n := strings.Count(cur, "btn primary"); n != 1 {
		t.Errorf("current milestone has %d primary actions, want 1", n)
	}
	if n := strings.Count(page, `action="/steps/177/complete"`); n != 1 {
		t.Errorf("current milestone form rendered %d times, want 1", n)
	}

	// Other milestones are closed rows: the outcome, a tag and a state in
	// the summary; the skill, prerequisites, task and check when opened.
	upcoming := stepBlock(t, page, "88")
	inOrder(t, upcoming, `<details class="ms-row">`, "<summary>", `class="row-title">Deploy your app on a local Kubernetes cluster`,
		`class="tag tag-gap">Fills a gap`, "Upcoming", "</summary>",
		"Kubernetes · none → intermediate · builds on DevOps", "Locked until you finish: DevOps", "Task", "Success check")
	if n := strings.Count(page, `id="current"`); n != 1 {
		t.Errorf("%d current milestones, want 1", n)
	}

	// Completed steps read as completed on the path.
	page = complete(c, "177")
	mustContain(t, stepBlock(t, page, "177"), `class="ms is-done"`, `class="dot dot-done"`, "DevOps · none → beginner", "Done")
	mustContain(t, stepBlock(t, page, "88"), `id="current"`)

	// After the Platform engineer replan and a simulated outage, the
	// current milestone still shows its graph exercise; asking for a tip
	// says tips are down and points to the task and check.
	c.post("/goal", url.Values{"goal_id": {"platform-role"}})
	c.post("/ai", url.Values{"mode": {"outage"}})
	page = c.get("/?tip=1")
	mustContain(t, stepBlock(t, page, "88"), `id="current"`, "Evidence check",
		"Why this step: </span>Your goal needs Kubernetes at intermediate level; this closes that gap.",
		"Tips aren’t available right now (simulated failure).", "Simulated adviser: simulated outage", "builds on DevOps", `href="/?tip=1#current">Try again`)
	mustContain(t, stepBlock(t, page, "177"), "Done", `class="tag tag-carried">Carried over`)
	mustContain(t, progress(t, page), "1 of 6 milestones done")
}

// readyChips counts the readiness chips in each state that has any.
func readyChips(t *testing.T, page string) map[string]int {
	t.Helper()
	strip := between(t, page, `id="ready-chips">`, "</summary>")
	out := map[string]int{}
	for _, state := range []string{"is-known", "is-earned", "is-partial", "is-none"} {
		if n := strings.Count(strip, `class="chip `+state+`"`); n > 0 {
			out[state] = n
		}
	}
	return out
}

// TestReadiness checks the readiness strip and its details: counts and
// chips come from the analysis, ready skills say whether they were known
// or earned, a finished milestone readies its skill, a goal change
// recomputes it, and gap edits round-trip inside it.
func TestReadiness(t *testing.T) {
	c := newClient(t)
	page := c.get("/")
	if n, total := readyCount(t, page); n != 2 || total != 4 {
		t.Fatalf("readiness %d of %d, want 2 of 4", n, total)
	}
	if got, want := readyChips(t, page), map[string]int{"is-known": 2, "is-none": 2}; !maps.Equal(got, want) {
		t.Errorf("chips %v, want %v", got, want)
	}
	mustContain(t, readyItem(t, page, "13"), "Docker</span>", "· ready, from your experience (Intermediate)")
	mustContain(t, readyItem(t, page, "177"), "· not started, needs Beginner — reached with “Map how your Docker app gets to production”",
		"Kubernetes sits under DevOps in the skill graph") // why DevOps is required
	mustContain(t, readyItem(t, page, "88"), `goal &#34;Run my containers on Kubernetes&#34; needs Kubernetes`, `action="/targets/88/exclude"`)
	mustContain(t, between(t, page, `id="gap"`, "</details>"), `action="/targets"`, "Add to this goal")

	// An actual milestone fills its skill.
	page = complete(c, "177")
	if n, _ := readyCount(t, page); n != 3 {
		t.Errorf("after DevOps, %d skills ready, want 3", n)
	}
	mustContain(t, readyItem(t, page, "177"), "· ready, earned by a finished milestone (Beginner)")
	mustContain(t, between(t, page, `id="ready-177"`, "</li>"), `class="rdot is-ready"`)
	if got, want := readyChips(t, page), map[string]int{"is-known": 2, "is-earned": 1, "is-none": 1}; !maps.Equal(got, want) {
		t.Errorf("after DevOps, chips %v, want %v", got, want)
	}
	mustContain(t, between(t, page, `id="ready-chips">`, "</summary>"), `DevOps <span class="chip-note">earned</span>`)

	// A goal change recomputes it; the earned skill still counts as earned.
	page = c.post("/goal", url.Values{"goal_id": {"platform-role"}})
	n, total := readyCount(t, page)
	chips := readyChips(t, page)
	if chips["is-known"]+chips["is-earned"] != n || total <= n || chips["is-earned"] != 1 {
		t.Errorf("readiness %d of %d with chips %v", n, total, chips)
	}
	mustContain(t, readyItem(t, page, "177"), "· ready, earned by a finished milestone (Beginner)")
	mustContain(t, readyItem(t, page, "88"), "needs Intermediate")

	// A gap edit returns with the details open.
	if loc := c.location("/targets/134/exclude", nil); !strings.Contains(loc, "open=gap") || !strings.HasSuffix(loc, "#gap") {
		t.Errorf("gap edit redirect = %q, want open=gap and #gap", loc)
	}
	page = c.get("/?open=gap")
	mustContain(t, page, `<details class="ready" id="gap" open>`, "You removed 1 from this goal: Grafana", `action="/targets/134/include"`)
	if strings.Contains(page, `id="ready-134"`) {
		t.Error("removed skill still in the readiness strip")
	}
	if _, after := readyCount(t, page); after != total-1 {
		t.Errorf("readiness total %d after removing one, want %d", after, total-1)
	}

	// Empty and full: forget every known skill, then declare everything.
	c = newClient(t)
	c.post("/skills/13/remove", nil)
	page = c.post("/skills/204/remove", nil)
	if n, total := readyCount(t, page); n != 0 || total != 4 {
		t.Errorf("readiness %d of %d, want 0 of 4", n, total)
	}
	c = newClient(t)
	c.post("/skills", url.Values{"skill_id": {"177"}, "level": {"1"}})
	page = c.post("/skills", url.Values{"skill_id": {"88"}, "level": {"2"}})
	if n, total := readyCount(t, page); n != 4 || total != 4 {
		t.Errorf("readiness %d of %d, want 4 of 4", n, total)
	}
	mustContain(t, page, "Already covered: Run my containers on Kubernetes")
	mustNotContain(t, page, `id="current"`)
}

var (
	checkedRE  = regexp.MustCompile(`<input type="checkbox"[^>]* name="known" value="(\d+)" checked>`)
	selectRE   = regexp.MustCompile(`(?s)<select [^>]*name="(level_\d+|add_level|add_id)"[^>]*>(.*?)</select>`)
	selectedRE = regexp.MustCompile(`<option value="([^"]*)"[^>]*selected>`)
	inputRE    = regexp.MustCompile(`<input name="(name|years)"[^>]* value="([^"]*)"`)
)

// formValues returns what a browser would post from a rendered form left
// as it is: hidden fields, text inputs, ticked boxes and selected options.
func formValues(f string) url.Values {
	vals := url.Values{}
	for _, h := range hiddenInputRE.FindAllStringSubmatch(f, -1) {
		vals.Add(h[1], html.UnescapeString(h[2]))
	}
	for _, m := range inputRE.FindAllStringSubmatch(f, -1) {
		vals.Set(m[1], html.UnescapeString(m[2]))
	}
	for _, m := range checkedRE.FindAllStringSubmatch(f, -1) {
		vals.Add("known", m[1])
	}
	for _, m := range selectRE.FindAllStringSubmatch(f, -1) {
		if sel := selectedRE.FindStringSubmatch(m[2]); sel != nil {
			vals.Set(m[1], sel[1])
		}
	}
	return vals
}

// dialogForm returns the full skills editor's form as rendered.
func dialogForm(t *testing.T, page string) url.Values {
	t.Helper()
	d := between(t, page, `id="skills-dialog"`, "</section>")
	return formValues(between(t, d, `action="/skills/edit"`, "</form>"))
}

// startForm returns the Starting point menu's form as rendered.
func startForm(t *testing.T, page string) url.Values {
	t.Helper()
	return formValues(between(t, page, `action="/start"`, "</form>"))
}

// TestStartingPointMenu checks the compact Starting point menu: its summary,
// goal-filtered rows, one atomic save that updates the gap and roadmap, and
// that skills outside the goal are kept through any save.
func TestStartingPointMenu(t *testing.T) {
	c := newClient(t)
	page := c.get("/")
	trigger := between(t, page, `class="start-trigger"`, "</summary>")
	inOrder(t, trigger, `class="start-label">Starting point · Sample learner · 4 yrs`,
		`<span class="chip is-known"><span class="strong">Docker</span> <span class="muted">Intermediate</span></span>`,
		`<span class="strong">Linux</span>`, `<span class="strong">Git</span> <span class="muted">Advanced</span>`,
		`<span class="strong">Bash</span> <span class="muted">Beginner</span>`, "Describe or edit")
	mustNotContain(t, trigger, "is-more")

	// Plain language leads the open menu; name and years come after.
	menu := between(t, page, `id="start"`, "</form>")
	inOrder(t, menu, "What do you already know?", `name="about"`, "Suggest skills", `name="name"`, `name="years"`)

	// Only this goal's skills are rows; the others are named, untouched.
	for _, id := range []string{"13", "204", "177", "88"} {
		mustContain(t, menu, `<input type="hidden" name="row" value="`+id+`">`)
	}
	for _, id := range []string{"233", "97"} {
		mustNotContain(t, menu, `name="row" value="`+id+`"`)
	}
	mustContain(t, menu, "Also saved for other goals: Git, Bash.", `<option value="2" selected>Intermediate</option>`, "Save profile")
	if f := startForm(t, page); !slices.Equal(f["known"], []string{"13", "204"}) || f.Get("level_177") != "1" {
		t.Errorf("rendered menu form = %v", f)
	}

	// Save: rename, change years, tick DevOps at the level the goal needs.
	f := startForm(t, page)
	f.Set("name", "Sam Rivera")
	f.Set("years", "1")
	f.Add("known", "177")
	page = c.post("/start", f)
	mustContain(t, page, "Profile saved. Readiness went from 2 to 3 of 4 skills. 1 milestone no longer needed.",
		`class="start-label">Starting point · Sam Rivera · 1 yr</span>`)
	if strings.Contains(page, `id="step-177"`) {
		t.Error("declared DevOps is still a milestone")
	}
	// The roadmap shows it as covered by what the learner knows.
	mustContain(t, between(t, page, `id="covered"`, "</ul>"), `<span class="covered-name">DevOps</span>`)
	if n, _ := readyCount(t, page); n != 3 {
		t.Errorf("readiness %d after declaring DevOps, want 3", n)
	}
	mustContain(t, stepBlock(t, page, "88"), `id="current"`)
	if c.declared(233) != 3 || c.declared(97) != 1 {
		t.Errorf("hidden skills changed: Git %d, Bash %d", c.declared(233), c.declared(97))
	}

	// Untick Docker: it leaves readiness and becomes a milestone.
	f = startForm(t, page)
	f["known"] = slices.DeleteFunc(f["known"], func(v string) bool { return v == "13" })
	page = c.post("/start", f)
	mustContain(t, page, "Profile saved. Readiness went from 3 to 2 of 4 skills. 1 milestone added.")
	mustContain(t, stepBlock(t, page, "13"), "Docker")
	if c.declared(13) != 0 || c.declared(233) != 3 || c.declared(97) != 1 {
		t.Error("untick removed the wrong skills")
	}

	// Under another goal the rows change, and saving them keeps the
	// skills that are hidden there (Linux and Bash).
	c.post("/goal", url.Values{"goal_id": {"go-api-project"}})
	page = c.get("/")
	menu = between(t, page, `id="start"`, "</form>")
	mustContain(t, menu, `name="row" value="233"`, "Also saved for other goals:", "Linux", "Bash")
	f = startForm(t, page)
	f["known"] = slices.DeleteFunc(f["known"], func(v string) bool { return v == "233" })
	c.post("/start", f)
	if c.declared(233) != 0 || c.declared(204) != 2 || c.declared(97) != 1 || c.declared(177) != 1 {
		t.Errorf("goal-filtered save: Git %d, Linux %d, Bash %d, DevOps %d", c.declared(233), c.declared(204), c.declared(97), c.declared(177))
	}

	// An invalid save changes nothing and reopens the menu with the error.
	before := c.saved()
	f = startForm(t, c.get("/"))
	f.Set("years", "many")
	page = c.post("/start", f)
	mustContain(t, between(t, page, `<details class="pop start" id="start" open>`, "</form>"), `role="alert">invalid input: years must be a number`)
	f.Set("years", "3")
	f.Add("known", "52")
	f.Set("level_52", "9")
	mustContain(t, c.post("/start", f), `role="alert">invalid input: level must be`)
	if c.saved() != before {
		t.Error("an invalid save changed state")
	}
}

// TestSkillsDialog opens the full skills editor, saves edits in one POST and
// checks they persist on refresh while cancel leaves state untouched.
func TestSkillsDialog(t *testing.T) {
	c := newClient(t)
	page := c.get("/")
	if strings.Contains(page, `id="skills-dialog"`) {
		t.Fatal("dialog open without being asked for")
	}
	mustContain(t, between(t, page, `id="start"`, "</form>"), `<a href="/?edit=skills">Edit all skills</a>`)

	// The dialog: title with the first name, every declared skill ticked at
	// its saved level, a goal suggestion unticked, add row, one Save.
	page = c.get("/?edit=skills")
	d := between(t, page, `id="skills-dialog"`, "</section>")
	mustContain(t, d, `role="dialog" aria-modal="true"`, "What does Sample already know?",
		`value="13" checked> <span>Docker</span>`, `value="97" checked> <span>Bash</span>`,
		`<option value="3" selected>advanced</option>`, // Git
		`<option value="" selected>Not added</option>`, // a suggestion
		`name="add_id"`, `href="/#start">Cancel</a>`, `aria-label="Close without saving"`)
	if n := strings.Count(d, `type="submit"`); n != 1 {
		t.Errorf("dialog has %d submit buttons, want one Save", n)
	}
	c.post("/profile", url.Values{"name": {"Sample learner"}, "years": {"4"}}) // create the state file
	before := c.saved()

	// Cancel is a plain link: following it changes nothing.
	page = c.get("/")
	if c.saved() != before || strings.Contains(page, `id="skills-dialog"`) {
		t.Error("cancel changed state or left the dialog open")
	}

	// Save: raise Docker, untick Bash, add Kubernetes as a beginner.
	form := dialogForm(t, c.get("/?edit=skills"))
	form.Set("level_13", "3")
	form["known"] = slices.DeleteFunc(form["known"], func(v string) bool { return v == "97" })
	form.Set("add_id", "88")
	form.Set("add_level", "1")
	page = c.post("/skills/edit", form)
	mustContain(t, page, "Skills saved.")
	if strings.Contains(page, `id="skills-dialog"`) {
		t.Error("dialog still open after save")
	}

	// Refresh: the edits persisted, the unedited skills and name are kept.
	if c.declared(13) != 3 || c.declared(204) != 2 || c.declared(233) != 3 || c.declared(88) != 1 || c.declared(97) != 0 {
		t.Errorf("saved levels: Docker %d, Linux %d, Git %d, Kubernetes %d, Bash %d",
			c.declared(13), c.declared(204), c.declared(233), c.declared(88), c.declared(97))
	}
	mustContain(t, readyItem(t, c.get("/"), "88"), "· Beginner, needs Intermediate")
	mustContain(t, c.saved(), `"name": "Sample learner"`)

	// An invalid level rejects the whole save and reopens the dialog.
	saved := c.saved()
	form = dialogForm(t, c.get("/?edit=skills"))
	form.Set("level_13", "9")
	page = c.post("/skills/edit", form)
	mustContain(t, page, `id="skills-dialog"`, `role="alert">invalid input: level must be`)
	if c.saved() != saved {
		t.Error("an invalid save changed state")
	}
}

func TestGapEditingAndProfile(t *testing.T) {
	c := newClient(t)

	page := c.post("/targets", url.Values{"skill_id": {"1491"}}) // Azure DevOps
	mustContain(t, page, "Added Azure DevOps to the gap", "Azure sits under DevOps", "you added Azure DevOps")

	page = c.post("/targets/88/exclude", nil)
	mustContain(t, page, "Removed Kubernetes from the gap", `action="/targets/88/include"`)

	page = c.post("/skills", url.Values{"skill_id": {"177"}, "level": {"2"}})
	mustContain(t, page, "Saved DevOps at intermediate level")

	page = c.post("/profile", url.Values{"name": {"Renamed learner"}, "years": {"7"}})
	mustContain(t, page, "Profile saved", `value="Renamed learner"`)
}

func TestValidationErrorsAreShown(t *testing.T) {
	c := newClient(t)
	tests := []struct {
		path string
		form url.Values
		want string
	}{
		{"/profile", url.Values{"name": {""}, "years": {"3"}}, "name must be"},
		{"/profile", url.Values{"name": {"x"}, "years": {"many"}}, "years must be a number"},
		{"/start", url.Values{"name": {""}, "years": {"3"}}, "name must be"},
		{"/skills", url.Values{"skill_id": {"999999"}, "level": {"1"}}, "unknown skill"},
		{"/goal", url.Values{"goal_id": {"nope"}}, "unknown goal"},
		{"/goal", url.Values{"goal_id": {"custom"}}, "unknown goal &#34;custom&#34;"}, // none saved yet
		{"/ai", url.Values{"mode": {"real-llm"}}, "unknown AI mode"},
		{"/steps/177/complete", url.Values{"evidence": {"x"}}, "confirm that the pass check"},
		{"/steps/abc/undo", nil, "bad skill id"},
	}
	for _, tc := range tests {
		t.Run(tc.path, func(t *testing.T) {
			mustContain(t, c.post(tc.path, tc.form), `role="alert">invalid input: `+tc.want)
		})
	}
}

// describeURL is the GET request that proposes a goal from free text.
func describeURL(text string) string { return "/?describe=" + url.QueryEscape(text) }

func confirmPanel(t *testing.T, page string) string {
	t.Helper()
	return between(t, page, `id="confirm"`, "</section>")
}

// TestDescribeGoalProposeAndConfirm describes a goal in free text, checks
// that proposing changes nothing, confirms an edited proposal, and checks
// that completed work carries across custom and preset goals both ways.
func TestDescribeGoalProposeAndConfirm(t *testing.T) {
	c := newClient(t)
	complete(c, "177") // DevOps, earned under the preset goal
	before := c.saved()

	text := "I use Docker daily and want to run it on K8s with Terraform"
	page := c.get(describeURL(text))
	mustContain(t, page, `id="goal-dialog" role="dialog" aria-modal="true"`)
	mustContain(t, confirmPanel(t, page), "Skills for “"+text+"”", `action="/goal/custom"`,
		`name="text" value="`+text+`"`,
		`name="skill" value="88" checked`, `matched “k8s”`, `name="level_88"`,
		`name="skill" value="152" checked`,
		`name="skill" value="13">`, "sounds like you already know it")

	// Proposing is read-only: same state file, same goal, no custom option.
	if c.saved() != before {
		t.Error("proposing a goal changed the saved state")
	}
	mustContain(t, page, titleHTML("Run my containers on Kubernetes"))
	if strings.Contains(page, `value="custom"`) {
		t.Error("custom goal offered before it was confirmed")
	}

	// Confirm with an edited level. Docker stays unticked, so it is no target.
	page = c.post("/goal/custom", url.Values{"text": {text}, "skill": {"88", "152"},
		"level_88": {"3"}, "level_152": {"1"}, "level_13": {"2"}})
	mustContain(t, page,
		"New roadmap ready. 1 finished milestone carried over.",
		titleHTML("Learn Kubernetes and Terraform"),
		`<h2 id="roadmap-title">Your roadmap</h2>`)
	mustContain(t, progress(t, page), "1 of 3 milestones done")
	if strings.Contains(page, `id="goal-dialog"`) {
		t.Error("the goal dialog stayed open after saving")
	}
	mustContain(t, c.get("/?goal=edit"), `>`+text+`</textarea>`,
		`href="/?preset=custom#goal-dialog" class="goal-chip is-picked" aria-current="true">Learn Kubernetes and Terraform`)
	mustContain(t, stepBlock(t, page, "177"), "Done", "Carried over from Run my containers on Kubernetes")
	mustContain(t, stepBlock(t, page, "88"), `id="current"`, "Kubernetes · none → advanced")
	mustContain(t, stepBlock(t, page, "152"), "Upcoming")
	if strings.Contains(page, `id="step-13"`) || strings.Contains(page, `id="confirm"`) {
		t.Error("unticked Docker became a milestone, or the proposal is still open")
	}
	mustContain(t, c.saved(), `"goal_id": "custom"`, `"custom_goal"`)

	// To a preset: DevOps still done, and the custom goal stays selectable.
	page = c.post("/goal", url.Values{"goal_id": {"platform-role"}})
	mustContain(t, progress(t, page), "1 of 6 milestones done")
	mustContain(t, c.get("/?goal=edit"), `href="/?preset=custom#goal-dialog" class="goal-chip">Learn Kubernetes and Terraform <span class="kind">your own</span>`)
	mustContain(t, stepBlock(t, page, "177"), "Done")

	// Back to the custom goal with its chip (preview, then build), then a
	// synthetic adviser failure: the plan and graph fallback stay; the
	// failure is labelled simulated.
	page = c.submit(c.get("/?preset=custom"), `class="btn primary">Build my roadmap`, nil)
	mustContain(t, page, titleHTML("Learn Kubernetes and Terraform"))
	mustContain(t, progress(t, page), "1 of 3 milestones done")
	page = c.post("/ai", url.Values{"mode": {"outage"}})
	mustContain(t, page, "AI adviser failed", "Next step from the skill graph:</b> Kubernetes")
	mustContain(t, progress(t, page), "1 of 3 milestones done")
	mustContain(t, stepBlock(t, c.get("/?tip=1"), "88"), `id="current"`, "Tips aren’t available right now (simulated failure).")
	page = c.post("/ai", url.Values{"mode": {"timeout"}})
	mustContain(t, page, "timed out", "Next step from the skill graph:</b> Kubernetes")
	c.post("/ai", url.Values{"mode": {"fixture"}})
	mustContain(t, stepBlock(t, c.get("/?tip=1"), "88"), "AI tip (simulated)")

	// Work earned under the custom goal carries into a preset.
	complete(c, "88")
	page = complete(c, "152")
	mustContain(t, progress(t, page), "3 of 3 milestones done")
	mustContain(t, page, "Goal reached: Learn Kubernetes and Terraform")
	page = c.post("/goal", url.Values{"goal_id": {"platform-role"}})
	mustContain(t, progress(t, page), "3 of 6 milestones done")
	mustContain(t, page, "earned under Learn Kubernetes and Terraform")
	mustContain(t, stepBlock(t, page, "152"), "Done", "Carried over from Learn Kubernetes and Terraform")
	mustContain(t, stepBlock(t, page, "88"), "Done")
}

// Skills edits must retain earned evidence even when the declared level hides a step.
func TestSkillsEditPreservesCompletionRecord(t *testing.T) {
	c := newClient(t)
	complete(c, "177")
	before := c.saved()
	form := dialogForm(t, c.get("/?edit=skills"))
	form.Set("add_id", "177")
	form.Set("add_level", "3")
	c.post("/skills/edit", form)
	page := c.get("/")
	mustContain(t, between(t, page, `id="record"`, "</details>"), "Kept for other goals", "DevOps", "done 177")
	if !strings.Contains(c.saved(), `"completed"`) || !strings.Contains(before, `"completed"`) {
		t.Fatal("skills edit erased completion")
	}
	form = dialogForm(t, c.get("/?edit=skills"))
	form["known"] = slices.DeleteFunc(form["known"], func(v string) bool { return v == "177" })
	c.post("/skills/edit", form)
	mustContain(t, stepBlock(t, c.get("/"), "177"), "Done")
}

// TestGoalDialogPreviewAndCommit drives the "Change goal" modal: opening it,
// goal chips, unknown presets, and "Update preview" are GETs that leave
// the saved state alone; "Build my roadmap" commits and keeps credit.
func TestGoalDialogPreviewAndCommit(t *testing.T) {
	c := newClient(t)
	c.post("/profile", url.Values{"name": {"Sam Rivera"}, "years": {"4"}})
	complete(c, "177") // DevOps, earned under the preset goal
	before := c.saved()
	dialog := func(page string) string { return between(t, page, `id="goal-dialog"`, "</section>\n</div>") }
	preview := func(page string) string { return between(t, page, `id="goal-preview"`, "</p>") }

	// Opening prefills and previews the current goal without saving.
	d := dialog(c.get("/?goal=edit"))
	mustContain(t, d, "What do you want to be able to do?", "Say it in your own words.",
		`name="describe"`, `>Run my containers on Kubernetes</textarea>`, `aria-label="Goals to pick"`,
		"2 milestones.", "Same roadmap as now, so nothing is reset.",
		`class="modal-close" href="/#describe"`, `class="btn ghost">Cancel`)
	mustNotContain(t, d, " h<", "hours")

	// A goal chip prefills the text and previews the real roadmap.
	page := c.get("/?preset=platform-role")
	d = dialog(page)
	mustContain(t, d, `>Platform engineer</textarea>`, `href="/?preset=platform-role#goal-dialog" class="goal-chip is-picked"`,
		`<input type="hidden" name="goal_id" value="platform-role">`)
	mustContain(t, preview(page), "6 milestones.", "<strong>1 finished milestone will carry over</strong>.")
	mustContain(t, between(t, page, `id="goal-preview"`, "</ul>"),
		`<li class="gp-kept">`, "DevOps · beginner <span class=\"muted\">· counts in this roadmap</span>")
	mustNotContain(t, between(t, page, `id="goal-preview"`, "</div>"), "gp-parked")
	// A goal without DevOps names it as staying in the record instead.
	gp := between(t, c.get("/?preset=go-api-project"), `id="goal-preview"`, "</div>")
	mustContain(t, gp, "<strong>0 finished milestones will carry over</strong>; 1 more stays in your record.",
		`<li class="gp-parked">`, "DevOps · beginner <span class=\"muted\">· kept in your record</span>")
	mustNotContain(t, gp, "gp-kept")
	// The same roadmap lists nothing.
	mustNotContain(t, between(t, c.get("/?goal=edit"), `id="goal-preview"`, "</div>"), "gp-list")

	// The current goal previews as the same roadmap; an unknown one is an
	// error with nothing to apply, not the nearest other goal.
	mustContain(t, preview(c.get("/?preset=k8s-stack")), "Same roadmap as now, so nothing is reset.")
	d = dialog(c.get("/?preset=nope"))
	mustContain(t, d, `role="alert">invalid input: unknown goal &#34;nope&#34;`)
	mustNotContain(t, d, "Build my roadmap", "milestones.")

	// A description previews the ticked skills; "Update preview" reads
	// edited ticks and levels back from the query.
	q := "/?describe=" + url.QueryEscape("learn kubernetes") + "&pick=1"
	mustContain(t, dialog(c.get(q)), "Tick or add at least one skill, then update the preview.")
	page = c.get(q + "&skill=88&level_88=3")
	mustContain(t, confirmPanel(t, page), `name="skill" value="88" checked`, `<option value="3" selected>advanced</option>`)
	mustContain(t, preview(page), "2 milestones.", "<strong>1 finished milestone will carry over</strong>.")
	mustNotContain(t, preview(page), "Same roadmap")
	page = c.get(q + "&add_skill=152&add_level=1&add_skill=&add_level=2")
	mustContain(t, confirmPanel(t, page), `<option value="152" selected>Terraform</option>`)
	mustContain(t, preview(page), "<strong>1 finished milestone will carry over</strong>.")
	mustContain(t, dialog(c.get(q+"&skill=88&level_88=x")), `role="alert">invalid input: level_88 must be a number`)

	// Close and Cancel are plain links; nothing above saved anything.
	if strings.Contains(c.get("/"), `id="goal-dialog"`) {
		t.Error("dialog open without a query")
	}
	if c.saved() != before {
		t.Fatal("opening or previewing the goal dialog changed the saved state")
	}

	// Build commits the previewed preset; the earned milestone carried over.
	page = c.submit(c.get("/?preset=platform-role"), `class="btn primary">Build my roadmap`, nil)
	mustContain(t, page, titleHTML("Platform engineer"), "1 finished milestone carried over.")
	mustContain(t, progress(t, page), "1 of 6 milestones done")
	mustContain(t, stepBlock(t, page, "177"), "Done")
	mustContain(t, stepBlock(t, page, "88"), `id="current"`)

	// "Build my roadmap" in the description flow commits exactly the
	// previewed custom targets.
	page = c.get(q + "&skill=88&level_88=3")
	page = c.submit(page, `class="btn primary">Build my roadmap`, url.Values{"skill": {"88"}, "level_88": {"3"}})
	mustContain(t, page, titleHTML("Learn Kubernetes"))
	mustContain(t, progress(t, page), "1 of 2 milestones done")
	mustContain(t, stepBlock(t, page, "88"), "Kubernetes · none → advanced")
}

// TestDescribeGoalNoMatchAndInvalid covers text that matches nothing, bad
// text, and tampered confirmations. None of them changes the goal.
func TestDescribeGoalNoMatchAndInvalid(t *testing.T) {
	c := newClient(t)
	c.post("/ai", url.Values{"mode": {"fixture"}}) // create the state file
	before := c.saved()
	preset := titleHTML("Run my containers on Kubernetes")

	// No match: the learner picks from the graph instead of an error.
	page := c.get(describeURL("I want to bake sourdough bread"))
	panel := confirmPanel(t, page)
	mustContain(t, panel, "No skill in the graph matched your words", "Pick skills for this goal")
	if n := strings.Count(panel, `name="add_skill"`); n != 3 {
		t.Errorf("%d skill pickers, want 3", n)
	}
	if strings.Contains(panel, `name="skill"`) || strings.Contains(panel, "flash err") {
		t.Error("no-match proposal invented a candidate or showed an error")
	}

	// Bad text is reported in the panel; markup in text is escaped.
	for _, text := range []string{"", "   ", strings.Repeat("x", 301)} {
		mustContain(t, confirmPanel(t, c.get(describeURL(text))), `role="alert">invalid input: describe your goal in 1-300 characters`)
	}
	page = c.get(describeURL("<b>learn k8s</b>"))
	if strings.Contains(page, "<b>learn k8s</b>") {
		t.Error("goal text was not escaped")
	}
	if c.saved() != before {
		t.Fatal("proposals changed the saved state")
	}

	form := func(kv ...string) url.Values {
		v := url.Values{"text": {"learn kubernetes"}}
		for i := 0; i+1 < len(kv); i += 2 {
			v.Add(kv[i], kv[i+1])
		}
		return v
	}
	many := form()
	for _, id := range []string{"13", "233", "204", "88", "152", "1183", "134", "97", "52"} {
		many.Add("add_skill", id)
		many.Add("add_level", "1")
	}
	flood := form()
	for range 30 {
		flood.Add("skill", "88")
	}
	tests := []struct {
		name string
		form url.Values
		want string
	}{
		{"unknown skill", form("skill", "999999", "level_999999", "2"), "unknown skill 999999"},
		{"bad level", form("skill", "88", "level_88", "9"), "level must be"},
		{"missing level", form("skill", "88"), "level_88 must be a number"},
		{"bad id", form("skill", "k8s"), "bad skill id"},
		{"bad added id", form("add_skill", "88;drop", "add_level", "2"), "bad skill id"},
		{"added skill without level", form("add_skill", "88"), "level missing"},
		{"nothing picked", form("add_skill", "", "add_level", "2"), "pick at least one skill"},
		{"too many skills", many, "pick at most 8 skills"},
		{"too many fields", flood, "too many skills"},
		{"empty text", url.Values{"text": {" "}, "skill": {"88"}, "level_88": {"2"}}, "describe your goal"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			page := c.post("/goal/custom", tc.form)
			mustContain(t, page, `role="alert">invalid input: `+tc.want, preset, `id="confirm"`)
		})
	}
	if c.saved() != before {
		t.Fatal("a rejected confirmation changed the saved state")
	}

	// An oversized form is refused outright.
	resp, err := c.c.PostForm(c.srv.URL+"/goal/custom", url.Values{"text": {strings.Repeat("x", 70<<10)}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("oversized form: status %d, want 400", resp.StatusCode)
	}

	// Picking from the full graph after no match works.
	page = c.post("/goal/custom", url.Values{"text": {"I want to bake sourdough bread"},
		"add_skill": {"", "88", ""}, "add_level": {"2", "3", "2"}})
	mustContain(t, page, titleHTML("Learn Kubernetes"))
	mustContain(t, stepBlock(t, page, "88"), "Kubernetes · none → advanced")
}

// TestGoalSwitchShowsNoWhatChanged: goal switches and gap edits show their
// effect in the roadmap only; there is no separate What changed card.
func TestGoalSwitchShowsNoWhatChanged(t *testing.T) {
	noCard := func(page, when string) {
		t.Helper()
		if strings.Contains(page, "What changed") || strings.Contains(page, `class="replan"`) {
			t.Errorf("What changed card shown after %s", when)
		}
	}
	c := newClient(t)
	complete(c, "177")
	noCard(c.post("/goal", url.Values{"goal_id": {"platform-role"}}), "a preset switch")
	noCard(c.post("/goal/custom", url.Values{"text": {"Grafana"}, "skill": {"134"}, "level_134": {"1"}}), "a custom goal")

	page := c.post("/targets", url.Values{"skill_id": {"88"}})
	noCard(page, "a gap edit")
	mustContain(t, page, `id="step-88"`)
	noCard(c.post("/goal", url.Values{"goal_id": {"k8s-stack"}}), "a switch after a gap edit")
	mustContain(t, c.get("/"), titleHTML("Run my containers on Kubernetes"))
}

// TestOldSavedStateStillLoads opens a state file written before custom
// goals existed, including a stored goal-switch replan.
func TestOldSavedStateStillLoads(t *testing.T) {
	c := newClient(t)
	old := `{"profile":{"name":"Sample learner","years_experience":4,
	  "skills":[{"skill_id":13,"level":2}],"goal_id":"platform-role",
	  "completed":[{"skill_id":177,"level":1,"evidence":"old diagram","goal_id":"k8s-stack","at":"2026-12-05T10:00:00Z"}]},
	  "ai_mode":"fixture",
	  "last_replan":{"cause":"goal changed","from_goal":"Run my containers on Kubernetes","to_goal":"Platform engineer","carried_over":["DevOps"]}}`
	if err := os.WriteFile(c.state, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	page := c.get("/")
	mustContain(t, page, titleHTML("Platform engineer"), "earned under Run my containers on Kubernetes")
	mustContain(t, progress(t, page), "1 of 6 milestones done")
	mustContain(t, stepBlock(t, page, "177"), "Done", "Carried over from Run my containers on Kubernetes")
	if strings.Contains(page, "What changed") || strings.Contains(page, `value="custom"`) {
		t.Error("old goal-switch replan shown, or a custom goal offered that was never saved")
	}
	page = c.post("/goal", url.Values{"goal_id": {"k8s-stack"}})
	mustContain(t, page, titleHTML("Run my containers on Kubernetes"))
	mustContain(t, stepBlock(t, page, "177"), "Done")
}

func TestEscapesUserInput(t *testing.T) {
	c := newClient(t)
	page := c.post("/profile", url.Values{"name": {"<script>x</script>"}, "years": {"1"}})
	if strings.Contains(page, "<script>x</script>") {
		t.Fatal("name was not escaped")
	}
}

// TestReferenceControls drives the controls the goal-first design adds
// through the real handler, submitting each rendered form as a browser would.
func TestReferenceControls(t *testing.T) {
	c := newClient(t)
	page := c.get("/")

	// Account menu switch: simulated tips are on (fixture). Pressing it
	// simulates the outage; asking for a tip shows the offline fallback.
	mustContain(t, between(t, page, `class="acct-row"`, "</form>"),
		"AI tips available", `name="mode" value="outage"`, `role="switch" aria-checked="true"`)
	page = c.submit(page, `class="switch"`, nil)
	mustContain(t, page, `role="switch" aria-checked="false"`)
	mustContain(t, progress(t, page), "0 of 2 milestones done")
	mustContain(t, current(t, c.get("/?tip=1")), "Tips aren’t available right now (simulated failure).", "Evidence check")
	page = c.submit(page, `class="switch"`, nil)
	mustContain(t, current(t, c.get("/?tip=1")), "AI tip (simulated)", "About this tip", "No AI service was called.")

	// With tips off, "Get a tip" posts the hidden form that turns
	// simulated tips on, then shows the tip on the current milestone.
	page = c.post("/ai", url.Values{"mode": {"off"}})
	mustContain(t, current(t, page), `<button type="submit" form="tip-on" class="tip-btn">`)
	if loc := c.location("/ai", url.Values{"mode": {"fixture"}, "tip": {"1"}}); loc != "/?tip=1#current" {
		t.Errorf("tip redirect = %q", loc)
	}
	c.post("/ai", url.Values{"mode": {"off"}})
	page = c.submitByID(c.get("/"), "tip-on")
	mustContain(t, current(t, page), "AI tip (simulated)")
	mustNotContain(t, current(t, page), `class="tip-btn"`) // no second ask while shown

	// "Change goal" opens the modal; a chip previews, Build saves, and the
	// notice offers Undo, which restores the previous goal.
	mustContain(t, page, `<a class="goal-link" id="describe" href="/?goal=edit#goal-dialog">`)
	mustContain(t, c.get("/?goal=edit"), `href="/?preset=k8s-stack#goal-dialog" class="goal-chip is-picked" aria-current="true">Run my containers on Kubernetes`)
	page = c.submit(c.get("/?preset=platform-role"), `class="btn primary">Build my roadmap`, nil)
	mustContain(t, page, titleHTML("Platform engineer"))
	notice := between(t, page, `<div class="top-notice">`, "</div>\n</div>")
	mustContain(t, notice, `role="status"`, "New roadmap ready.", `name="goal_id" value="k8s-stack"`, ">Undo<", `class="dismiss" href="/">Dismiss`)
	page = c.submit(page, `name="goal_id" value="k8s-stack"`, nil)
	mustContain(t, page, titleHTML("Run my containers on Kubernetes"))

	// Finishing a milestone puts the notice on the roadmap, with Undo.
	page = c.submit(page, `action="/steps/177/complete"`, url.Values{"evidence": {"diagram"}, "confirm": {"yes"}})
	slot := between(t, stepBlock(t, page, "88"), `class="slot"`, `<article id="current"`)
	mustContain(t, slot, "Milestone finished. DevOps now meets this goal: 3 of 4 skills ready.", `action="/steps/177/undo"`, ">Undo<")
	page = c.submit(page, `action="/steps/177/undo"`, nil)
	mustContain(t, page, "Marked DevOps as not done.")
	mustContain(t, stepBlock(t, page, "177"), `id="current"`)
	// A stale Undo is not offered once there is nothing to undo.
	mustNotContain(t, c.get("/?msg=x&at=path&undo_step=177"), `action="/steps/177/undo"`)

	// The readiness details' remove and add-back controls round-trip.
	page = c.submit(page, `action="/targets/88/exclude"`, nil)
	mustContain(t, page, "Removed Kubernetes from the gap.")
	if strings.Contains(page, `id="step-88"`) {
		t.Error("removed skill is still a milestone")
	}
	page = c.submit(page, `action="/targets/88/include"`, nil)
	mustContain(t, stepBlock(t, page, "88"), "Upcoming")

	// Reset from the account menu restores the synthetic learner.
	page = c.submit(page, `action="/reset"`, nil)
	mustContain(t, page, "Loaded the synthetic demo learner.")
	mustContain(t, progress(t, page), "0 of 2 milestones done")
}

func TestStaticAndUnknownRoutes(t *testing.T) {
	c := newClient(t)
	mustContain(t, c.get("/static/style.css"), ".ai-fail", ".card-now", ".start-panel", ".chip.is-earned", "@media (min-width: 768px)", ":focus-visible")
	resp, err := c.c.Get(c.srv.URL + "/nope")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want 404", resp.StatusCode)
	}
}
