package web_test

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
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
	t   *testing.T
	srv *httptest.Server
	c   *http.Client
}

func newClient(t *testing.T) *client {
	t.Helper()
	g, err := skills.Parse(bytes.NewReader(learnpath.SkillsJSON))
	if err != nil {
		t.Fatal(err)
	}
	lim := adviser.DefaultLimits
	lim.Timeout = 50 * time.Millisecond
	h, err := web.New(g, store.New(filepath.Join(t.TempDir(), "state.json")),
		web.WithLimits(lim),
		web.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
		web.WithClock(func() time.Time { return time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC) }),
	)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &client{t: t, srv: srv, c: srv.Client()}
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
		"Adviser tip (simulated)",
	)

	// Kubernetes cannot be completed before DevOps.
	page = c.post("/steps/88/complete", url.Values{"evidence": {"pods up"}, "confirm": {"yes"}})
	mustContain(t, page, "finish DevOps first")

	// 3-4. Complete the first step.
	page = c.post("/steps/177/complete", url.Values{"evidence": {"delivery diagram"}, "confirm": {"yes"}})
	mustContain(t, page, "DevOps is done. Next: Kubernetes.", "1 of 2 steps done")

	// Change the goal; earned progress is kept and explained.
	page = c.post("/goal", url.Values{"goal_id": {"platform-role"}})
	mustContain(t, page,
		"Goal: Run my containers on Kubernetes → <strong>Platform engineer</strong>",
		"Credited from earlier work: DevOps",
		"New steps: Terraform, GitHub Actions, Grafana, Bash",
		"1 of 6 steps done",
		"earned under Run my containers on Kubernetes",
	)

	// 5. Simulated AI failure: visible, and the graph-based next step remains.
	page = c.post("/ai", url.Values{"mode": {"outage"}})
	mustContain(t, page,
		"AI adviser failed",
		"503 Service Unavailable",
		"Next step from the skill graph:</b> Kubernetes",
		"1 of 6 steps done",
	)
	if strings.Contains(page, "Adviser tip") {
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

// TestRoadmapStates checks the text states and the honest progress figure.
func TestRoadmapStates(t *testing.T) {
	c := newClient(t)

	page := c.get("/")
	mustContain(t, page, `kpi-pct">0%`, `href="#step-177">Start this step`)
	mustContain(t, stepBlock(t, page, "177"), "Up next", `action="/steps/177/complete"`)
	mustContain(t, stepBlock(t, page, "88"), "Upcoming", "Locked until you finish: DevOps")

	page = c.post("/steps/177/complete", url.Values{"evidence": {"delivery diagram"}, "confirm": {"yes"}})
	mustContain(t, page, `kpi-pct">50%`)
	mustContain(t, stepBlock(t, page, "177"), "Completed", "delivery diagram", `action="/steps/177/undo"`)
	mustContain(t, stepBlock(t, page, "88"), "Up next")

	// 1 of 6 rounds down: progress never overstates.
	page = c.post("/goal", url.Values{"goal_id": {"platform-role"}})
	mustContain(t, page, `kpi-pct">16%`, "1 of 6 steps done")
	mustContain(t, stepBlock(t, page, "177"), "Completed")

	page = c.post("/steps/88/complete", url.Values{"evidence": {"pods up"}, "confirm": {"yes"}})
	mustContain(t, stepBlock(t, page, "88"), "Completed")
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

	// Goal, progress and the spine come before the secondary sections, and
	// every section is reachable by a normal anchor.
	inOrder(t, page, `id="goal-title"`, `class="kpi-pct"`, `id="roadmap"`, `class="spine"`,
		`id="start"`, `id="step-177"`, `id="step-88"`, `id="finish"`,
		`id="profile"`, `id="gap"`, `id="ai"`, `id="history"`)
	for _, a := range []string{"roadmap", "profile", "gap", "ai", "history"} {
		mustContain(t, page, `href="#`+a+`"`)
	}

	// Every milestone sits on the spine with a node and a branching card.
	for _, id := range []string{"177", "88"} {
		mustContain(t, stepBlock(t, page, id), `class="ms-node"`, `class="ms-branch"`, `class="card ex-card`)
	}

	// The active step is expanded: exercise, pass check and form are not
	// hidden behind a disclosure. Its form appears exactly once on the page,
	// so there is no second "Up next" card duplicating it.
	active := stepBlock(t, page, "177")
	mustContain(t, active, "is-open", "Pass check:", `action="/steps/177/complete"`)
	if strings.Contains(active, "<details") {
		t.Error("active step should not hide its exercise in <details>")
	}
	if n := strings.Count(page, `action="/steps/177/complete"`); n != 1 {
		t.Errorf("active step form rendered %d times, want 1", n)
	}

	// Upcoming steps keep their exercise opt-in.
	inOrder(t, stepBlock(t, page, "88"), "<details", "Pass check")

	// Completed steps read as completed on the spine; the goal node counts.
	page = c.post("/steps/177/complete", url.Values{"evidence": {"delivery diagram"}, "confirm": {"yes"}})
	mustContain(t, page, `class="ms is-done"`, "2 milestones, 1 done")
	mustContain(t, stepBlock(t, page, "88"), "is-open")

	// After the Platform engineer replan and a simulated outage, the active
	// milestone still shows its graph exercise and says the adviser is down.
	c.post("/goal", url.Values{"goal_id": {"platform-role"}})
	page = c.post("/ai", url.Values{"mode": {"outage"}})
	mustContain(t, stepBlock(t, page, "88"), "is-open", "Pass check:", "Adviser unavailable (simulated failure)")
	mustContain(t, stepBlock(t, page, "177"), "Completed")
	mustContain(t, page, "6 milestones, 1 done")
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
	mustContain(t, start(page), `class="chip">Docker <b>intermediate</b>`, `class="chip">Linux <b>intermediate</b>`, `action="/skills"`)
	if strings.Contains(page, `id="step-13"`) {
		t.Error("Docker is known, so it should not be a milestone")
	}

	// Forget Docker: it leaves the starting point and becomes a milestone.
	page = c.post("/skills/13/remove", nil)
	if strings.Contains(start(page), `class="chip">Docker`) {
		t.Error("removed skill still shown as a starting point")
	}
	mustContain(t, stepBlock(t, page, "13"), "Docker")

	// Re-declare it from the starting-point selector: it moves back.
	page = c.post("/skills", url.Values{"skill_id": {"13"}, "level": {"2"}})
	mustContain(t, start(page), `class="chip">Docker <b>intermediate</b>`)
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

func TestEscapesUserInput(t *testing.T) {
	c := newClient(t)
	page := c.post("/profile", url.Values{"name": {"<script>x</script>"}, "years": {"1"}})
	if strings.Contains(page, "<script>x</script>") {
		t.Fatal("name was not escaped")
	}
}

func TestStaticAndUnknownRoutes(t *testing.T) {
	c := newClient(t)
	mustContain(t, c.get("/static/style.css"), ".ai-fail")
	resp, err := c.c.Get(c.srv.URL + "/nope")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("status = %d, want 404", resp.StatusCode)
	}
}
