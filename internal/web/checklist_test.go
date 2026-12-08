package web_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"learnpath"
	"learnpath/internal/adviser"
	"learnpath/internal/learning"
	"learnpath/internal/skills"
	"learnpath/internal/store"
	"learnpath/internal/web"
)

// fixtureChecklists is the offline catalog with synthetic mini-tasks. The
// exercise rows are the delivered skills.enriched.json, unchanged, when it
// is embedded (else a synthetic stand-in); only the mini-task text is made
// up, and only here in tests. It never ships.
func fixtureChecklists(t *testing.T) *learning.Catalog {
	t.Helper()
	return fixtureChecklistsWith(t, nil)
}

// fixtureChecklistsWith is fixtureChecklists with some mini-task texts
// replaced, keyed by "<skill id>/<task id>".
func fixtureChecklistsWith(t *testing.T, texts map[string]string) *learning.Catalog {
	t.Helper()
	en, ok := learnpath.EnrichedJSON()
	if !ok {
		var nodes []map[string]any
		if err := json.Unmarshal(learnpath.SkillsJSON, &nodes); err != nil {
			t.Fatal(err)
		}
		for _, n := range nodes {
			n["exercise"] = map[string]string{"outcome": fmt.Sprintf("Catalog outcome for %s", n["name"]), "task": "Catalog task.", "pass_check": "Catalog check."}
		}
		en, _ = json.Marshal(nodes)
	}
	var nodes []map[string]any
	if err := json.Unmarshal(en, &nodes); err != nil {
		t.Fatal(err)
	}
	for _, n := range nodes {
		var tasks []map[string]string
		for _, id := range learning.MiniTaskIDs {
			text := fmt.Sprintf("Fixture %s step for %s (%v).", id, n["name"], n["id"])
			if v, ok := texts[fmt.Sprintf("%v/%s", n["id"], id)]; ok {
				text = v
			}
			tasks = append(tasks, map[string]string{"id": id, "text": text})
		}
		n["exercise"].(map[string]any)["mini_tasks"] = tasks
	}
	cl, err := json.Marshal(nodes)
	if err != nil {
		t.Fatal(err)
	}
	cat, err := learning.ParseChecklists(learnpath.SkillsJSON, en, cl)
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

// newChecklistServer serves the state file at state with the checklist
// fixture, and an exercise generator when w is set. Two servers on one
// file stand for a process restart.
func newChecklistServer(t *testing.T, cat *learning.Catalog, w adviser.ExerciseWriter, state string) *client {
	t.Helper()
	g, err := skills.Parse(bytes.NewReader(learnpath.SkillsJSON))
	if err != nil {
		t.Fatal(err)
	}
	opts := []web.Option{
		web.WithCatalog(cat),
		web.WithLogger(slog.New(slog.NewTextHandler(io.Discard, nil))),
		web.WithClock(func() time.Time { return time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC) }),
	}
	if w != nil {
		lim := web.LiveLimits
		lim.Timeout = 200 * time.Millisecond
		opts = append(opts, web.WithLiveAdviser(adviser.Provider{Name: genName, Label: "local Ollama", Adviser: adviser.Fixture{}}, lim),
			web.WithExerciseWriter(genName, w))
	}
	h, err := web.New(g, store.New(state), opts...)
	if err != nil {
		t.Fatal(err)
	}
	return &client{t: t, srv: &httptest.Server{URL: "http://localhost"}, c: &http.Client{Transport: handlerTransport{h}}, state: state}
}

func newChecklistClient(t *testing.T, w adviser.ExerciseWriter) *client {
	t.Helper()
	c := newChecklistServer(t, fixtureChecklists(t), w, filepath.Join(t.TempDir(), "state.json"))
	c.post("/ai", url.Values{"mode": {store.DefaultAIMode}}) // writes the sample state file
	return c
}

// finishForm returns the rendered finish form of a milestone.
func finishForm(t *testing.T, page, id string) string {
	t.Helper()
	start := `<form method="post" action="/steps/` + id + `/complete"`
	return start + between(t, page, start, "</form>") + "</form>"
}

var tickRE = regexp.MustCompile(`<input type="checkbox" class="cbox" name="task" value="(\w+)"( checked)?>`)

// ticked lists the checked mini-task boxes in a form.
func ticked(form string) []string {
	var out []string
	for _, m := range tickRE.FindAllStringSubmatch(form, -1) {
		if m[2] != "" {
			out = append(out, m[1])
		}
	}
	return out
}

// sendForm posts a rendered finish form the way a browser does with the
// given boxes ticked: to action (the form's own, or a button's
// formaction), with its hidden fields plus extra.
func (c *client) sendForm(form, action string, tasks []string, extra url.Values) string {
	c.t.Helper()
	vals := formValues(form)
	vals.Del("task")
	for _, id := range tasks {
		vals.Add("task", id)
	}
	for k, v := range extra {
		vals[k] = v
	}
	return c.post(action, vals)
}

// saveTicks presses "Save ticks" on a milestone with the given boxes ticked.
func (c *client) saveTicks(page, id string, tasks ...string) string {
	c.t.Helper()
	form := finishForm(c.t, page, id)
	action := "/steps/" + id + "/checklist"
	if !strings.Contains(form, `formaction="`+action+`" formnovalidate`) {
		c.t.Fatalf("no Save ticks button for %s", id)
	}
	return c.sendForm(form, action, tasks, nil)
}

// finishWith presses "Finish milestone" with evidence, the pass check
// confirmed and the given boxes ticked.
func (c *client) finishWith(page, id string, tasks ...string) string {
	c.t.Helper()
	return c.sendForm(finishForm(c.t, page, id), "/steps/"+id+"/complete", tasks,
		url.Values{"evidence": {"pipeline.md"}, "confirm": {"yes"}})
}

// TestChecklistInlineOnCurrentMilestone: the current milestone shows its
// three mini-tasks as native, labelled checkboxes inside the open exercise,
// with one count; closed and locked milestones show none, and the roadmap
// progress and readiness do not count ticks.
func TestChecklistInlineOnCurrentMilestone(t *testing.T) {
	c := newChecklistClient(t, nil)
	page := c.get("/")
	cur := current(t, page)
	form := finishForm(t, page, "177")
	mustContain(t, form,
		`<fieldset class="practice-checklist" aria-describedby="mini-note-177">`,
		`<legend class="mini-head">Mini-tasks <span class="mini-count" id="mini-count-177">0 of 3 done</span></legend>`,
		`<label class="tick mini-item"><input type="checkbox" class="cbox" name="task" value="setup"> <span class="mini-text">Fixture setup step for DevOps (177).</span></label>`,
		`value="build"> <span class="mini-text">Fixture build step for DevOps (177).</span>`,
		`value="verify"> <span class="mini-text">Fixture verify step for DevOps (177).</span>`,
		`<input type="hidden" name="level" value="1">`,
		`Finishing needs all 3.`)
	// Finish comes first, so Enter in the evidence field finishes; Save
	// ticks skips the evidence fields' required check.
	inOrder(t, form, `name="evidence"`, `name="confirm"`, `Finish milestone`,
		`<button type="submit" class="mini-save" formaction="/steps/177/checklist" formnovalidate aria-describedby="mini-count-177">Save ticks</button>`)
	mustContain(t, cur, `Evidence check`) // the evidence check stays its own block
	if n := strings.Count(page, " of 3 done"); n != 1 {
		t.Errorf("mini-task count shown %d times, want once", n)
	}
	mustNotContain(t, stepBlock(t, page, "88"), `name="task"`, "Mini-tasks")
	if got := progress(t, page); got != "0 of 2 milestones done" {
		t.Errorf("progress = %q", got)
	}
	// Without the checklist artifact the page is as before.
	plain := newAltClient(t, nil, syntheticCatalog(t), io.Discard).get("/")
	mustNotContain(t, plain, "Mini-tasks", `name="task"`, "Save ticks")
}

// TestChecklistPartialSaveSurvivesReloadAndRestart: partial ticks persist
// across reloads and a new server process, a repeated save adds nothing,
// and ticks never change readiness or progress.
func TestChecklistPartialSaveSurvivesReloadAndRestart(t *testing.T) {
	c := newChecklistClient(t, nil)
	page := c.get("/")
	n0, total := readyCount(t, page)

	page = c.saveTicks(page, "177", "verify", "setup")
	mustContain(t, page, "Mini-tasks saved for DevOps: 2 of 3 done.")
	if got := ticked(finishForm(t, page, "177")); strings.Join(got, ",") != "setup,verify" {
		t.Fatalf("ticked after save = %v", got)
	}
	mustContain(t, finishForm(t, page, "177"), `id="mini-count-177">2 of 3 done`)
	if got := progress(t, page); got != "0 of 2 milestones done" {
		t.Errorf("ticks changed progress: %q", got)
	}
	if n, tt := readyCount(t, page); n != n0 || tt != total {
		t.Errorf("ticks changed readiness: %d of %d", n, tt)
	}

	saved := c.saved()
	if strings.Count(saved, `"variant"`) != 1 {
		t.Fatalf("want one checklist entry:\n%s", saved)
	}
	c.saveTicks(c.get("/"), "177", "setup", "verify")
	if c.saved() != saved {
		t.Fatal("saving the same ticks again changed the state file")
	}

	reload := c.get("/")
	if got := ticked(finishForm(t, reload, "177")); strings.Join(got, ",") != "setup,verify" {
		t.Fatalf("ticked after reload = %v", got)
	}
	restarted := newChecklistServer(t, fixtureChecklists(t), nil, c.state)
	if got := ticked(finishForm(t, restarted.get("/"), "177")); strings.Join(got, ",") != "setup,verify" {
		t.Fatalf("ticked after restart = %v", got)
	}
}

// TestFinishNeedsEveryMiniTask: finishing with 2 of 3 is refused with the
// reason, gives no credit, and keeps the 2 ticks it was sent; unticking
// works until the milestone is finished; all 3 finish it.
func TestFinishNeedsEveryMiniTask(t *testing.T) {
	c := newChecklistClient(t, nil)
	page := c.finishWith(c.get("/"), "177", "setup", "build")
	mustContain(t, page, `role="alert">invalid input: tick all 3 mini-tasks before finishing (2 of 3 done)`)
	if got := progress(t, page); got != "0 of 2 milestones done" {
		t.Fatalf("progress after refused finish = %q", got)
	}
	if strings.Contains(c.saved(), `"completed"`) {
		t.Fatal("a refused finish was recorded")
	}
	if got := ticked(finishForm(t, page, "177")); strings.Join(got, ",") != "setup,build" {
		t.Fatalf("ticks sent with the refused finish were not kept: %v", got)
	}

	// Untick one before finishing.
	page = c.saveTicks(page, "177", "setup")
	mustContain(t, page, "Mini-tasks saved for DevOps: 1 of 3 done.")
	if got := ticked(finishForm(t, page, "177")); strings.Join(got, ",") != "setup" {
		t.Fatalf("after untick = %v", got)
	}
	// Ticks saved alone never finish the milestone.
	page = c.saveTicks(page, "177", "setup", "build", "verify")
	if got := progress(t, page); got != "0 of 2 milestones done" {
		t.Fatalf("ticking all 3 finished the milestone: %q", got)
	}

	page = c.finishWith(page, "177", "setup", "build", "verify")
	mustContain(t, page, "Milestone finished.")
	if got := progress(t, page); got != "1 of 2 milestones done" {
		t.Fatalf("progress = %q", got)
	}
	// The finished row shows no checklist; the next milestone starts at 0.
	mustNotContain(t, stepBlock(t, page, "177"), "Mini-tasks", `name="task"`)
	mustContain(t, finishForm(t, page, "88"), `id="mini-count-88">0 of 3 done`)
	if n := strings.Count(page, " of 3 done"); n != 1 {
		t.Errorf("mini-task count shown %d times, want once", n)
	}
	// Mark not done brings the ticks back, as saved.
	page = c.post("/steps/177/undo", nil)
	mustContain(t, finishForm(t, page, "177"), `id="mini-count-177">3 of 3 done`)
}

// TestChecklistStaleOrBadFormsChangeNothing: a form rendered for another
// level or exercise, unknown or too many tasks, a locked or finished
// milestone and a cross-site post are all refused without a write.
func TestChecklistStaleOrBadFormsChangeNothing(t *testing.T) {
	c := newChecklistClient(t, nil)
	old := c.get("/")
	form := finishForm(t, old, "177")
	c.saveTicks(old, "177", "setup")
	before := c.saved()

	refused := func(name, action string, vals url.Values, want string) {
		t.Helper()
		page := c.post(action, vals)
		mustContain(t, page, html.EscapeString(want))
		if c.saved() != before {
			t.Fatalf("%s: state changed", name)
		}
	}
	vals := func(edit func(url.Values)) url.Values {
		v := formValues(form)
		v.Del("task")
		v.Add("task", "build")
		edit(v)
		return v
	}
	stale := learning.ErrStalePage.Error()
	refused("wrong level", "/steps/177/checklist", vals(func(v url.Values) { v.Set("level", "3") }), stale)
	refused("wrong variant", "/steps/177/checklist", vals(func(v url.Values) { v.Set("variant", "builtin-0000000000000000") }), stale)
	refused("wrong checklist", "/steps/177/checklist", vals(func(v url.Values) { v.Set("checklist", "builtin-0000000000000000") }), stale)
	refused("no level", "/steps/177/checklist", vals(func(v url.Values) { v.Del("level") }), stale)
	refused("unknown task", "/steps/177/checklist", vals(func(v url.Values) { v.Set("task", "deploy") }), "unknown mini-task")
	refused("too many", "/steps/177/checklist", vals(func(v url.Values) { v["task"] = []string{"setup", "build", "verify", "setup"} }), "too many mini-tasks")
	refused("other step's form", "/steps/88/checklist", vals(func(url.Values) {}), stale)
	refused("locked step", "/steps/88/checklist", vals(func(v url.Values) { v.Set("level", "2"); v.Del("variant") }), "finish DevOps first")
	refused("not in path", "/steps/92/checklist", vals(func(url.Values) {}), "SQL is not in this roadmap")
	refused("finish with stale level", "/steps/177/complete",
		vals(func(v url.Values) { v.Set("level", "3"); v.Set("evidence", "x"); v.Set("confirm", "yes") }), stale)

	// A tab left open across a goal switch that raises DevOps to advanced
	// cannot tick or finish the advanced milestone.
	c.post("/goal/custom", url.Values{"text": {"Lead DevOps practice"}, "skill": {"177"}, "level_177": {"3"}})
	before = c.saved()
	refused("goal switched", "/steps/177/checklist", vals(func(url.Values) {}), stale)
	refused("finish after goal switch", "/steps/177/complete", vals(func(v url.Values) {
		v["task"] = []string{"setup", "build", "verify"}
		v.Set("evidence", "x")
		v.Set("confirm", "yes")
	}), stale)
	// The advanced milestone starts its own checklist at 0.
	mustContain(t, finishForm(t, c.get("/"), "177"), `id="mini-count-177">0 of 3 done`, `<input type="hidden" name="level" value="3">`)

	// Cross-site posts are refused before reading the form.
	for _, path := range []string{"/steps/177/checklist", "/steps/177/complete"} {
		req, _ := http.NewRequest(http.MethodPost, c.srv.URL+path, strings.NewReader(vals(func(url.Values) {}).Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Sec-Fetch-Site", "cross-site")
		resp, err := c.c.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden || c.saved() != before {
			t.Fatalf("cross-site %s: status %d", path, resp.StatusCode)
		}
	}
}

// TestChecklistCarriesAcrossGoalSwitch: ticks follow the skill, level and
// exercise to another goal with that milestone, and come back with the
// first goal; nothing is duplicated.
func TestChecklistCarriesAcrossGoalSwitch(t *testing.T) {
	c := newChecklistClient(t, nil)
	c.saveTicks(c.get("/"), "177", "setup", "build")
	page := c.post("/goal", url.Values{"goal_id": {"platform-role"}})
	mustContain(t, page, titleHTML("Platform engineer"))
	mustContain(t, finishForm(t, page, "177"), `id="mini-count-177">2 of 3 done`)
	page = c.post("/goal", url.Values{"goal_id": {"k8s-stack"}})
	if got := ticked(finishForm(t, page, "177")); strings.Join(got, ",") != "setup,build" {
		t.Fatalf("ticks after switching back = %v", got)
	}
	if strings.Count(c.saved(), `"variant"`) != 1 {
		t.Fatal("goal switches duplicated the checklist entry")
	}
}

// TestChecklistInReadyRow: a ready milestone that is not the current one
// keeps its checklist inside its closed row; saving from there reopens
// that row, and its finish needs the ticks too.
func TestChecklistInReadyRow(t *testing.T) {
	c := newChecklistClient(t, nil)
	page := c.post("/goal", url.Values{"goal_id": {"platform-role"}})
	row := stepBlock(t, page, "1183")
	mustContain(t, row, `<details class="ms-row">`, `id="mini-count-1183">0 of 3 done`)
	page = c.saveTicks(page, "1183", "setup")
	mustContain(t, page, "Mini-tasks saved for GitHub Actions: 1 of 3 done.")
	mustContain(t, stepBlock(t, page, "1183"), `<details class="ms-row" open>`, `id="mini-count-1183">1 of 3 done`)
	page = c.finishWith(page, "1183", "setup")
	mustContain(t, page, "tick all 3 mini-tasks before finishing (1 of 3 done)")
	page = c.finishWith(page, "1183", "setup", "build", "verify")
	mustContain(t, page, "Milestone finished.")
}

// TestGeneratedAlternativeKeepsBuiltinTicksSeparate: previewing, declining
// and accepting a generated exercise never touches the built-in ticks; the
// accepted exercise shows no checklist and inherits none; a tab still
// showing the built-in checklist cannot tick or finish it; going back to
// the built-in exercise shows the ticks again.
func TestGeneratedAlternativeKeepsBuiltinTicksSeparate(t *testing.T) {
	c := newChecklistClient(t, &mockWriter{answer: goodDraft})
	builtinPage := c.saveTicks(c.get("/"), "177", "setup", "build")
	before := c.saved()

	loc, draft := c.generate("177")
	mustContain(t, draft, "Generated alternative · "+genName+" · not saved",
		"It has no mini-tasks; if you use it, finishing needs the evidence check only, and your built-in mini-task ticks stay saved.")
	if got := ticked(finishForm(t, draft, "177")); strings.Join(got, ",") != "setup,build" {
		t.Fatalf("draft preview hid the built-in ticks: %v", got)
	}
	if c.get(loc) == "" || c.saved() != before {
		t.Fatal("previewing a draft changed saved state")
	}
	kept := c.get("/#current") // "Keep the built-in exercise"
	if got := ticked(finishForm(t, kept, "177")); strings.Join(got, ",") != "setup,build" || c.saved() != before {
		t.Fatalf("declining the draft changed the ticks: %v", got)
	}

	page := c.submit(draft, ">Use this exercise<", nil)
	cur := current(t, page)
	mustContain(t, cur, "Generated alternative · "+genName,
		"Its mini-tasks: 2 of 3 ticked, kept for when you switch back. The generated exercise has no mini-tasks; finishing it needs the evidence check only.")
	mustNotContain(t, finishForm(t, page, "177"), "<fieldset", `name="task"`, "Save ticks", `name="checklist"`)
	if !strings.Contains(c.saved(), `"setup",`) {
		t.Fatal("accepting the alternative dropped the built-in ticks")
	}

	// The old built-in tab: its ticks and its finish are refused.
	afterUse := c.saved()
	mustContain(t, c.saveTicks(builtinPage, "177", "setup", "build", "verify"), html.EscapeString(learning.ErrStalePage.Error()))
	mustContain(t, c.finishWith(builtinPage, "177", "setup", "build", "verify"), html.EscapeString(learning.ErrStalePage.Error()))
	if c.saved() != afterUse {
		t.Fatal("a stale built-in tab changed state")
	}

	// Back to the built-in exercise: the same 2 ticks.
	page = c.submit(page, "Use the built-in exercise again", nil)
	if got := ticked(finishForm(t, page, "177")); strings.Join(got, ",") != "setup,build" {
		t.Fatalf("ticks after going back = %v", got)
	}
}

// TestGeneratedAlternativeFinishesWithoutChecklist: the limit is honest and
// one-way: the generated exercise finishes on its evidence check alone.
func TestGeneratedAlternativeFinishesWithoutChecklist(t *testing.T) {
	c := newChecklistClient(t, &mockWriter{answer: goodDraft})
	_, draft := c.generate("177")
	page := c.submit(draft, ">Use this exercise<", nil)
	page = c.submit(page, "Finish milestone", url.Values{"evidence": {"script.sh"}, "confirm": {"yes"}})
	if got := progress(t, page); got != "1 of 2 milestones done" {
		t.Fatalf("progress = %q", got)
	}
}

// TestEarlierCompletionsStayWithChecklists: a record saved before
// checklists existed loads unchanged: the finished milestone stays done
// with its evidence, readiness keeps its credit, and only the next
// milestone shows a checklist.
func TestEarlierCompletionsStayWithChecklists(t *testing.T) {
	old := newClient(t)
	complete(old, "177")
	saved := old.saved()

	c := newChecklistServer(t, fixtureChecklists(t), nil, old.state)
	page := c.get("/")
	if got := progress(t, page); got != "1 of 2 milestones done" {
		t.Fatalf("progress = %q", got)
	}
	if n, total := readyCount(t, page); n != 3 || total != 4 {
		t.Fatalf("readiness = %d of %d", n, total)
	}
	mustContain(t, stepBlock(t, page, "177"), "Evidence: “done 177”")
	mustNotContain(t, stepBlock(t, page, "177"), "Mini-tasks")
	mustContain(t, finishForm(t, page, "88"), `id="mini-count-88">0 of 3 done`)
	if c.saved() != saved {
		t.Fatal("loading with checklists rewrote the record")
	}
}

// TestRecordExportDoesNotMutateWithTicks: downloading the record reads
// state and changes nothing, partial ticks included.
func TestRecordExportDoesNotMutateWithTicks(t *testing.T) {
	c := newChecklistClient(t, nil)
	page := c.finishWith(c.get("/"), "177", "setup", "build", "verify")
	c.saveTicks(page, "88", "setup")
	before := c.saved()
	for range 2 {
		resp, body := c.getRaw("/record.md")
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, "pipeline.md") {
			t.Fatalf("export: %d\n%s", resp.StatusCode, body)
		}
	}
	if c.saved() != before {
		t.Fatal("exporting the record changed saved state")
	}
}

// TestChecklistTextIsEscaped: mini-task text is data; markup in it is shown
// as text, never rendered.
func TestChecklistTextIsEscaped(t *testing.T) {
	cat := fixtureChecklistsWith(t, map[string]string{"177/build": `Write <script>alert("x")</script> & a "quoted" step`})
	c := newChecklistServer(t, cat, nil, filepath.Join(t.TempDir(), "state.json"))
	form := finishForm(t, c.get("/"), "177")
	mustContain(t, form, `<span class="mini-text">Write &lt;script&gt;alert(&#34;x&#34;)&lt;/script&gt; &amp; a &#34;quoted&#34; step</span>`)
	mustNotContain(t, form, "<script>")
}
