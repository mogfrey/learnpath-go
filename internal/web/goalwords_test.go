package web_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	"learnpath/internal/adviser"
)

var altGenAction = regexp.MustCompile(`action="/steps/(\d+)/alternative" id="alt-gen"`)

// TestGenerateSendsLearnerGoalWords drives the real Ollama provider against
// an in-process loopback server. The concise title stays "Learn Python",
// but the request carries the learner's confirmed wording, exactly, in its
// own data field; no name or completion evidence; and nothing is saved
// until the learner accepts the draft.
func TestGenerateSendsLearnerGoalWords(t *testing.T) {
	const words = "Automate expense reports with Python"
	var (
		mu     sync.Mutex
		bodies []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
		json.NewEncoder(w).Encode(map[string]any{"done": true, "done_reason": "stop", "message": map[string]string{
			"role": "assistant", "content": `{"outcome":"Total a month of expense receipts","task":"Read a CSV of made-up receipts and print totals per category.","pass_check":"The printed totals match a hand sum of the sample file."}`}})
	}))
	defer srv.Close()
	o, err := adviser.NewOllama(adviser.OllamaConfig{URL: srv.URL, Model: "qwen3:4b"})
	if err != nil {
		t.Fatal(err)
	}
	c := newAltClient(t, o, nil, io.Discard)
	complete(c, "177") // completion evidence that must never be sent
	page := c.post("/goal/custom", url.Values{"text": {words}, "skill": {"75"}, "level_75": {"1"}})
	mustContain(t, page, titleHTML("Learn Python"))
	m := altGenAction.FindStringSubmatch(page)
	if m == nil {
		t.Fatal("no generate button on the Python roadmap")
	}

	before := c.saved()
	if !strings.Contains(before, "done 177") {
		t.Fatal("setup: completion evidence was not saved")
	}
	_, draftPage := c.generate(m[1])
	mustContain(t, draftPage, "Total a month of expense receipts")
	if after := c.saved(); after != before {
		t.Errorf("state changed before the draft was accepted:\nbefore %s\nafter  %s", before, after)
	}
	if !strings.Contains(before, `"text": "`+words+`"`) && !strings.Contains(before, `"text":"`+words+`"`) {
		t.Errorf("saved goal text is not the learner's exact words: %s", before)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 1 {
		t.Fatalf("%d model requests, want 1", len(bodies))
	}
	var req struct {
		Messages []struct{ Role, Content string } `json:"messages"`
	}
	if err := json.Unmarshal([]byte(bodies[0]), &req); err != nil || len(req.Messages) != 2 {
		t.Fatalf("request %s: %v", bodies[0], err)
	}
	if req.Messages[0].Role != "system" || strings.Contains(req.Messages[0].Content, "expense") {
		t.Error("learner words must not be in the system message")
	}
	var in map[string]any
	if err := json.Unmarshal([]byte(req.Messages[1].Content), &in); err != nil {
		t.Fatalf("user message is not JSON data: %v", err)
	}
	if in["learner_goal_words"] != words || in["goal"] != "Learn Python" || in["skill"] != "Python" {
		t.Errorf("payload: %v", in)
	}
	for _, private := range []string{"Sample learner", "done 177", "evidence", "years"} {
		if strings.Contains(bodies[0], private) {
			t.Errorf("model request carries %q", private)
		}
	}
}
