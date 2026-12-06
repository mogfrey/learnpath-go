package web_test

import (
	"bytes"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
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
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &client{t: t, srv: srv, c: srv.Client(), state: state}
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
	form := page[start : i+end]
	m := formActionRE.FindStringSubmatch(form)
	if m == nil {
		c.t.Fatalf("form around %q is not a POST form: %.80s", marker, form)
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
		"AI tip (simulated)",
	)

	// Kubernetes cannot be completed before DevOps.
	page = c.post("/steps/88/complete", url.Values{"evidence": {"pods up"}, "confirm": {"yes"}})
	mustContain(t, page, "finish DevOps first")

	// 3-4. Complete the first step.
	page = c.post("/steps/177/complete", url.Values{"evidence": {"delivery diagram"}, "confirm": {"yes"}})
	mustContain(t, page, "DevOps is done. Next: Kubernetes.", "1 of 2 milestones")

	// Change the goal; earned progress is kept and shown in the roadmap.
	page = c.post("/goal", url.Values{"goal_id": {"platform-role"}})
	mustContain(t, page,
		"Goal set: Platform engineer. 1 completed milestone carried over.",
		"1 of 6 milestones",
		"earned under Run my containers on Kubernetes",
	)
	mustContain(t, stepBlock(t, page, "177"), "Completed", "carried over from Run my containers on Kubernetes")
	for _, id := range []string{"152", "1183", "134", "97"} {
		mustContain(t, stepBlock(t, page, id), "Upcoming")
	}

	// 5. Simulated AI failure: visible, and the graph-based next step remains.
	page = c.post("/ai", url.Values{"mode": {"outage"}})
	mustContain(t, page,
		"AI adviser failed",
		"503 Service Unavailable",
		"Next step from the skill graph:</b> Kubernetes",
		"1 of 6 milestones",
	)
	if strings.Contains(page, `class="ai-tip"`) {
		t.Error("no adviser tips should be shown after a failure")
	}

	page = c.post("/ai", url.Values{"mode": {"timeout"}})
	mustContain(t, page, "timed out", "Next step from the skill graph:</b> Kubernetes")

	page = c.post("/ai", url.Values{"mode": {"off"}})
	mustContain(t, page, "Adviser off")

	// State survives a fresh GET (persisted to the JSON file).
	mustContain(t, c.get("/"), "Platform engineer", "delivery diagram")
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

// TestRoadmapStates checks the text states of the milestones.
func TestRoadmapStates(t *testing.T) {
	c := newClient(t)

	page := c.get("/")
	mustContain(t, stepBlock(t, page, "177"), "Up next", `action="/steps/177/complete"`)
	mustContain(t, stepBlock(t, page, "88"), "Upcoming", "after DevOps", "Locked until you finish: DevOps")
	mustContain(t, stepBlock(t, page, "177"), `<details class="done-fold">`)

	// A rejected completion reopens the evidence form beside the error.
	page = c.post("/steps/177/complete", url.Values{"evidence": {"diagram"}})
	mustContain(t, page, `role="alert">invalid input: `)
	mustContain(t, stepBlock(t, page, "177"), `<details class="done-fold" open>`, `name="evidence"`)

	page = c.post("/steps/177/complete", url.Values{"evidence": {"delivery diagram"}, "confirm": {"yes"}})
	mustContain(t, stepBlock(t, page, "177"), "Completed", "delivery diagram", `action="/steps/177/undo"`)
	mustContain(t, stepBlock(t, page, "88"), "Up next")

	page = c.post("/goal", url.Values{"goal_id": {"platform-role"}})
	mustContain(t, stepBlock(t, page, "177"), "Completed")

	page = c.post("/steps/88/complete", url.Values{"evidence": {"pods up"}, "confirm": {"yes"}})
	mustContain(t, stepBlock(t, page, "88"), "Completed")
}

// kpi returns the progress figure beside the goal: the ring and the count.
func kpi(t *testing.T, page string) string {
	t.Helper()
	return between(t, page, `<div class="kpi">`, "</section>")
}

// doNext returns the "Do next" panel at the end of the snapshot.
func doNext(t *testing.T, page string) string {
	t.Helper()
	return between(t, page, `class="snap-next"`, "</section>")
}

// TestProgressSummary checks the computed progress: the ring's percentage
// and arc, the count, a segment bar that fills exactly the done steps, the
// side-card numbers and one Continue link to the next step. Adviser status
// stays out of it.
func TestProgressSummary(t *testing.T) {
	check := func(page, count string, pct int, offset string, done, total int, nextID string) {
		t.Helper()
		k := kpi(t, page)
		mustContain(t, k, `class="kpi-count">`+count+`</p>`,
			fmt.Sprintf(`aria-label="%d%% of milestones done"`, pct),
			fmt.Sprintf(`class="ring-pct" aria-hidden="true">%d%%</span>`, pct),
			`stroke-dashoffset="`+offset+`"`)
		for _, bad := range []string{"Adviser", "adviser", "simulated"} {
			if strings.Contains(k, bad) {
				t.Errorf("progress summary contains %q", bad)
			}
		}
		// The ring is the only progress display; the milestones carry the
		// per-step evidence.
		if strings.Contains(page, `id="progress-title"`) || strings.Contains(page, `class="segbar"`) {
			t.Error("second progress display shown")
		}
		if n := strings.Count(page, `class="node-row is-done"`); n != done {
			t.Errorf("%d done milestones, want %d", n, done)
		}
		if n := strings.Count(page, `<li id="step-`); n != total {
			t.Errorf("%d milestones, want %d", n, total)
		}
		continues := strings.Count(page, `class="cta"`)
		switch {
		case nextID == "" && continues != 0:
			t.Errorf("Continue shown with nothing next")
		case nextID != "":
			mustContain(t, doNext(t, page), `class="cta" href="#step-`+nextID+`">Continue`)
			if continues != 1 {
				t.Errorf("Continue appears %d times, want 1", continues)
			}
		}
	}

	c := newClient(t)
	check(c.get("/"), "0 of 2 milestones", 0, "188.50", 0, 2, "177")
	page := c.post("/steps/177/complete", url.Values{"evidence": {"diagram"}, "confirm": {"yes"}})
	check(page, "1 of 2 milestones", 50, "94.25", 1, 2, "88")
	page = c.post("/goal", url.Values{"goal_id": {"platform-role"}})
	check(page, "1 of 6 milestones", 17, "156.45", 1, 6, "88")
	if n := strings.Count(page, `class="badge b-carried">Carried over`); n != 1 {
		t.Errorf("%d carried-over milestones, want 1", n)
	}

	// A failing adviser does not touch the summary; its state lives in its
	// own section, still labelled as simulated.
	page = c.post("/ai", url.Values{"mode": {"outage"}})
	check(page, "1 of 6 milestones", 17, "156.45", 1, 6, "88")
	mustContain(t, between(t, page, `id="ai"`, "</details>"), "AI adviser failed", "simulated outage")
	c.post("/ai", url.Values{"mode": {"fixture"}})

	c.post("/goal", url.Values{"goal_id": {"k8s-stack"}})
	page = c.post("/steps/88/complete", url.Values{"evidence": {"pods"}, "confirm": {"yes"}})
	check(page, "2 of 2 milestones", 100, "0.00", 2, 2, "")
	mustContain(t, kpi(t, page), "Every milestone is done.")
	mustContain(t, doNext(t, page), "Goal reached.")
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

// TestRoadmapLayout checks the spine structure: starting point, milestones
// in path order, the goal node, one expanded exercise and opt-in details.
func TestRoadmapLayout(t *testing.T) {
	c := newClient(t)
	page := c.get("/")

	// The design's hierarchy: goal and ring, the know → learn → do-next
	// snapshot, then the path beside the record column, then the gap,
	// profile and adviser panels folded shut. Every section has an anchor.
	inOrder(t, page, `class="topbar"`, `class="brand"`, `class="ai-pill"`, `class="avatar"`,
		`id="goal-title"`, `class="kpi-count"`, `class="snapshot"`, `id="known-title"`, `id="need-title"`, `class="snap-next"`,
		`id="roadmap"`, `class="path"`, `id="start"`, `id="step-177"`, `id="step-88"`, `id="finish"`,
		`id="history"`, `<details id="gap" class="card panel fold">`, `<details id="profile" class="card panel fold">`,
		`<details id="ai" class="card panel fold">`)
	for _, a := range []string{"roadmap", "profile", "gap", "ai", "history"} {
		mustContain(t, page, `href="#`+a+`"`)
	}
	mustContain(t, page, `class="avatar" title="Account">SL<`) // from the saved name
	// The top bar has one nav link; the other sections are reached from the
	// avatar menu and the footer, never a second navigation row.
	if n := strings.Count(between(t, page, `class="topnav"`, "</nav>"), "<a "); n != 1 {
		t.Errorf("top nav has %d links, want 1 (My plan)", n)
	}
	for _, a := range []string{"profile", "gap", "ai", "history"} {
		mustContain(t, between(t, page, `class="menu"`, "</nav>"), `href="#`+a+`"`)
		mustContain(t, between(t, page, `class="foot-links"`, "</nav>"), `href="#`+a+`"`)
	}
	// The hero is compact: the goal description lives in the goal editor.
	if strings.Contains(between(t, page, `id="goal-title"`, `class="goal-edit"`), "goal-desc") {
		t.Error("goal description shown in the hero")
	}
	if strings.Contains(kpi(t, page), "next:") {
		t.Error("progress stat repeats the next step")
	}

	// Every milestone sits on the rail with a node and a card.
	for _, id := range []string{"177", "88"} {
		mustContain(t, stepBlock(t, page, id), `class="rail"`, `class="node"`, `class="ms-card`)
	}

	// The active step leads with its outcome, then one task, one success
	// check, then the evidence form behind one small disclosure; the skill
	// label comes second. Task and check are never hidden, and the form
	// appears exactly once with both evidence and confirmation required.
	active := stepBlock(t, page, "177")
	inOrder(t, active, `class="ms-card is-open"`, `class="badge b-now">Now`, `class="outcome"`, "Map how your Docker app gets to production",
		`class="skill-meta">Skill: DevOps · none → beginner`, "Up next", ">Task<", ">Success check<",
		`<details class="done-fold">`, `name="evidence"`, `name="confirm" value="yes" required`, `class="btn primary">Mark done`)
	if strings.Contains(between(t, active, `class="ms-card is-open"`, `<details class="done-fold"`), "<details") {
		t.Error("active step should not hide its task or success check in <details>")
	}
	if n := strings.Count(page, `action="/steps/177/complete"`); n != 1 {
		t.Errorf("active step form rendered %d times, want 1", n)
	}
	if n := strings.Count(between(t, page, `id="roadmap"`, "<aside"), "btn primary"); n != 1 {
		t.Errorf("path has %d primary buttons, want 1 (the active milestone)", n)
	}

	// Other milestones are compact closed rows: a title and one line of
	// context in the summary; what they build on, the task and the success
	// check only when expanded. Only the current milestone is open.
	upcoming := stepBlock(t, page, "88")
	inOrder(t, upcoming, `<details class="ms-card ms-row">`, "<summary>",
		`class="row-title"`, "Deploy your app on a local Kubernetes cluster",
		`class="row-ctx">Kubernetes ·`, "after DevOps", "Upcoming", "</summary>",
		"Locked until you finish: DevOps",
		"Builds on", `class="kchip sm">DevOps`, "You'll learn", `class="lchip sm">Kubernetes · intermediate`, "Success check")
	if strings.Contains(between(t, upcoming, "<summary>", "</summary>"), "badge") {
		t.Error("upcoming row summary carries badges")
	}
	if n := strings.Count(page, "is-open"); n != 1 {
		t.Errorf("%d open milestones, want 1", n)
	}
	if strings.Contains(page, `ms-row" open`) {
		t.Error("compact rows should start closed")
	}
	mustContain(t, doNext(t, page), `class="next-title">Map how your Docker app gets to production`,
		"Milestone 1 of 2 · DevOps</p>")

	// The starting point names what the profile already covers and links
	// to the editor.
	inOrder(t, between(t, page, `id="start"`, "</li>"), "Starting point",
		`class="node-title">Docker · Linux</p>`, "from your profile", `href="#know-edit"`)

	// Completed steps read as completed on the path.
	page = c.post("/steps/177/complete", url.Values{"evidence": {"delivery diagram"}, "confirm": {"yes"}})
	mustContain(t, page, `class="node-row is-done"`)
	mustContain(t, stepBlock(t, page, "177"), `class="row-ctx">DevOps ·`, "beginner · done", "Completed")
	mustContain(t, stepBlock(t, page, "88"), "is-open")

	// After the Platform engineer replan and a simulated outage, the active
	// milestone still shows its graph exercise and says the adviser is down.
	c.post("/goal", url.Values{"goal_id": {"platform-role"}})
	page = c.post("/ai", url.Values{"mode": {"outage"}})
	mustContain(t, stepBlock(t, page, "88"), "is-open", ">Success check<", "AI tips are unavailable right now (simulated failure)")
	mustContain(t, stepBlock(t, page, "177"), "Completed", `class="badge b-carried">Carried over`)
	mustContain(t, page, "1 of 6 milestones")

	// Learner-facing headings carry no checklist numbers, and the roadmap
	// is titled for the goal.
	mustContain(t, page, `<h2 id="roadmap-title" class="h2">Your path to platform engineering</h2>`)
	for _, bad := range []string{"Your roadmap", "1 · Skill profile", "2 · Gap analysis", "3 · Learning path", "4 · Progress", "5 · Optional"} {
		if strings.Contains(page, bad) {
			t.Errorf("page still contains %q", bad)
		}
	}
}

// TestStartingPointFromProfile checks that the starting point is derived
// from the saved profile, not a fixed claim.
func TestStartingPointFromProfile(t *testing.T) {
	c := newClient(t)
	start := func(page string) string {
		_, rest, _ := strings.Cut(page, `id="start"`)
		block, _, _ := strings.Cut(rest, "</li>")
		return block
	}

	page := c.get("/")
	mustContain(t, start(page), `class="node-title">Docker · Linux</p>`)
	if strings.Contains(page, `id="step-13"`) {
		t.Error("Docker is known, so it should not be a milestone")
	}

	// Forget Docker with its ✓ chip in the "You already know" editor: it
	// leaves the starting point and becomes a milestone.
	page = c.submit(page, `✓ Docker`, nil)
	if strings.Contains(start(page), "Docker") {
		t.Error("removed skill still shown as a starting point")
	}
	mustContain(t, stepBlock(t, page, "13"), "Docker")

	// Re-declare it with its "+ Docker" chip, which carries the level the
	// goal needs: it moves back and its milestone goes.
	page = c.submit(page, `+ Docker`, nil)
	mustContain(t, page, "Saved Docker at intermediate level.")
	mustContain(t, start(page), `class="node-title">Docker · Linux</p>`)
	if strings.Contains(page, `id="step-13"`) {
		t.Error("re-declared Docker is still a milestone")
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

// TestGapSummary checks the gap groups: Still to learn in the snapshot and
// Already meets in the gap panel. Counts and names come from the analysis,
// the next skill is marked with text, empty groups say so, and the groups
// follow completions and replans. The levels table is always visible.
func TestGapSummary(t *testing.T) {
	know := func(page string) string { return between(t, page, `id="know-title"`, "</div>") }
	need := func(page string) string { return between(t, page, `id="need-title"`, "</div>") }
	count := func(n string) string { return `class="g-count">` + n + `</span>` }

	c := newClient(t)
	page := c.get("/")
	mustContain(t, know(page), count("2"), `<span class="kchip">Docker</span>`, `<span class="kchip">Linux</span>`)
	inOrder(t, need(page), count("2"), `<span class="lchip is-next">DevOps</span>`, `<span class="lchip">Kubernetes</span>`)

	// Levels as a have/need meter, graph reasons and edit controls.
	gap := between(t, page, `id="gap"`, "</details>")
	mustContain(t, gap, "Kubernetes sits under DevOps in the skill graph",
		`<i class="pip need"></i><i class="pip need"></i><i class="pip"></i></span>`, // Kubernetes: need intermediate, have none
		"need <b>intermediate</b>", `action="/targets/88/exclude"`, `action="/targets"`)

	// A completion moves DevOps to Already meets and Kubernetes becomes next.
	page = c.post("/steps/177/complete", url.Values{"evidence": {"diagram"}, "confirm": {"yes"}})
	mustContain(t, know(page), count("3"), `DevOps <small class="earned">earned here</small>`)
	mustContain(t, need(page), count("1"), `<span class="lchip is-next">Kubernetes`)

	// A replan recomputes both groups from the new goal.
	page = c.post("/goal", url.Values{"goal_id": {"platform-role"}})
	mustContain(t, know(page), count("2"), "DevOps", `<span class="kchip">Docker</span>`)
	inOrder(t, need(page), count("5"), `<span class="lchip is-next">Kubernetes`, "Terraform", "GitHub Actions", "Grafana", "Bash")

	// A gap edit redirects back to the gap with its details open.
	nc := *c.c
	nc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := nc.PostForm(c.srv.URL+"/targets/134/exclude", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if loc := resp.Header.Get("Location"); !strings.Contains(loc, "open=gap") || !strings.HasSuffix(loc, "#gap") {
		t.Errorf("gap edit redirect = %q, want open=gap and #gap", loc)
	}
	page = c.get("/?open=gap")
	mustContain(t, page, "You removed 1 from the gap: Grafana.", `action="/targets/134/include"`)
	if strings.Contains(need(page), "Grafana") {
		t.Error("removed skill still listed under Still need")
	}

	// Empty groups: forget every known skill, then declare everything needed.
	c = newClient(t)
	c.post("/skills/13/remove", nil)
	page = c.post("/skills/204/remove", nil)
	mustContain(t, know(page), count("0"), "Nothing this goal needs yet")
	mustContain(t, need(page), count("4"))

	c = newClient(t)
	c.post("/skills", url.Values{"skill_id": {"177"}, "level": {"1"}})
	page = c.post("/skills", url.Values{"skill_id": {"88"}, "level": {"2"}})
	mustContain(t, need(page), count("0"), "Nothing left: you meet every requirement")
	if strings.Contains(page, `lchip is-next`) {
		t.Error("no skill should be marked next when nothing is needed")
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

// saved returns the raw state file.
func (c *client) saved() string {
	c.t.Helper()
	b, err := os.ReadFile(c.state)
	if err != nil {
		c.t.Fatal(err)
	}
	return string(b)
}

// describeURL is the GET request that proposes a goal from free text.
func describeURL(text string) string { return "/?describe=" + url.QueryEscape(text) }

func confirmPanel(t *testing.T, page string) string {
	t.Helper()
	return between(t, page, `id="confirm"`, "</section>")
}

func complete(c *client, id string) string {
	c.t.Helper()
	return c.post("/steps/"+id+"/complete", url.Values{"evidence": {"done " + id}, "confirm": {"yes"}})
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
	mustContain(t, page, `<details class="goal-edit" id="describe" open>`)
	mustContain(t, confirmPanel(t, page), "Confirm your goal", `action="/goal/custom"`,
		`name="text" value="`+text+`"`,
		`name="skill" value="88" checked`, `matched “k8s”`, `name="level_88"`,
		`name="skill" value="152" checked`,
		`name="skill" value="13">`, "sounds like you already know it")

	// Proposing is read-only: same state file, same goal, no custom option.
	if c.saved() != before {
		t.Error("proposing a goal changed the saved state")
	}
	mustContain(t, page, `<h1 id="goal-title">Run my containers on Kubernetes</h1>`)
	if strings.Contains(page, `value="custom"`) {
		t.Error("custom goal offered before it was confirmed")
	}

	// Confirm with an edited level. Docker stays unticked, so it is no target.
	page = c.post("/goal/custom", url.Values{"text": {text}, "skill": {"88", "152"},
		"level_88": {"3"}, "level_152": {"1"}, "level_13": {"2"}})
	mustContain(t, page,
		"Goal set: Learn Kubernetes and Terraform. 1 completed milestone carried over.",
		`<h1 id="goal-title">Learn Kubernetes and Terraform</h1>`,
		"Your words: “"+text+"”",
		`<h2 id="roadmap-title" class="h2">Your path to Kubernetes and Terraform</h2>`,
		`value="custom" class="goal-chip" aria-current="true">Learn Kubernetes and Terraform <span class="kind">current</span>`,
		`class="kpi-count">1 of 3 milestones`)
	mustContain(t, stepBlock(t, page, "177"), "Completed", "carried over from Run my containers on Kubernetes")
	mustContain(t, stepBlock(t, page, "88"), "Up next", "Skill: Kubernetes · none → advanced")
	mustContain(t, stepBlock(t, page, "152"), "Upcoming")
	if strings.Contains(page, `id="step-13"`) || strings.Contains(page, `id="confirm"`) {
		t.Error("unticked Docker became a milestone, or the proposal is still open")
	}
	mustContain(t, c.saved(), `"goal_id": "custom"`, `"custom_goal"`)

	// To a preset: DevOps still done, and the custom goal stays selectable.
	page = c.post("/goal", url.Values{"goal_id": {"platform-role"}})
	mustContain(t, page, `class="kpi-count">1 of 6 milestones`, `value="custom" class="goal-chip">Learn Kubernetes and Terraform <span class="kind">your own</span>`)
	mustContain(t, stepBlock(t, page, "177"), "Completed")

	// Back to the custom goal with its chip, then a synthetic adviser
	// failure: the plan, summary and graph fallback stay; the failure is
	// labelled simulated.
	page = c.submit(page, `value="custom" class="goal-chip"`, url.Values{"goal_id": {"custom"}})
	mustContain(t, page, `<h1 id="goal-title">Learn Kubernetes and Terraform</h1>`, `class="kpi-count">1 of 3 milestones`)
	page = c.post("/ai", url.Values{"mode": {"outage"}})
	mustContain(t, page, "AI adviser failed", "Next step from the skill graph:</b> Kubernetes", `class="kpi-count">1 of 3 milestones`)
	mustContain(t, stepBlock(t, page, "88"), "is-open", "AI tips are unavailable right now (simulated failure)")
	page = c.post("/ai", url.Values{"mode": {"timeout"}})
	mustContain(t, page, "timed out", "Next step from the skill graph:</b> Kubernetes")
	page = c.post("/ai", url.Values{"mode": {"fixture"}})
	mustContain(t, stepBlock(t, page, "88"), "AI tip (simulated)")

	// Work earned under the custom goal carries into a preset.
	complete(c, "88")
	page = complete(c, "152")
	mustContain(t, page, `class="kpi-count">3 of 3 milestones`, "Every milestone is done.")
	page = c.post("/goal", url.Values{"goal_id": {"platform-role"}})
	mustContain(t, page, `class="kpi-count">3 of 6 milestones`, "earned under Learn Kubernetes and Terraform")
	mustContain(t, stepBlock(t, page, "152"), "Completed", "carried over from Learn Kubernetes and Terraform")
	mustContain(t, stepBlock(t, page, "88"), "Completed")
}

// TestDescribeGoalNoMatchAndInvalid covers text that matches nothing, bad
// text, and tampered confirmations. None of them changes the goal.
func TestDescribeGoalNoMatchAndInvalid(t *testing.T) {
	c := newClient(t)
	c.post("/ai", url.Values{"mode": {"fixture"}}) // create the state file
	before := c.saved()
	const preset = `<h1 id="goal-title">Run my containers on Kubernetes</h1>`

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
	mustContain(t, page, `<h1 id="goal-title">Learn Kubernetes</h1>`)
	mustContain(t, stepBlock(t, page, "88"), `class="lchip sm">Kubernetes · advanced`)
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
	mustContain(t, c.get("/"), `<h1 id="goal-title">Run my containers on Kubernetes</h1>`)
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
	mustContain(t, page, `<h1 id="goal-title">Platform engineer</h1>`, `class="kpi-count">1 of 6 milestones`,
		"earned under Run my containers on Kubernetes")
	mustContain(t, stepBlock(t, page, "177"), "Completed", "carried over from Run my containers on Kubernetes")
	if strings.Contains(page, "What changed") || strings.Contains(page, `value="custom"`) {
		t.Error("old goal-switch replan shown, or a custom goal offered that was never saved")
	}
	page = c.post("/goal", url.Values{"goal_id": {"k8s-stack"}})
	mustContain(t, page, `<h1 id="goal-title">Run my containers on Kubernetes</h1>`)
	mustContain(t, stepBlock(t, page, "177"), "Completed")
}

func TestEscapesUserInput(t *testing.T) {
	c := newClient(t)
	page := c.post("/profile", url.Values{"name": {"<script>x</script>"}, "years": {"1"}})
	if strings.Contains(page, "<script>x</script>") {
		t.Fatal("name was not escaped")
	}
}

// TestDesignControls drives the controls the D12 design adds through the
// real handler, submitting each rendered form as a browser would.
func TestDesignControls(t *testing.T) {
	c := newClient(t)
	page := c.get("/")

	// Header switch: simulated tips are on (fixture). Pressing it simulates
	// the outage; the path shows the offline fallback and the plan stays.
	mustContain(t, between(t, page, `class="ai-pill"`, "</form>"),
		"Simulated", `name="mode" value="outage"`, `role="switch" aria-checked="true"`)
	page = c.submit(page, `class="switch"`, nil)
	mustContain(t, page, `role="switch" aria-checked="false"`, `class="kpi-count">0 of 2 milestones`)
	mustContain(t, stepBlock(t, page, "177"), "AI tips are unavailable right now (simulated failure)", ">Success check<")
	page = c.submit(page, `class="switch"`, nil)
	mustContain(t, stepBlock(t, page, "177"), "AI tip (simulated)")

	// With the adviser off, the current step offers an optional simulated tip.
	page = c.post("/ai", url.Values{"mode": {"off"}})
	mustContain(t, stepBlock(t, page, "177"), "Stuck? Get an AI tip for this step", "optional · simulated")
	page = c.submit(page, `class="ask-btn"`, nil)
	mustContain(t, stepBlock(t, page, "177"), "AI tip (simulated)")
	if strings.Contains(page, `class="ask-btn"`) {
		t.Error("tip button still offered while tips are shown")
	}
	// Messages are dismissed by a plain link back to the page.
	mustContain(t, page, `class="notice ok" role="status"`, `class="dismiss" href="/"`)

	// Goal chips switch the goal directly; the current goal is marked.
	mustContain(t, page, `value="k8s-stack" class="goal-chip" aria-current="true">Run my containers on Kubernetes <span class="kind">current</span>`)
	page = c.submit(page, `value="platform-role" class="goal-chip"`, url.Values{"goal_id": {"platform-role"}})
	mustContain(t, page, `<h1 id="goal-title">Platform engineer</h1>`, `value="platform-role" class="goal-chip" aria-current="true"`)

	// "You already know" shows clean name chips (level only as a hover
	// title; the editor and profile hold levels), then earned skills.
	known := func(page string) string { return between(t, page, `id="known-title"`, `id="know-edit"`) }
	mustContain(t, known(page), `<span class="kchip" title="intermediate">Docker</span>`)
	page = c.submit(page, `action="/steps/177/complete"`, url.Values{"evidence": {"diagram"}, "confirm": {"yes"}})
	mustContain(t, known(page), `<span class="kchip" title="earned">DevOps</span>`)

	// A profile skill's level is edited in place.
	mustContain(t, between(t, page, `id="lvl-13"`, "</select>"), `<option value="2" selected>intermediate</option>`)
	page = c.submit(page, `id="lvl-13"`, url.Values{"level": {"3"}})
	mustContain(t, page, "Saved Docker at advanced level.")
	mustContain(t, between(t, page, `id="lvl-13"`, "</select>"), `<option value="3" selected>advanced</option>`)

	// The gap table's remove and add-back controls round-trip.
	page = c.submit(page, `action="/targets/88/exclude"`, nil)
	mustContain(t, page, "Removed Kubernetes from the gap.")
	if strings.Contains(page, `id="step-88"`) {
		t.Error("removed skill is still a milestone")
	}
	page = c.submit(page, `action="/targets/88/include"`, nil)
	mustContain(t, stepBlock(t, page, "88"), "Up next")
}

func TestStaticAndUnknownRoutes(t *testing.T) {
	c := newClient(t)
	mustContain(t, c.get("/static/style.css"), ".ai-fail", ".snapshot", ".node-row", "@media (min-width: 768px)")
	resp, err := c.c.Get(c.srv.URL + "/nope")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want 404", resp.StatusCode)
	}
}
