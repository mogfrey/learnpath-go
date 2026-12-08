// Package adviser is the optional AI layer. An Adviser only adds coaching
// text on top of a path the deterministic core already built; it can never
// change the gap, the step order or a pass check. Consult enforces that
// contract and turns every failure into a visible, typed outcome.
package adviser

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// Known is a skill the learner already has.
type Known struct {
	SkillID int
	Name    string
	Level   string
}

// StepBrief is the part of a path step an adviser may see.
type StepBrief struct {
	SkillID int
	Name    string
	Task    string
}

// Request is everything an adviser receives. It contains no personal data
// beyond years of experience and skill names.
type Request struct {
	YearsExperience int
	Known           []Known
	Goal            string
	Steps           []StepBrief
}

// Tip is coaching text for one step.
type Tip struct {
	SkillID int
	Text    string
}

// Advice is what an adviser returns.
type Advice struct {
	Summary string
	Tips    []Tip
}

// Adviser produces advice for a request. Implementations must honour ctx.
type Adviser interface {
	Advise(ctx context.Context, req Request) (Advice, error)
}

// Provider pairs an Adviser with the label shown to the user.
type Provider struct {
	Name string
	// Label is a short name for live tips and buttons, such as "Claude" or
	// "local Ollama". Empty means Name is used.
	Label string
	// Simulated is true for fixture providers that call no model.
	Simulated bool
	Adviser   Adviser
}

// Limits bound every consultation.
type Limits struct {
	Timeout         time.Duration
	MaxSteps        int
	MaxTipChars     int
	MaxSummaryChars int
}

// DefaultLimits are used by the web server.
var DefaultLimits = Limits{
	Timeout:         1500 * time.Millisecond,
	MaxSteps:        6,
	MaxTipChars:     400,
	MaxSummaryChars: 600,
}

// Status is the result class of a consultation.
type Status string

// Consultation statuses.
const (
	StatusOff    Status = "off"
	StatusOK     Status = "ok"
	StatusFailed Status = "failed"
)

// Outcome is what the UI renders.
type Outcome struct {
	Status    Status
	Provider  string
	Simulated bool
	Advice    Advice
	// Dropped counts tips rejected by validation.
	Dropped  int
	Err      string
	Duration time.Duration
}

// TipFor returns the validated tip for a step, if any.
func (o Outcome) TipFor(skillID int) string {
	for _, t := range o.Advice.Tips {
		if t.SkillID == skillID {
			return t.Text
		}
	}
	return ""
}

// ErrEmptyAdvice is reported when validation leaves nothing usable.
var ErrEmptyAdvice = errors.New("adviser returned no usable advice")

// Consult calls the provider within lim and validates its answer. It never
// returns an error: failures become StatusFailed with a readable reason, so
// the caller can keep showing the graph-based plan. A nil Adviser means AI
// is switched off.
func Consult(ctx context.Context, p Provider, req Request, lim Limits) Outcome {
	out := Outcome{Status: StatusOff, Provider: p.Name, Simulated: p.Simulated}
	if p.Adviser == nil {
		return out
	}
	if lim.MaxSteps > 0 && len(req.Steps) > lim.MaxSteps {
		req.Steps = req.Steps[:lim.MaxSteps]
	}

	ctx, cancel := context.WithTimeout(ctx, lim.Timeout)
	defer cancel()

	type result struct {
		advice Advice
		err    error
	}
	done := make(chan result, 1) // buffered: a late adviser never blocks
	start := time.Now()
	go func() {
		defer func() {
			if r := recover(); r != nil {
				done <- result{err: fmt.Errorf("adviser panicked: %v", r)}
			}
		}()
		a, err := p.Adviser.Advise(ctx, req)
		done <- result{a, err}
	}()

	var res result
	select {
	case res = <-done:
	case <-ctx.Done():
		res.err = ctx.Err()
	}
	out.Duration = time.Since(start)

	if res.err != nil {
		out.Status = StatusFailed
		out.Err = describe(res.err, lim.Timeout)
		return out
	}
	out.Advice, out.Dropped = validate(res.advice, req, lim)
	if out.Advice.Summary == "" && len(out.Advice.Tips) == 0 {
		out.Status = StatusFailed
		out.Err = ErrEmptyAdvice.Error()
		return out
	}
	out.Status = StatusOK
	return out
}

func describe(err error, timeout time.Duration) string {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Sprintf("no answer within %s (timed out)", timeout)
	}
	return err.Error()
}

// validate keeps only tips for steps that were in the request, one per
// step, and truncates long text.
func validate(a Advice, req Request, lim Limits) (Advice, int) {
	allowed := map[int]bool{}
	for _, s := range req.Steps {
		allowed[s.SkillID] = true
	}
	out := Advice{Summary: truncate(strings.TrimSpace(a.Summary), lim.MaxSummaryChars)}
	dropped := 0
	seen := map[int]bool{}
	for _, t := range a.Tips {
		text := strings.TrimSpace(t.Text)
		if !allowed[t.SkillID] || seen[t.SkillID] || text == "" {
			dropped++
			continue
		}
		seen[t.SkillID] = true
		out.Tips = append(out.Tips, Tip{SkillID: t.SkillID, Text: truncate(text, lim.MaxTipChars)})
	}
	return out, dropped
}

func truncate(s string, n int) string {
	if n <= 0 || utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}
