package web_test

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"learnpath"
	"learnpath/internal/adviser"
	"learnpath/internal/skills"
	"learnpath/internal/store"
	"learnpath/internal/web"
)

// suggest posts the Starting point form as it is on page, with the
// description typed in, to the Suggest button's formaction. It returns
// the response, which must be the page itself (no redirect).
func (c *client) suggest(page, about string, edit func(url.Values)) (*http.Response, string) {
	c.t.Helper()
	if !strings.Contains(page, `formaction="/start/suggest"`) {
		c.t.Fatal("no Suggest button in the Starting point form")
	}
	f := startForm(c.t, page)
	f.Set("about", about)
	if edit != nil {
		edit(f)
	}
	nc := *c.c
	nc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := nc.PostForm(c.srv.URL+"/start/suggest", f)
	if err != nil {
		c.t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		c.t.Fatalf("suggest: status %d, Location %q", resp.StatusCode, resp.Header.Get("Location"))
	}
	return resp, c.body(resp)
}

// review returns the suggestion box.
func review(t *testing.T, page string) string {
	t.Helper()
	return between(t, page, `class="suggest-box"`, "</div>\n        </div>")
}

// savedOnce writes the state file, so "nothing written" can be checked
// byte for byte.
func savedOnce(c *client) {
	c.t.Helper()
	c.post("/ai", url.Values{"mode": {"fixture"}})
}

func TestSuggestPreviewWritesNothing(t *testing.T) {
	var logs bytes.Buffer
	c := newClient(t)
	// The same app, logging to a buffer, to show the text is never logged.
	g, err := skills.Parse(bytes.NewReader(learnpath.SkillsJSON))
	if err != nil {
		t.Fatal(err)
	}
	lim := adviser.DefaultLimits
	lim.Timeout = 50 * time.Millisecond
	h, err := web.New(g, store.New(c.state), web.WithLimits(lim),
		web.WithLogger(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))))
	if err != nil {
		t.Fatal(err)
	}
	c.c = &http.Client{Transport: handlerTransport{h}}

	savedOnce(c)
	page := c.get("/")
	before := c.saved()
	info, _ := os.Stat(c.state)
	readyBefore, _ := readyCount(t, page)

	resp, page := c.suggest(page, "I run Kubernetes in production and use Docker every day. Zebracorn.", func(f url.Values) {
		f.Set("name", "Typed but not saved")
	})
	if resp.Header.Get("Cache-Control") != "no-store" || resp.Request.URL.RawQuery != "" {
		t.Errorf("Cache-Control %q, URL %q", resp.Header.Get("Cache-Control"), resp.Request.URL)
	}
	mustContain(t, page, `<details class="pop start" id="start" open>`,
		`placeholder="In your own words, e.g. I use Docker every day and have tried kubectl once.">I run Kubernetes in production and use Docker every day. Zebracorn.</textarea>`,
		`<input name="name" value="Typed but not saved"`, "Suggest again", "Confirm and save",
		"Keyword matching on this server, not AI.", "Other skills this goal uses")
	box := review(t, page)
	mustContain(t, box, "2 skills found in your description", "Nothing is saved until you confirm.",
		"“Kubernetes in production” · new", "“Docker every day” · was Intermediate")
	inOrder(t, box, `value="13" checked`, `value="88" checked`) // goal (learning) order

	if c.saved() != before {
		t.Error("a suggestion changed the saved state")
	}
	if after, _ := os.Stat(c.state); !after.ModTime().Equal(info.ModTime()) {
		t.Error("a suggestion rewrote the state file")
	}
	if n, _ := readyCount(t, page); n != readyBefore {
		t.Errorf("readiness %d in the preview, want %d (unchanged)", n, readyBefore)
	}
	mustContain(t, stepBlock(t, page, "88"), "Kubernetes") // still a milestone
	if strings.Contains(logs.String(), "Zebracorn") || strings.Contains(logs.String(), "production") {
		t.Errorf("learner text reached the log: %s", logs.String())
	}
	// A fresh page load knows nothing of the preview.
	mustNotContain(t, c.get("/"), "Zebracorn", "found in your description")
}

func TestSuggestConfirmMergesChosenSkills(t *testing.T) {
	c := newClient(t)
	complete(c, "177") // DevOps: earned progress that must survive
	page := c.get("/")
	mustContain(t, current(t, page), "Kubernetes")
	if n, total := readyCount(t, page); n != 3 || total != 4 {
		t.Fatalf("readiness %d of %d before, want 3 of 4", n, total)
	}

	_, page = c.suggest(page, "I run Kubernetes in production. I use Docker every day. Git? Not really. Terraform looks interesting.", nil)
	box := review(t, page)
	mustContain(t, box, "3 skills found in your description",
		`value="88" checked`, `value="13" checked`, "“Terraform” · not needed for this goal · only mentioned")
	mustNotContain(t, box, `value="152" checked`, `value="233"`)

	// The learner lowers Kubernetes to Intermediate and confirms.
	f := startForm(t, page)
	if f.Get("level_88") != "3" || f.Get("level_13") != "3" || f.Get("level_152") != "1" {
		t.Fatalf("rendered levels %v", f)
	}
	f.Set("level_88", "2")
	page = c.post("/start", f)
	mustContain(t, page, "Profile saved. Readiness went from 3 to 4 of 4 skills. 1 milestone no longer needed.")
	if strings.Contains(page, `id="step-88"`) {
		t.Error("Kubernetes is still a milestone after confirming it")
	}
	if n, _ := readyCount(t, page); n != 4 {
		t.Errorf("readiness %d after confirming, want 4", n)
	}

	// Only the confirmed entries changed.
	for id, want := range map[int]int{88: 2, 13: 3, 204: 2, 233: 3, 97: 1, 152: 0} {
		if got := c.declared(id); got != want {
			t.Errorf("skill %d saved at %d, want %d", id, got, want)
		}
	}
	saved := c.saved()
	mustContain(t, saved, `"name": "Sample learner"`, `"evidence": "done 177"`, `"goal_id": "k8s-stack"`)
	if strings.Contains(saved, "I run Kubernetes in production") || strings.Contains(saved, "I use Docker every day") || strings.Contains(saved, "Terraform looks interesting") {
		t.Error("the description was saved")
	}
	mustContain(t, stepBlock(t, page, "177"), "DevOps")
}

func TestSuggestUntickedOrSkippedIsNotSaved(t *testing.T) {
	c := newClient(t)
	_, page := c.suggest(c.get("/"), "I know Kubernetes", nil)
	mustContain(t, review(t, page), "“know Kubernetes” · new · level not stated, check it", `value="88" checked`)
	f := startForm(t, page)
	if f.Get("level_88") != "1" {
		t.Errorf("unstated level starts at %q, want Beginner (1)", f.Get("level_88"))
	}
	f["known"] = without(f["known"], "88")
	c.post("/start", f)
	if c.declared(88) != 0 || c.declared(13) != 2 {
		t.Errorf("unticked suggestion saved: Kubernetes %d, Docker %d", c.declared(88), c.declared(13))
	}

	// Hedged words are offered, unticked, and say why.
	_, page = c.suggest(c.get("/"), "I think I know Kubernetes", nil)
	mustContain(t, review(t, page), "you sounded unsure")
	mustNotContain(t, review(t, page), `value="88" checked`)
}

// without returns list without v.
func without(list []string, v string) []string {
	var out []string
	for _, x := range list {
		if x != v {
			out = append(out, x)
		}
	}
	return out
}

func TestSuggestNoMatchAndFallback(t *testing.T) {
	c := newClient(t)
	savedOnce(c)
	before := c.saved()

	// The goal is Kubernetes, but wanting it is not knowing it.
	for _, about := range []string{"I like building web apps", "I want to learn Kubernetes", "Never used Kubernetes"} {
		_, page := c.suggest(c.get("/"), about, nil)
		mustContain(t, page, "No skills we track showed up in that description.", `<details class="manual" open>`,
			`name="row" value="88"`, "Save profile")
		mustNotContain(t, page, `class="suggest-box"`, "Confirm and save")
	}

	// Bad input is reported; manual picking stays open; nothing is written.
	cases := map[string]func(url.Values){
		"describe what you know in 1-300 characters": func(f url.Values) { f.Set("about", "  ") },
		"describe what you know in 1-300":            func(f url.Values) { f.Set("about", strings.Repeat("Docker ", 60)) },
		"unknown skill 99999":                        func(f url.Values) { f.Add("row", "99999"); f.Add("known", "99999") },
		"level must be":                              func(f url.Values) { f.Set("level_13", "9") },
		"years must be a number":                     func(f url.Values) { f.Set("years", "many") },
		"name must be":                               func(f url.Values) { f.Set("name", "") },
	}
	for want, edit := range cases {
		_, page := c.suggest(c.get("/"), "I use Docker daily", edit)
		mustContain(t, between(t, page, `id="start"`, "</form>"), `role="alert">invalid input: `+want, `<details class="manual" open>`)
	}
	if c.saved() != before {
		t.Error("an invalid suggestion changed the state")
	}

	// Manual fallback: tick Kubernetes by hand and save.
	_, page := c.suggest(c.get("/"), "nothing we track", nil)
	f := startForm(t, page)
	f.Add("known", "88")
	f.Set("level_88", "2")
	page = c.post("/start", f)
	mustContain(t, page, "Profile saved. Readiness went from 2 to 3 of 4 skills.")
	if c.declared(88) != 2 {
		t.Errorf("manual pick saved at %d, want 2", c.declared(88))
	}
}

func TestSuggestFormConventions(t *testing.T) {
	c := newClient(t)
	page := c.get("/")
	menu := between(t, page, `id="start"`, "</form>")
	// Enter in Name or Years still saves: the first submit button has no
	// formaction. The Suggest button skips browser validation only.
	inOrder(t, menu, `<button type="submit" class="implicit-submit" tabindex="-1" aria-hidden="true">Save profile</button>`,
		`<textarea id="about-text" name="about" rows="3" maxlength="300"`, `formaction="/start/suggest" formnovalidate>`, "Suggest skills",
		`<details class="manual">`, "Pick skills yourself · Docker, Linux")
	mustNotContain(t, menu, "found in your description", "No skills we track")

	// Output is escaped.
	_, page = c.suggest(page, `<script>alert(1)</script> I use Docker "daily"`, nil)
	mustNotContain(t, page, "<script>alert(1)")
	mustContain(t, page, "&lt;script&gt;alert(1)&lt;/script&gt;", "“Docker &#34;daily”")

	// A GET is not a route for it.
	resp, err := c.c.Get(c.srv.URL + "/start/suggest")
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET /start/suggest: %d", resp.StatusCode)
	}
}
