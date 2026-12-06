package adviser_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"learnpath/internal/adviser"
)

var req = adviser.Request{
	YearsExperience: 4,
	Known:           []adviser.Known{{SkillID: 13, Name: "Docker", Level: "intermediate"}},
	Goal:            "Run my containers on Kubernetes",
	Steps: []adviser.StepBrief{
		{SkillID: 177, Name: "DevOps"},
		{SkillID: 88, Name: "Kubernetes"},
	},
}

var lim = adviser.Limits{Timeout: 50 * time.Millisecond, MaxSteps: 6, MaxTipChars: 40, MaxSummaryChars: 600}

type stub struct {
	advice adviser.Advice
	err    error
	panic  bool
}

func (s stub) Advise(context.Context, adviser.Request) (adviser.Advice, error) {
	if s.panic {
		panic("boom")
	}
	return s.advice, s.err
}

func TestConsultOff(t *testing.T) {
	out := adviser.Consult(context.Background(), adviser.Provider{Name: "off"}, req, lim)
	if out.Status != adviser.StatusOff {
		t.Fatalf("status = %s", out.Status)
	}
}

func TestConsultFixture(t *testing.T) {
	p := adviser.Provider{Name: "fixture", Simulated: true, Adviser: adviser.Fixture{}}
	out := adviser.Consult(context.Background(), p, req, adviser.DefaultLimits)
	if out.Status != adviser.StatusOK || !out.Simulated {
		t.Fatalf("outcome = %+v", out)
	}
	if !strings.Contains(out.TipFor(88), "docker run") {
		t.Errorf("Kubernetes tip should bridge from Docker, got %q", out.TipFor(88))
	}
}

func TestConsultFailures(t *testing.T) {
	tests := map[string]struct {
		adviser adviser.Adviser
		wantErr string
	}{
		"outage":  {adviser.Outage{}, "503"},
		"timeout": {adviser.Fixture{Delay: time.Second}, "timed out"},
		"panic":   {stub{panic: true}, "panicked"},
		"empty":   {stub{}, adviser.ErrEmptyAdvice.Error()},
		"error":   {stub{err: errors.New("bad key")}, "bad key"},
	}
	for name, tc := range tests {
		t.Run(name, func(t *testing.T) {
			start := time.Now()
			out := adviser.Consult(context.Background(), adviser.Provider{Adviser: tc.adviser}, req, lim)
			if out.Status != adviser.StatusFailed || !strings.Contains(out.Err, tc.wantErr) {
				t.Fatalf("outcome = %+v, want failure containing %q", out, tc.wantErr)
			}
			if time.Since(start) > 500*time.Millisecond {
				t.Errorf("Consult took %s; timeout not enforced", time.Since(start))
			}
		})
	}
}

func TestConsultValidatesAdvice(t *testing.T) {
	s := stub{advice: adviser.Advice{Tips: []adviser.Tip{
		{SkillID: 88, Text: strings.Repeat("k", 100)},
		{SkillID: 88, Text: "duplicate"},
		{SkillID: 152, Text: "Terraform is not in the request"},
		{SkillID: 177, Text: "   "},
	}}}
	out := adviser.Consult(context.Background(), adviser.Provider{Adviser: s}, req, lim)
	if out.Status != adviser.StatusOK {
		t.Fatalf("status = %s (%s)", out.Status, out.Err)
	}
	if len(out.Advice.Tips) != 1 || out.Dropped != 3 {
		t.Fatalf("tips = %+v dropped = %d", out.Advice.Tips, out.Dropped)
	}
	if n := len([]rune(out.TipFor(88))); n != lim.MaxTipChars {
		t.Errorf("tip length = %d, want truncated to %d", n, lim.MaxTipChars)
	}
	if out.TipFor(152) != "" {
		t.Error("tip for a skill outside the path must be dropped")
	}
}

func TestConsultTrimsSteps(t *testing.T) {
	var seen int
	a := adviserFunc(func(_ context.Context, r adviser.Request) (adviser.Advice, error) {
		seen = len(r.Steps)
		return adviser.Advice{Summary: "ok"}, nil
	})
	l := lim
	l.MaxSteps = 1
	adviser.Consult(context.Background(), adviser.Provider{Adviser: a}, req, l)
	if seen != 1 {
		t.Errorf("adviser saw %d steps, want 1", seen)
	}
}

type adviserFunc func(context.Context, adviser.Request) (adviser.Advice, error)

func (f adviserFunc) Advise(ctx context.Context, r adviser.Request) (adviser.Advice, error) {
	return f(ctx, r)
}
