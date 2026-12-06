package learning_test

import (
	"bytes"
	"errors"
	"slices"
	"testing"
	"time"

	"learnpath"
	"learnpath/internal/learning"
	"learnpath/internal/skills"
)

const (
	devOps     = 177
	kubernetes = 88
	docker     = 13
	terraform  = 152
	azure      = 103
	azureDevOp = 1491
)

var now = time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)

func graph(t *testing.T) *skills.Graph {
	t.Helper()
	g, err := skills.Parse(bytes.NewReader(learnpath.SkillsJSON))
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func ids(rs []learning.Requirement) []int {
	var out []int
	for _, r := range rs {
		out = append(out, r.SkillID)
	}
	return out
}

func stepIDs(p learning.Path) []int {
	var out []int
	for _, s := range p.Steps {
		out = append(out, s.SkillID)
	}
	return out
}

func TestAnalyzeHeroGap(t *testing.T) {
	g := graph(t)
	a, err := learning.Analyze(g, learning.SampleProfile())
	if err != nil {
		t.Fatal(err)
	}
	// Kubernetes is missing, and DevOps is pulled in because Kubernetes
	// sits under it in skills.json. DevOps must come first.
	if got, want := ids(a.Missing()), []int{devOps, kubernetes}; !slices.Equal(got, want) {
		t.Errorf("missing = %v, want %v", got, want)
	}
	if got := ids(a.Met()); !slices.Contains(got, docker) {
		t.Errorf("Docker should be met by the declared level, met = %v", got)
	}
	for _, r := range a.Missing() {
		if len(r.Reasons) == 0 {
			t.Errorf("%s has no explanation", r.Name)
		}
	}
}

func TestAnalyzeRequiresGoal(t *testing.T) {
	p := learning.SampleProfile()
	p.GoalID = ""
	if _, err := learning.Analyze(graph(t), p); !errors.Is(err, learning.ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}

func TestAddAndRemoveSkills(t *testing.T) {
	g := graph(t)
	p := learning.SampleProfile()

	// Adding Azure DevOps pulls in its ancestors in root-first order.
	if err := p.AddTarget(g, azureDevOp); err != nil {
		t.Fatal(err)
	}
	a, _ := learning.Analyze(g, p)
	if got, want := ids(a.Missing()), []int{devOps, kubernetes, azure, azureDevOp}; !slices.Equal(got, want) {
		t.Errorf("after add, missing = %v, want %v", got, want)
	}

	// Removing a goal skill keeps it visible as excluded and out of the path.
	p.Exclude(kubernetes)
	a, path, _ := learning.Plan(g, p)
	if slices.Contains(ids(a.Missing()), kubernetes) || !slices.Contains(ids(a.Excluded()), kubernetes) {
		t.Errorf("Kubernetes should be excluded, analysis = %+v", a.Requirements)
	}
	if slices.Contains(stepIDs(path), kubernetes) {
		t.Error("excluded skill must not be a path step")
	}

	// Removing an added skill drops it entirely.
	p.Exclude(azureDevOp)
	p.Include(kubernetes)
	a, _ = learning.Analyze(g, p)
	if got, want := ids(a.Missing()), []int{devOps, kubernetes}; !slices.Equal(got, want) {
		t.Errorf("after remove, missing = %v, want %v", got, want)
	}

	if err := p.AddTarget(g, 999999); !errors.Is(err, learning.ErrInvalid) {
		t.Errorf("unknown skill err = %v", err)
	}
}

func TestPathHasExerciseAndPassCheckPerStep(t *testing.T) {
	g := graph(t)
	for _, goal := range learning.Goals() {
		p := learning.Profile{GoalID: goal.ID}
		_, path, err := learning.Plan(g, p)
		if err != nil {
			t.Fatal(err)
		}
		if len(path.Steps) == 0 {
			t.Fatalf("%s: empty path for empty profile", goal.ID)
		}
		for _, s := range path.Steps {
			if s.Exercise.Outcome == "" || s.Exercise.Task == "" || s.Exercise.PassCheck == "" {
				t.Errorf("%s step %s lacks outcome, exercise or pass check", goal.ID, s.Name)
			}
			if s.Exercise.Generic {
				t.Errorf("%s step %s uses a generic exercise; catalog skills should be hand-written", goal.ID, s.Name)
			}
		}
	}
}

// TestExerciseOutcomes pins the outcome titles of the hero steps and the
// fallback for a skill without a hand-written exercise.
func TestExerciseOutcomes(t *testing.T) {
	tests := []struct {
		id      int
		name    string
		outcome string
		generic bool
	}{
		{177, "DevOps", "Map how your Docker app gets to production", false},
		{88, "Kubernetes", "Deploy your app on a local Kubernetes cluster", false},
		{1491, "Azure DevOps", "Use Azure DevOps in a small working example", true},
	}
	for _, tc := range tests {
		e := learning.ExerciseFor(tc.id, tc.name, learning.Beginner)
		if e.Outcome != tc.outcome || e.Generic != tc.generic {
			t.Errorf("ExerciseFor(%d) = %q generic=%v, want %q generic=%v", tc.id, e.Outcome, e.Generic, tc.outcome, tc.generic)
		}
	}
}

func TestCompletionOrderAndValidation(t *testing.T) {
	g := graph(t)
	p := learning.SampleProfile()

	err := learning.CompleteStep(g, &p, kubernetes, "pods are running", true, now)
	if !errors.Is(err, learning.ErrInvalid) {
		t.Fatalf("Kubernetes before DevOps: err = %v, want ErrInvalid", err)
	}
	if err := learning.CompleteStep(g, &p, devOps, "diagram done", false, now); err == nil {
		t.Fatal("unconfirmed pass check must be rejected")
	}
	if err := learning.CompleteStep(g, &p, devOps, "  ", true, now); err == nil {
		t.Fatal("empty evidence must be rejected")
	}
	if err := learning.CompleteStep(g, &p, terraform, "x", true, now); err == nil {
		t.Fatal("step outside the path must be rejected")
	}
	if err := learning.CompleteStep(g, &p, devOps, "diagram done", true, now); err != nil {
		t.Fatal(err)
	}
	_, path, _ := learning.Plan(g, p)
	next, ok := path.Next()
	if !ok || next.SkillID != kubernetes {
		t.Fatalf("next = %+v, %v; want Kubernetes", next, ok)
	}
	if path.Done() != 1 || path.Complete() {
		t.Errorf("done = %d, complete = %v", path.Done(), path.Complete())
	}
	if err := learning.CompleteStep(g, &p, devOps, "again", true, now); err == nil {
		t.Error("completing twice must be rejected")
	}

	learning.UndoStep(&p, devOps)
	_, path, _ = learning.Plan(g, p)
	if path.Done() != 0 {
		t.Errorf("after undo done = %d", path.Done())
	}
}

// The hero scenario: complete DevOps for the Kubernetes goal, switch to the
// platform-engineer role, and keep the earned progress.
func TestReplanKeepsEarnedProgress(t *testing.T) {
	g := graph(t)
	p := learning.SampleProfile()
	if err := learning.CompleteStep(g, &p, devOps, "delivery diagram", true, now); err != nil {
		t.Fatal(err)
	}
	_, before, _ := learning.Plan(g, p)

	if err := p.SetGoal("platform-role"); err != nil {
		t.Fatal(err)
	}
	_, after, _ := learning.Plan(g, p)

	step, ok := after.Step(devOps)
	if !ok || step.Status != learning.StepDone || step.Completion == nil {
		t.Fatalf("DevOps should be carried over as done, got %+v", step)
	}
	if step.Completion.GoalID != "k8s-stack" {
		t.Errorf("completion should remember the goal it was earned under, got %q", step.Completion.GoalID)
	}
	next, _ := after.Next()
	if next.SkillID != kubernetes {
		t.Errorf("next = %s, want Kubernetes (DevOps prerequisite already done)", next.Name)
	}

	r := learning.Diff("goal changed", before, after)
	if !slices.Contains(r.CarriedOver, "DevOps") {
		t.Errorf("carried over = %v", r.CarriedOver)
	}
	for _, want := range []string{"Terraform", "GitHub Actions", "Grafana", "Bash"} {
		if !slices.Contains(r.Added, want) {
			t.Errorf("added = %v, missing %s", r.Added, want)
		}
	}
	if !r.Changed() || r.Next != "Kubernetes" {
		t.Errorf("replan = %+v", r)
	}

	// Switching to a goal that does not need DevOps keeps the completion in
	// history; switching back credits it again.
	if err := p.SetGoal("go-api-project"); err != nil {
		t.Fatal(err)
	}
	_, goPath, _ := learning.Plan(g, p)
	r = learning.Diff("goal changed", after, goPath)
	if !slices.Contains(r.KeptHistory, "DevOps") {
		t.Errorf("kept history = %v", r.KeptHistory)
	}
	_ = p.SetGoal("k8s-stack")
	_, back, _ := learning.Plan(g, p)
	if s, _ := back.Step(devOps); s.Status != learning.StepDone {
		t.Errorf("DevOps not credited after switching back: %+v", s)
	}
}

func TestDeclaringASkillRemovesItsStep(t *testing.T) {
	g := graph(t)
	p := learning.SampleProfile()
	if err := p.SetSkill(g, devOps, learning.Intermediate); err != nil {
		t.Fatal(err)
	}
	_, path, _ := learning.Plan(g, p)
	if got := stepIDs(path); !slices.Equal(got, []int{kubernetes}) {
		t.Errorf("steps = %v, want only Kubernetes", got)
	}
	if err := p.SetSkill(g, devOps, learning.Level(7)); err == nil {
		t.Error("invalid level accepted")
	}
	p.RemoveSkill(devOps)
	if p.DeclaredLevel(devOps) != learning.None {
		t.Error("skill not removed")
	}
}

func TestSetBasicsValidation(t *testing.T) {
	var p learning.Profile
	if err := p.SetBasics("", 3); err == nil {
		t.Error("empty name accepted")
	}
	if err := p.SetBasics("A", -1); err == nil {
		t.Error("negative years accepted")
	}
	if err := p.SetBasics(" Sample ", 3); err != nil || p.Name != "Sample" {
		t.Errorf("SetBasics = %v, name %q", err, p.Name)
	}
	if err := p.SetGoal("nope"); err == nil {
		t.Error("unknown goal accepted")
	}
}
