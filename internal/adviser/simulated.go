package adviser

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Fixture is a simulated adviser. It builds coaching text from hand-written
// rules in Go code and calls no model. The UI labels it as simulated so
// fixture output is never presented as real LLM output.
type Fixture struct {
	// Delay simulates model latency; Advise honours ctx while waiting.
	Delay time.Duration
}

// bridges are hand-written "you already know X, so Y" hints, keyed by the
// known skill name and then the step skill name.
var bridges = map[string]map[string]string{
	"Docker": {
		"Kubernetes":     "You already build images with Docker: treat a Pod as a managed `docker run`, and reuse an image you trust so the only new thing is the manifest.",
		"DevOps":         "Start the diagram from the `docker build` and `docker push` you already run; those are your first two delivery stages.",
		"GitHub Actions": "Your Dockerfile is the build step; the workflow just runs `docker build` on a clean runner.",
		"Grafana":        "Run Grafana and Prometheus with Docker, as you already do for other services.",
	},
	"Linux": {
		"Bash":       "Your Linux shell habits carry over: write down the commands you type by hand, then turn them into the script.",
		"Kubernetes": "kubectl logs and exec mirror the Linux tools you know: compare them with `journalctl` and a shell in a container.",
	},
	"Git": {
		"GitHub Actions": "Workflows trigger on Git events you already use: push to a branch and open a pull request to see both runs.",
		"Terraform":      "Keep the Terraform files in Git and read `terraform plan` like a diff before every apply.",
	},
}

// Advise returns fixture advice for the request.
func (f Fixture) Advise(ctx context.Context, req Request) (Advice, error) {
	if f.Delay > 0 {
		t := time.NewTimer(f.Delay)
		defer t.Stop()
		select {
		case <-t.C:
		case <-ctx.Done():
			return Advice{}, ctx.Err()
		}
	}
	known := make([]string, 0, len(req.Known))
	for _, k := range req.Known {
		known = append(known, k.Name)
	}
	var a Advice
	for _, s := range req.Steps {
		if tip := bridgeTip(known, s.Name); tip != "" {
			a.Tips = append(a.Tips, Tip{SkillID: s.SkillID, Text: tip})
		}
	}
	strengths := "your existing skills"
	if len(known) > 0 {
		strengths = strings.Join(known, ", ")
	}
	a.Summary = fmt.Sprintf("With %d years of experience and %s, aim to finish one step per week toward %q. "+
		"The tips below link each new step to something you already know.",
		req.YearsExperience, strengths, req.Goal)
	return a, nil
}

func bridgeTip(known []string, step string) string {
	for _, k := range known {
		if tip, ok := bridges[k][step]; ok {
			return tip
		}
	}
	return ""
}

// ErrSimulatedOutage is returned by Outage.
var ErrSimulatedOutage = errors.New("simulated outage: the AI service returned 503 Service Unavailable")

// Outage is a simulated adviser that always fails, so the failure path can
// be demonstrated and tested without a network.
type Outage struct{}

// Advise always fails.
func (Outage) Advise(context.Context, Request) (Advice, error) {
	return Advice{}, ErrSimulatedOutage
}
