package web_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"learnpath"
	"learnpath/internal/adviser"
	"learnpath/internal/skills"
	"learnpath/internal/store"
	"learnpath/internal/web"
)

// countingAdviser stands in for the live provider. It records every call,
// so tests can prove when the live adviser is (not) consulted.
type countingAdviser struct {
	mu     sync.Mutex
	calls  int
	last   adviser.Request
	answer func(adviser.Request) (adviser.Advice, error)
}

func (a *countingAdviser) Advise(ctx context.Context, r adviser.Request) (adviser.Advice, error) {
	a.mu.Lock()
	a.calls++
	a.last = r
	a.mu.Unlock()
	return a.answer(r)
}

func (a *countingAdviser) count() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.calls
}

// newLiveClient is newClient with a live adviser configured.
func newLiveClient(t *testing.T, live adviser.Adviser, logs io.Writer) *client {
	t.Helper()
	g, err := skills.Parse(bytes.NewReader(learnpath.SkillsJSON))
	if err != nil {
		t.Fatal(err)
	}
	lim := adviser.DefaultLimits
	lim.Timeout = 50 * time.Millisecond
	liveLim := web.LiveLimits
	liveLim.Timeout = 200 * time.Millisecond
	state := filepath.Join(t.TempDir(), "state.json")
	h, err := web.New(g, store.New(state),
		web.WithLimits(lim),
		web.WithLiveAdviser(adviser.Provider{Name: "Claude API (test-model)", Label: "Claude", Adviser: live}, liveLim),
		web.WithLogger(slog.New(slog.NewTextHandler(logs, nil))),
		web.WithClock(func() time.Time { return time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC) }),
	)
	if err != nil {
		t.Fatal(err)
	}
	srv := &httptest.Server{URL: "http://localhost"}
	return &client{t: t, srv: srv, c: &http.Client{Transport: handlerTransport{h}}, state: state}
}

func goodLive(r adviser.Request) (adviser.Advice, error) {
	a := adviser.Advice{Summary: "Live summary: start with the pipeline."}
	for _, s := range r.Steps {
		a.Tips = append(a.Tips, adviser.Tip{SkillID: s.SkillID, Text: "Live tip for " + s.Name})
	}
	a.Tips = append(a.Tips, adviser.Tip{SkillID: 999999, Text: "not a step"})
	return a, nil
}

func TestLiveAdviserNotCalledWithoutExplicitPost(t *testing.T) {
	live := &countingAdviser{answer: goodLive}
	c := newLiveClient(t, live, io.Discard)

	page := c.get("/")
	mustContain(t, page, "Get live Claude tips", `action="/ai/live"`, "live model only on request",
		"SIMULATED: fixture text, no model called")
	// The inline "Get a tip" names the live provider and posts the hidden
	// live form; it never links to a GET.
	mustContain(t, current(t, page), `<button type="submit" form="tip-live" class="tip-btn">`, "Get a tip", "· Claude API (test-model)")
	mustContain(t, page, `<form method="post" action="/ai/live#current" id="tip-live" hidden></form>`)
	mustNotContain(t, current(t, page), `href="/?tip=1`)
	c.get("/?tip=1")
	// Every state change and mode switch: none may consult the live adviser.
	c.post("/profile", url.Values{"name": {"Sam"}, "years": {"3"}})
	c.post("/skills", url.Values{"skill_id": {"152"}, "level": {"1"}})
	c.post("/goal", url.Values{"goal_id": {"platform-role"}})
	c.get(describeURL("I want to run Kubernetes with Terraform"))
	c.post("/goal/custom", url.Values{"text": {"Run on Kubernetes"}, "skill": {"88"}, "level_88": {"2"}})
	c.post("/targets", url.Values{"skill_id": {"152"}})
	c.post("/steps/177/complete", url.Values{"evidence": {"diagram"}, "confirm": {"yes"}})
	for _, m := range []string{"off", "fixture", "outage", "timeout"} {
		c.post("/ai", url.Values{"mode": {m}})
	}
	c.post("/reset", nil)
	c.get("/")
	if n := live.count(); n != 0 {
		t.Fatalf("live adviser called %d times without the live button", n)
	}

	// GET on the live route is not allowed and does not call it either.
	resp, err := c.c.Get(c.srv.URL + "/ai/live")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed || live.count() != 0 {
		t.Fatalf("GET /ai/live: status %d, calls %d", resp.StatusCode, live.count())
	}
}

func TestLiveAdviserSuccessKeepsPlanAndState(t *testing.T) {
	live := &countingAdviser{answer: goodLive}
	c := newLiveClient(t, live, io.Discard)
	c.post("/profile", url.Values{"name": {"Private Person"}, "years": {"23"}})
	c.post("/goal/custom", url.Values{"text": {"my private goal words"}, "skill": {"88"}, "level_88": {"2"}})
	before := c.get("/")
	savedBefore := c.saved()

	page := c.post("/ai/live", nil)
	if live.count() != 1 {
		t.Fatalf("live calls = %d, want 1", live.count())
	}
	mustContain(t, page, "LIVE: answer from Claude API (test-model)", "Live summary: start with the pipeline.", "1 invalid tips discarded")
	inOrder(t, current(t, page), `class="tip-box"`, "AI tip (live Claude)", "<p>Live tip for DevOps</p>", "Live answer from Claude API (test-model)")
	if strings.Contains(page, "SIMULATED: fixture text") || strings.Contains(current(t, page), "AI tip (simulated)") {
		t.Error("live output must not be labelled as the simulated fixture")
	}
	// The deterministic plan is the same before and after.
	if progress(t, page) != progress(t, before) || between(t, page, `id="gap"`, "</details>") != between(t, before, `id="gap"`, "</details>") {
		t.Error("progress or readiness changed after live tips")
	}
	for _, id := range []string{"177", "88"} {
		if got, want := stripTips(stepBlock(t, page, id)), stripTips(stepBlock(t, before, id)); got != want {
			t.Errorf("step %s changed after live tips", id)
		}
	}
	if c.saved() != savedBefore {
		t.Error("the live adviser changed the saved state")
	}
	// Only catalog data reached the provider.
	r := live.last
	if r.Steps[0].Name != "DevOps" || len(r.Known) == 0 {
		t.Errorf("request = %+v", r)
	}
	// A later GET shows the stored simulated mode again; no new call.
	mustContain(t, c.get("/"), "SIMULATED: fixture text, no model called")
	if live.count() != 1 {
		t.Errorf("live calls = %d after a GET, want 1", live.count())
	}
}

// tipParts are the only parts of a milestone the adviser may change: the
// "Get a tip" control and the tip (or its failure) under the milestone.
var tipParts = regexp.MustCompile(`(?s)<div class="tip-(box|fail)".*?</div>|<button type="submit" form="tip-live" class="tip-btn">.*?</button>`)

// stripTips removes the adviser's parts from a milestone and normalises
// whitespace, so only the deterministic content is compared.
func stripTips(block string) string {
	return strings.Join(strings.Fields(tipParts.ReplaceAllString(block, "")), " ")
}

func TestLiveAdviserFailureShowsGraphFallback(t *testing.T) {
	tests := map[string]struct {
		answer  func(adviser.Request) (adviser.Advice, error)
		wantErr string
	}{
		"rate limited": {func(adviser.Request) (adviser.Advice, error) { return adviser.Advice{}, adviser.ErrLiveRateLimited }, "429"},
		"outage":       {func(adviser.Request) (adviser.Advice, error) { return adviser.Advice{}, adviser.ErrLiveUnavailable }, "unavailable"},
		"other error":  {func(adviser.Request) (adviser.Advice, error) { return adviser.Advice{}, errors.New("HTTP 400") }, "HTTP 400"},
		"malformed":    {func(adviser.Request) (adviser.Advice, error) { return adviser.Advice{}, adviser.ErrLiveMalformed }, "expected JSON"},
		"empty":        {func(adviser.Request) (adviser.Advice, error) { return adviser.Advice{}, nil }, "no usable advice"},
		"timeout": {func(adviser.Request) (adviser.Advice, error) {
			time.Sleep(time.Second)
			return goodLive(adviser.Request{})
		}, "timed out"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			live := &countingAdviser{answer: tc.answer}
			c := newLiveClient(t, live, &logs)
			before := c.get("/")
			page := c.post("/ai/live", nil)
			mustContain(t, page, "AI adviser failed (live request; showing the graph fallback)", tc.wantErr,
				"Next step from the skill graph:</b> DevOps")
			// Inline: a truthful live status, the short graph fallback and
			// one retry that posts the live form again.
			inOrder(t, current(t, page), `class="tip-fail"`, "Tips aren’t available right now.",
				"Claude API (test-model): ", tc.wantErr, `Follow <span class="fg">the task and evidence check above</span>`,
				`<button type="submit" form="tip-live" class="retry">Try again</button>`)
			if strings.Contains(page, `class="tip-box"`) || strings.Contains(current(t, page), "simulated failure") {
				t.Error("a tip, or a simulated label, after a live failure")
			}
			if progress(t, page) != progress(t, before) || stripTips(stepBlock(t, page, "177")) != stripTips(stepBlock(t, before, "177")) {
				t.Error("progress or the current milestone changed after a failed live call")
			}
			if live.count() != 1 {
				t.Errorf("calls = %d, want exactly 1 (no retries)", live.count())
			}
			if !strings.Contains(logs.String(), "adviser failed") {
				t.Error("failure was not logged")
			}
		})
	}
}

func TestLiveAdviserCrossOriginRefused(t *testing.T) {
	live := &countingAdviser{answer: goodLive}
	c := newLiveClient(t, live, io.Discard)
	tests := map[string]struct {
		header, value string
		want          int
	}{
		"cross-site fetch":  {"Sec-Fetch-Site", "cross-site", http.StatusForbidden},
		"same-site fetch":   {"Sec-Fetch-Site", "same-site", http.StatusForbidden},
		"foreign origin":    {"Origin", "http://evil.example", http.StatusForbidden},
		"same-origin fetch": {"Sec-Fetch-Site", "same-origin", http.StatusOK},
		"matching origin":   {"Origin", c.srv.URL, http.StatusOK},
	}
	wantCalls := 0
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			req, _ := http.NewRequest(http.MethodPost, c.srv.URL+"/ai/live", strings.NewReader(""))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set(tc.header, tc.value)
			resp, err := c.c.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			resp.Body.Close()
			if tc.want == http.StatusOK {
				wantCalls++
			}
			if resp.StatusCode != tc.want || live.count() != wantCalls {
				t.Fatalf("status %d (want %d), calls %d (want %d)", resp.StatusCode, tc.want, live.count(), wantCalls)
			}
		})
	}
}

func TestLiveButtonWithoutConfiguration(t *testing.T) {
	c := newClient(t) // no live adviser configured: the judges' offline mode
	page := c.get("/")
	mustContain(t, page, "no live model", "AI guidance is simulated; no AI service is called.")
	if strings.Contains(page, "/ai/live") {
		t.Error("the live button must not be shown without configuration")
	}
	mustContain(t, c.post("/ai/live", nil), "live adviser is not configured", "SIMULATED: fixture text")
}

func TestLiveAdviserRefusesNonLocalHost(t *testing.T) {
	live := &countingAdviser{answer: goodLive}
	c := newLiveClient(t, live, io.Discard)
	req, err := http.NewRequest(http.MethodPost, c.srv.URL+"/ai/live", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "not-local.example"
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	resp, err := c.c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || live.count() != 0 {
		t.Fatalf("status %d, live calls %d; expected refusal without call", resp.StatusCode, live.count())
	}
}
