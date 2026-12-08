package adviser_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"learnpath/internal/adviser"
)

func TestOllamaConfiguration(t *testing.T) {
	vars := map[string]string{adviser.EnvOllamaURL: "http://127.0.0.1:18434", adviser.EnvOllamaModel: "qwen3:4b"}
	get := func(k string) string { return vars[k] }
	if _, err := adviser.OllamaFromEnv(get); !errors.Is(err, adviser.ErrLiveDisabled) {
		t.Fatalf("disabled: %v", err)
	}
	vars[adviser.EnvLiveAI] = "1"
	if _, err := adviser.OllamaFromEnv(get); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{"http://example.com:18434", "http://localhost:18434", "https://127.0.0.1:18434", "http://127.0.0.1:18434/path", "http://user:secret@127.0.0.1:18434"} {
		if _, err := adviser.NewOllama(adviser.OllamaConfig{URL: u, Model: "qwen3:4b"}); !errors.Is(err, adviser.ErrOllamaBadURL) {
			t.Errorf("URL %q: %v", u, err)
		}
	}
}

func TestOllamaChat(t *testing.T) {
	tr := &stubTransport{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/chat" || r.Method != "POST" || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL)
		}
		var body struct {
			Model   string         `json:"model"`
			Stream  bool           `json:"stream"`
			Think   bool           `json:"think"`
			Format  map[string]any `json:"format"`
			Options struct {
				NumPredict  int      `json:"num_predict"`
				Temperature *float64 `json:"temperature"`
			} `json:"options"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		var schema map[string]any
		if err := json.Unmarshal([]byte(`{"type":"object","properties":{"summary":{"type":"string"},"tips":{"type":"array","items":{"type":"object","properties":{"step":{"type":"integer"},"text":{"type":"string"}},"required":["step","text"],"additionalProperties":false}}},"required":["summary","tips"],"additionalProperties":false}`), &schema); err != nil {
			t.Fatal(err)
		}
		if body.Model != "qwen3:4b" || body.Stream || body.Think || !reflect.DeepEqual(body.Format, schema) || body.Options.NumPredict <= 0 || body.Options.Temperature == nil || *body.Options.Temperature != 0 {
			t.Errorf("request: %+v", body)
		}
		json.NewEncoder(w).Encode(map[string]any{"done": true, "done_reason": "stop", "message": map[string]string{"content": `{"summary":"Practice","tips":[{"step":1,"text":"Try it"}]}`}})
	})}
	o, err := adviser.NewOllama(adviser.OllamaConfig{URL: "http://127.0.0.1:18434", Model: "qwen3:4b", Transport: tr})
	if err != nil {
		t.Fatal(err)
	}
	out := adviser.Consult(context.Background(), adviser.Provider{Name: "local Ollama", Adviser: o}, liveReq, liveLim)
	if out.Status != adviser.StatusOK || out.TipFor(177) != "Try it" {
		t.Fatalf("outcome: %+v", out)
	}
}

func TestOllamaFailures(t *testing.T) {
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   error
	}{
		{"redirect", 302, "", nil}, {"missing model", 404, "secret", adviser.ErrOllamaModelAbsent},
		{"oversize", 200, strings.Repeat("x", 65537), adviser.ErrOllamaTooLarge},
		{"truncated", 200, `{"done":true,"done_reason":"length","message":{"content":"{}"}}`, adviser.ErrOllamaTruncated},
		{"malformed", 200, `{"done":true,"message":{"content":"not json"}}`, adviser.ErrOllamaMalformed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := &stubTransport{handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Location", "http://example.com/")
				w.WriteHeader(tc.status)
				w.Write([]byte(tc.body))
			})}
			o, err := adviser.NewOllama(adviser.OllamaConfig{URL: "http://127.0.0.1:18434", Model: "qwen3:4b", Transport: tr})
			if err != nil {
				t.Fatal(err)
			}
			_, err = o.Advise(context.Background(), liveReq)
			if err == nil || (tc.want != nil && !errors.Is(err, tc.want)) || strings.Contains(err.Error(), "secret") {
				t.Fatalf("error: %v", err)
			}
		})
	}
}
