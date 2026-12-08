package adviser

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Ollama is the opt-in free local adviser. It sends one non-streaming
// request to Ollama's native /api/chat on a loopback address and turns the
// JSON answer into Advice; Consult still checks every tip. It sends the same
// data-minimised payload and system prompt as Claude, carries no credentials,
// and is never a fallback for (or to) a cloud provider.
type Ollama struct {
	model    string
	endpoint string
	client   *http.Client
}

// Ollama adviser constants.
const (
	// Environment variables configuring the opted-in local provider.
	EnvOllamaModel = "LEARNPATH_OLLAMA_MODEL"
	EnvOllamaURL   = "LEARNPATH_OLLAMA_URL"

	// OllamaTimeout is the suggested Consult deadline: a small local model
	// on a CPU, possibly loading from disk first, is much slower than an API.
	OllamaTimeout = 120 * time.Second

	ollamaMaxTokens = 600
	// ollamaExerciseTokens bounds one generated exercise (three short fields).
	ollamaExerciseTokens = 400
	// ollamaExerciseTemperature lets "Try again" give a different draft;
	// at 0 a local model returns the same answer to the same request. Tips
	// stay at 0.
	ollamaExerciseTemperature = 0.7
	ollamaMaxRespBytes        = 64 << 10
	// ollamaClientTimeout is a backstop; Consult's deadline normally ends
	// the call first.
	ollamaClientTimeout = OllamaTimeout + 5*time.Second
)

// OllamaConfig configures NewOllama.
type OllamaConfig struct {
	// URL is the Ollama base URL, for example http://127.0.0.1:11434. It
	// must be plain HTTP to a literal loopback IP with an explicit port.
	URL   string
	Model string
	// Transport is for tests only (an in-memory stub). Nil means a
	// transport that never uses a proxy.
	Transport http.RoundTripper
}

// Configuration errors. They name variables, never values.
var (
	ErrOllamaOff     = errors.New(EnvOllamaModel + " and " + EnvOllamaURL + " are not set; Ollama adviser off")
	ErrOllamaNoURL   = errors.New(EnvOllamaURL + " is not set")
	ErrOllamaNoModel = errors.New(EnvOllamaModel + " is not set")
	ErrOllamaBadURL  = errors.New(EnvOllamaURL + " must be http://<loopback IP>:<port> with no path, user, query or fragment")
	ErrOllamaBadName = errors.New(EnvOllamaModel + " is not a valid model name")
)

// OllamaFromEnv builds the adviser only when LEARNPATH_LIVE_AI is exactly 1.
// It returns ErrOllamaOff when neither local setting is set,
// and a configuration error when only one is set or a value is invalid.
// It never reads any API key. getenv is os.Getenv in main.
func OllamaFromEnv(getenv func(string) string) (*Ollama, error) {
	if getenv(EnvLiveAI) != "1" {
		return nil, ErrLiveDisabled
	}
	u, m := strings.TrimSpace(getenv(EnvOllamaURL)), strings.TrimSpace(getenv(EnvOllamaModel))
	if u == "" && m == "" {
		return nil, ErrOllamaOff
	}
	return NewOllama(OllamaConfig{URL: u, Model: m})
}

// NewOllama checks cfg and returns a local adviser.
func NewOllama(cfg OllamaConfig) (*Ollama, error) {
	raw, model := strings.TrimSpace(cfg.URL), strings.TrimSpace(cfg.Model)
	if raw == "" {
		return nil, ErrOllamaNoURL
	}
	if model == "" {
		return nil, ErrOllamaNoModel
	}
	if !validModel(model) {
		return nil, ErrOllamaBadName
	}
	endpoint, err := ollamaEndpoint(raw)
	if err != nil {
		return nil, err
	}
	tr := cfg.Transport
	if tr == nil {
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.Proxy = nil // never route the local call through HTTP(S)_PROXY
		tr = t
	}
	return &Ollama{
		model:    model,
		endpoint: endpoint,
		client: &http.Client{
			Transport: tr,
			Timeout:   ollamaClientTimeout,
			// A redirect could point off the machine; report it instead.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}, nil
}

// ollamaEndpoint accepts only http://<literal loopback IP>:<port>[/] and
// returns its /api/chat URL. Host names (even "localhost") are refused so
// nothing outside the machine can be reached through name resolution.
func ollamaEndpoint(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" || u.User != nil || u.Opaque != "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", ErrOllamaBadURL
	}
	host, port, err := net.SplitHostPort(u.Host)
	if err != nil || port == "" {
		return "", ErrOllamaBadURL
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() || strings.Contains(host, "%") {
		return "", ErrOllamaBadURL
	}
	return "http://" + net.JoinHostPort(ip.String(), port) + "/api/chat", nil
}

// Model is the configured model name, for labels and logs.
func (o *Ollama) Model() string { return o.model }

// Endpoint is the loopback chat URL, for logs.
func (o *Ollama) Endpoint() string { return o.endpoint }

// Errors returned by Advise: fixed strings, so no response body reaches the
// logs or the page.
var (
	ErrOllamaUnreachable = errors.New("could not reach local Ollama at the configured loopback address (is it running?)")
	ErrOllamaModelAbsent = errors.New("local Ollama does not have the configured model (pull it first)")
	ErrOllamaUnavailable = errors.New("local Ollama failed or is overloaded")
	ErrOllamaTooLarge    = errors.New("local Ollama answer was too large")
	ErrOllamaMalformed   = errors.New("local Ollama answer was not the expected JSON")
	ErrOllamaTruncated   = errors.New("local Ollama answer was cut off before it finished")
	ErrOllamaEmpty       = errors.New("local Ollama returned no text")
)

type ollamaRequest struct {
	Model    string          `json:"model"`
	Messages []claudeMessage `json:"messages"`
	Stream   bool            `json:"stream"`
	Think    bool            `json:"think"`
	Format   json.RawMessage `json:"format"`
	Options  ollamaOptions   `json:"options"`
}

type ollamaOptions struct {
	Temperature float64 `json:"temperature"`
	NumPredict  int     `json:"num_predict"`
}

type ollamaResponse struct {
	Message *struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	} `json:"message"`
	Done       bool   `json:"done"`
	DoneReason string `json:"done_reason"`
}

// Advise sends one /api/chat request with stream and think off. It never
// retries and never sends an Authorization header.
func (o *Ollama) Advise(ctx context.Context, req Request) (Advice, error) {
	user, ids, err := payload(req)
	if err != nil {
		return Advice{}, err
	}
	raw, err := o.chat(ctx, claudeSystem, 0, user, `{"type":"object","properties":{"summary":{"type":"string"},"tips":{"type":"array","items":{"type":"object","properties":{"step":{"type":"integer"},"text":{"type":"string"}},"required":["step","text"],"additionalProperties":false}}},"required":["summary","tips"],"additionalProperties":false}`, ollamaMaxTokens)
	if err != nil {
		return Advice{}, err
	}
	return parseOllama(raw, ids)
}

// WriteExercise asks for one alternative exercise for the active milestone,
// with the same single, non-streaming, credential-free loopback request as
// Advise. The answer must be exactly {outcome, task, pass_check}; the
// caller (Alternative) still bounds and checks every field.
func (o *Ollama) WriteExercise(ctx context.Context, req ExerciseRequest) (ExerciseText, error) {
	user, err := exercisePayload(req)
	if err != nil {
		return ExerciseText{}, err
	}
	raw, err := o.chat(ctx, exerciseSystem, ollamaExerciseTemperature, user, exerciseSchema, ollamaExerciseTokens)
	if err != nil {
		return ExerciseText{}, err
	}
	answer, err := ollamaContent(raw)
	if err != nil {
		return ExerciseText{}, err
	}
	var a exerciseAnswer
	if err := decodeStrict(answer, &a); err != nil {
		return ExerciseText{}, ErrOllamaMalformed
	}
	return ExerciseText{Outcome: a.Outcome, Task: a.Task, PassCheck: a.PassCheck, Deliverable: a.Deliverable}, nil
}

// chat sends one /api/chat request and returns the raw response body of a
// 200 answer. Non-200 answers become fixed errors; their bodies are dropped.
func (o *Ollama) chat(ctx context.Context, system string, temperature float64, user, format string, maxTokens int) ([]byte, error) {
	body, err := json.Marshal(ollamaRequest{
		Model: o.model,
		Messages: []claudeMessage{
			{Role: "system", Content: system},
			{Role: "user", Content: user},
		},
		Stream:  false,
		Think:   false,
		Format:  json.RawMessage(format),
		Options: ollamaOptions{Temperature: temperature, NumPredict: maxTokens},
	})
	if err != nil {
		return nil, err
	}
	hreq, err := http.NewRequestWithContext(ctx, http.MethodPost, o.endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	hreq.Header.Set("Content-Type", "application/json")
	hreq.Header.Set("Accept", "application/json")

	resp, err := o.client.Do(hreq)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err() // reported as a timeout
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, context.DeadlineExceeded
		}
		return nil, ErrOllamaUnreachable
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, ollamaMaxRespBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrOllamaUnreachable
	}
	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusNotFound:
		return nil, ErrOllamaModelAbsent
	case resp.StatusCode >= 500:
		return nil, fmt.Errorf("%w (HTTP %d)", ErrOllamaUnavailable, resp.StatusCode)
	default:
		return nil, fmt.Errorf("local Ollama answered HTTP %d", resp.StatusCode)
	}
	if len(raw) > ollamaMaxRespBytes {
		return nil, ErrOllamaTooLarge
	}
	return raw, nil
}

// ollamaContent unwraps the chat envelope and returns the answer text with
// any empty think block and markdown fence removed.
func ollamaContent(raw []byte) (string, error) {
	var env ollamaResponse
	if err := json.Unmarshal(raw, &env); err != nil || env.Message == nil || !env.Done {
		return "", ErrOllamaMalformed
	}
	switch env.DoneReason {
	case "stop", "":
	case "length":
		return "", ErrOllamaTruncated
	default:
		return "", ErrOllamaMalformed
	}
	answer := stripFence(stripThink(strings.TrimSpace(env.Message.Content)))
	if answer == "" {
		return "", ErrOllamaEmpty
	}
	return answer, nil
}

func parseOllama(raw []byte, ids map[int]int) (Advice, error) {
	answer, err := ollamaContent(raw)
	if err != nil {
		return Advice{}, err
	}
	a, ok := decodeAnswer(answer, ids)
	if !ok {
		return Advice{}, ErrOllamaMalformed
	}
	return a, nil
}

// stripThink drops one leading <think>...</think> block, which some
// reasoning models still emit (often empty) when thinking is switched off.
func stripThink(s string) string {
	if !strings.HasPrefix(s, "<think>") {
		return s
	}
	end := strings.Index(s, "</think>")
	if end < 0 {
		return s // unterminated: leave it for the JSON check to reject
	}
	return strings.TrimSpace(s[end+len("</think>"):])
}
