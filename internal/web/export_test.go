package web_test

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// getRaw fetches path and returns the response with its body read.
func (c *client) getRaw(path string) (*http.Response, string) {
	c.t.Helper()
	resp, err := c.c.Get(c.srv.URL + path)
	if err != nil {
		c.t.Fatal(err)
	}
	return resp, c.body(resp)
}

// TestRecordExport walks the download: an empty sample record, then real
// finished work with hostile evidence. The file holds exactly the listed
// fields, escapes everything, and downloading changes nothing.
func TestRecordExport(t *testing.T) {
	c := newClient(t)
	page := c.get("/")
	mustNotContain(t, page, `href="/record.md"`) // nothing to export yet

	resp, md := c.getRaw("/record.md")
	for k, want := range map[string]string{
		"Content-Type":           "text/markdown; charset=utf-8",
		"Content-Disposition":    `attachment; filename="learnpath-record-2026-12-06.md"`,
		"X-Content-Type-Options": "nosniff",
		"Cache-Control":          "no-store",
	} {
		if got := resp.Header.Get(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	mustContain(t, md, "# LearnPath learning record", "**Self-checked, not certified.**", "not a certificate",
		"**Example data.** This record belongs to the synthetic sample learner", "## Finished milestones (0)", "No milestones finished yet.")

	// Finish one milestone with evidence that tries every Markdown trick.
	evil := "<img src=x onerror=alert(1)> [proof](javascript:alert(1)) **done** ![i](http://x/i.png) `code`\n# heading\n- item | a & b"
	c.post("/steps/177/complete", url.Values{"evidence": {evil}, "confirm": {"yes"}})
	// Leave the sample: a profile of the learner's own (synthetic test data).
	c.post("/start", url.Values{"name": {"Test Learner"}, "years": {"7"}})

	page = c.get("/")
	rec := between(t, page, `<details id="record"`, "</details>")
	mustContain(t, rec, `href="/record.md" download aria-describedby="export-what export-privacy"`,
		"Your finished work and its evidence checks", "Self-checked, not certified.",
		"Downloads to this device only.", "your name and years, unfinished milestones, AI tips and drafts you did not use, settings")

	saved := c.saved()
	_, md = c.getRaw("/record.md")
	if c.saved() != saved {
		t.Fatal("exporting changed saved state")
	}
	inOrder(t, md, "# LearnPath learning record", "Exported 6 December 2026", "Current goal: Run my containers on Kubernetes",
		"Included for each milestone: skill and level reached", "## Finished milestones (1)",
		"1. **DevOps**, beginner level", "Goal: Run my containers on Kubernetes", "Finished: 2026-12-06",
		`Evidence (self-reported): \<img src=x onerror=alert(1)\> \[proof\](javascript:alert(1)) \*\*done\*\* !\[i\](http://x/i.png) \`+"`code\\`"+` # heading - item \| a \& b`)
	mustNotContain(t, md, "Example data", "Test Learner", "7 yrs", "**Kubernetes**", " <img", "\n# heading", "\n- item", "simulated", "http://127.0.0.1")
	for _, line := range strings.Split(md, "\n") {
		if strings.HasPrefix(line, "#") && !strings.HasPrefix(line, "# LearnPath") && !strings.HasPrefix(line, "## Finished") {
			t.Errorf("learner text produced a heading: %q", line)
		}
	}

	// Download is GET only and never a form action.
	resp, err := c.c.PostForm(c.srv.URL+"/record.md", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("POST /record.md = %d", resp.StatusCode)
	}
}
