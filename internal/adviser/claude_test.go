package adviser_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"learnpath/internal/adviser"
)

const testKey = "test-key-not-real"

// stubTransport sends every request to an httptest server instead of the
// network. It records the URL the adviser asked for, so tests can check the
// fixed endpoint without ever reaching it.
type stubTransport struct {
	srv  *httptest.Server
	want *url.URL
}

func (s *stubTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	u := *r.URL
	s.want = &u
	r = r.Clone(r.Context())
	target, _ := url.Parse(s.srv.URL)
	r.URL.Scheme, r.URL.Host, r.Host = target.Scheme, target.Host, target.Host
	return http.DefaultTransport.RoundTrip(r)
}

// liveStub starts a stub API and returns a Claude adviser wired to it.
func liveStub(t *testing.T, h http.HandlerFunc) (*adviser.Claude, *stubTransport) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	tr := &stubTransport{srv: srv}
	c, err := adviser.NewClaude(adviser.ClaudeConfig{APIKey: testKey, Model: "claude-test-model", Transport: tr})
	if err != nil {
		t.Fatal(err)
	}
	return c, tr
}

// message wraps answer text in a Messages API response envelope.
func message(text, stop string) string {
	b, _ := json.Marshal(map[string]any{
		"id": "msg_test", "type": "message", "role": "assistant", "model": "claude-test-model",
		"content":     []map[string]string{{"type": "text", "text": text}},
		"stop_reason": stop,
		"usage":       map[string]int{"input_tokens": 10, "output_tokens": 10},
	})
	return string(b)
}

var liveReq = adviser.Request{
	YearsExperience: 17,
	Known:           []adviser.Known{{SkillID: 13, Name: "Docker", Level: "intermediate"}},
	Goal:            "secret goal text from a learner",
	Steps: []adviser.StepBrief{
		{SkillID: 177, Name: "DevOps", Task: "Draw the delivery path."},
		{SkillID: 88, Name: "Kubernetes", Task: "Deploy to kind."},
	},
}

var liveLim = adviser.Limits{Timeout: 2 * time.Second, MaxSteps: 6, MaxTipChars: 400, MaxSummaryChars: 600}

func TestClaudeFromEnv(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	tests := map[string]struct {
		vars map[string]string
		want error
	}{
		"off by default":    {map[string]string{adviser.EnvAPIKey: "k", adviser.EnvModel: "m"}, adviser.ErrLiveDisabled},
		"not exactly 1":     {map[string]string{adviser.EnvLiveAI: "true", adviser.EnvAPIKey: "k", adviser.EnvModel: "m"}, adviser.ErrLiveDisabled},
		"no key":            {map[string]string{adviser.EnvLiveAI: "1", adviser.EnvModel: "m"}, adviser.ErrNoAPIKey},
		"no model":          {map[string]string{adviser.EnvLiveAI: "1", adviser.EnvAPIKey: "k"}, adviser.ErrNoModel},
		"bad model":         {map[string]string{adviser.EnvLiveAI: "1", adviser.EnvAPIKey: "k", adviser.EnvModel: "a b\n"}, adviser.ErrBadModel},
		"explicitly opt in": {map[string]string{adviser.EnvLiveAI: "1", adviser.EnvAPIKey: "k", adviser.EnvModel: "claude-x"}, nil},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			var read []string
			get := env(tc.vars)
			c, err := adviser.ClaudeFromEnv(func(k string) string { read = append(read, k); return get(k) })
			if !errors.Is(err, tc.want) {
				t.Fatalf("err = %v, want %v", err, tc.want)
			}
			if (c != nil) != (tc.want == nil) {
				t.Fatalf("adviser = %v with err %v", c, err)
			}
			if tc.want == adviser.ErrLiveDisabled && len(read) != 1 {
				t.Errorf("read %v; nothing but %s may be read while live AI is off", read, adviser.EnvLiveAI)
			}
		})
	}
}

func TestClaudeRequestShape(t *testing.T) {
	var calls atomic.Int32
	c, tr := liveStub(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		for h, want := range map[string]string{
			"Authorization":     "Bearer " + testKey,
			"Anthropic-Version": "2026-10-21",
			"Content-Type":      "application/json",
		} {
			if got := r.Header.Get(h); got != want {
				t.Errorf("header %s = %q, want %q", h, got, want)
			}
		}
		raw, _ := io.ReadAll(r.Body)
		var body struct {
			Model     string            `json:"model"`
			MaxTokens int               `json:"max_tokens"`
			System    string            `json:"system"`
			Messages  []json.RawMessage `json:"messages"`
			Tools     json.RawMessage   `json:"tools"`
		}
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Fatalf("body is not JSON: %v", err)
		}
		if body.Model != "claude-test-model" || body.MaxTokens <= 0 || body.MaxTokens > 1000 || body.System == "" || len(body.Messages) != 1 {
			t.Errorf("body = %+v", body)
		}
		if body.Tools != nil {
			t.Error("no tools may be sent")
		}
		s := string(raw)
		for _, banned := range []string{"secret goal text", "17", `"177"`, "177,", "SkillID", testKey} {
			if strings.Contains(s, banned) {
				t.Errorf("payload contains %q: %s", banned, s)
			}
		}
		for _, want := range []string{"Docker", "intermediate", "DevOps", "Kubernetes", "Deploy to kind."} {
			if !strings.Contains(s, want) {
				t.Errorf("payload lacks %q", want)
			}
		}
		fmt.Fprint(w, message(`{"summary":"Start with the pipeline.","tips":[{"step":2,"text":"Treat a Pod as a managed docker run."},{"step":9,"text":"made-up step"}]}`, "end_turn"))
	})

	out := adviser.Consult(context.Background(), adviser.Provider{Name: "claude", Adviser: c}, liveReq, liveLim)
	if out.Status != adviser.StatusOK || out.Simulated {
		t.Fatalf("outcome = %+v", out)
	}
	if tr.want.String() != adviser.ClaudeEndpoint {
		t.Errorf("adviser called %s, want the fixed endpoint", tr.want)
	}
	if out.Advice.Summary != "Start with the pipeline." || out.TipFor(88) == "" || out.TipFor(177) != "" {
		t.Errorf("advice = %+v", out.Advice)
	}
	if out.Dropped != 1 {
		t.Errorf("dropped = %d, want the made-up step dropped", out.Dropped)
	}
	if calls.Load() != 1 {
		t.Errorf("calls = %d, want exactly 1 (no retries)", calls.Load())
	}
}

func TestClaudeFailures(t *testing.T) {
	long := strings.Repeat("x", 70<<10)
	tests := map[string]struct {
		status  int
		body    string
		wantErr string
	}{
		"rate limited": {429, `{"type":"error","error":{"type":"rate_limit_error","message":"SECRET-BODY"}}`, "429"},
		"unavailable":  {503, `SECRET-BODY`, "unavailable"},
		"overloaded":   {529, `SECRET-BODY`, "overloaded"},
		"auth":         {401, `SECRET-BODY`, "credentials"},
		"bad request":  {400, `SECRET-BODY`, "HTTP 400"},
		"redirect":     {302, `SECRET-BODY`, "HTTP 302"},
		"not json":     {200, `SECRET-BODY`, "not the expected JSON"},
		"answer prose": {200, message("Sure! Here are tips: SECRET-BODY", "end_turn"), "not the expected JSON"},
		"extra fields": {200, message(`{"summary":"s","plan":["SECRET-BODY"]}`, "end_turn"), "not the expected JSON"},
		"trailing":     {200, message(`{"summary":"s"} SECRET-BODY`, "end_turn"), "not the expected JSON"},
		"empty text":   {200, message("  ", "end_turn"), "no text"},
		"empty advice": {200, message(`{"summary":"","tips":[]}`, "end_turn"), adviser.ErrEmptyAdvice.Error()},
		"truncated":    {200, message(`{"summary":"SECRET-BODY`, "max_tokens"), "cut off"},
		"refusal":      {200, message(`SECRET-BODY`, "refusal"), "declined"},
		"oversize":     {200, message(long, "end_turn"), "too large"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			c, _ := liveStub(t, func(w http.ResponseWriter, r *http.Request) {
				if tc.status == 302 {
					w.Header().Set("Location", "https://elsewhere.invalid/")
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			})
			out := adviser.Consult(context.Background(), adviser.Provider{Adviser: c}, liveReq, liveLim)
			if out.Status != adviser.StatusFailed || !strings.Contains(out.Err, tc.wantErr) {
				t.Fatalf("outcome = %+v, want failure containing %q", out, tc.wantErr)
			}
			if strings.Contains(out.Err, "SECRET-BODY") || strings.Contains(out.Err, testKey) {
				t.Errorf("error leaks the response body or key: %q", out.Err)
			}
		})
	}
}

func TestClaudeFencedJSONAccepted(t *testing.T) {
	c, _ := liveStub(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, message("```json\n{\"summary\":\"ok\",\"tips\":[{\"step\":1,\"text\":\"Map the pipeline.\"}]}\n```", "end_turn"))
	})
	out := adviser.Consult(context.Background(), adviser.Provider{Adviser: c}, liveReq, liveLim)
	if out.Status != adviser.StatusOK || out.TipFor(177) != "Map the pipeline." {
		t.Fatalf("outcome = %+v", out)
	}
}

func TestClaudeTimeoutAndOutage(t *testing.T) {
	release := make(chan struct{})
	slow, _ := liveStub(t, func(w http.ResponseWriter, r *http.Request) {
		// Read the body so the server watches the connection and cancels
		// r.Context() when the client gives up.
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	t.Cleanup(func() { close(release) }) // runs before the server closes
	l := liveLim
	l.Timeout = 100 * time.Millisecond
	start := time.Now()
	out := adviser.Consult(context.Background(), adviser.Provider{Adviser: slow}, liveReq, l)
	if out.Status != adviser.StatusFailed || !strings.Contains(out.Err, "timed out") {
		t.Fatalf("outcome = %+v", out)
	}
	if d := time.Since(start); d > time.Second {
		t.Errorf("timeout took %s", d)
	}

	// A closed server: the connection fails and no detail is passed on.
	srv := httptest.NewServer(http.NotFoundHandler())
	tr := &stubTransport{srv: srv}
	srv.Close()
	down, err := adviser.NewClaude(adviser.ClaudeConfig{APIKey: testKey, Model: "m", Transport: tr})
	if err != nil {
		t.Fatal(err)
	}
	out = adviser.Consult(context.Background(), adviser.Provider{Adviser: down}, liveReq, liveLim)
	if out.Status != adviser.StatusFailed || out.Err != adviser.ErrLiveUnreachable.Error() {
		t.Fatalf("outcome = %+v", out)
	}
}

func TestClaudeBoundsPayload(t *testing.T) {
	var got int
	c, _ := liveStub(t, func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		got = len(raw)
		fmt.Fprint(w, message(`{"summary":"ok"}`, "end_turn"))
	})
	big := liveReq
	big.Known = nil
	for i := range 50 {
		big.Known = append(big.Known, adviser.Known{SkillID: i, Name: strings.Repeat("n", 1000), Level: "expert"})
	}
	big.Steps = []adviser.StepBrief{{SkillID: 1, Name: "S", Task: strings.Repeat("t", 5000)}}
	out := adviser.Consult(context.Background(), adviser.Provider{Adviser: c}, big, liveLim)
	if out.Status != adviser.StatusOK {
		t.Fatalf("outcome = %+v", out)
	}
	if got == 0 || got > 12<<10 {
		t.Errorf("request body = %d bytes, want bounded", got)
	}
}
