package learning_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"learnpath/internal/learning"
)

// want describes one expected candidate.
type want struct {
	name     string
	selected bool
	known    bool
}

func TestPropose(t *testing.T) {
	g := graph(t)
	tests := []struct {
		text  string
		wants []want
		level map[string]learning.Level
	}{
		{"I use Docker daily and want to deploy on Kubernetes",
			[]want{{"Docker", false, true}, {"Kubernetes", true, false}}, nil},
		{"Learn K8S and terraform basics",
			[]want{{"Kubernetes", true, false}, {"Terraform", true, false}},
			// The level hint applies to the whole sentence.
			map[string]learning.Level{"Kubernetes": learning.Beginner, "Terraform": learning.Beginner}},
		{"Build a Go REST API backed by Postgres",
			[]want{{"Golang", true, false}, {"REST API", true, false}, {"PostgreSQL", true, false}}, nil},
		{"Set up Azure DevOps pipelines",
			[]want{{"Azure DevOps", true, false}}, nil},
		{"I know JavaScript and want to learn Java",
			[]want{{"JavaScript", false, true}, {"Java", true, false}}, nil},
		{"Ship Node.js services with React",
			[]want{{"Node.js", true, false}, {"React.js", true, false}}, nil},
		{"I want to go deeper into PostgreSQL.",
			[]want{{"PostgreSQL", true, false}}, nil},
		{"Kubernetes, kubernetes and k8s",
			[]want{{"Kubernetes", true, false}}, nil},
		{"Microservices with REST APIs",
			[]want{{"Microservices", true, false}, {"REST API", true, false}}, nil},
		{"Coming from C#, I want .NET Core",
			[]want{{"C#", false, true}, {".NET Core", true, false}}, nil},
		{"Design a mobile app",
			[]want{{"Design", false, false}, {"Mobile", false, false}}, nil},
		{"Become an expert in Kubernetes",
			[]want{{"Kubernetes", true, false}},
			map[string]learning.Level{"Kubernetes": learning.Advanced}},
		{"I want to bake sourdough bread", nil, nil},
	}
	for _, tc := range tests {
		t.Run(tc.text, func(t *testing.T) {
			_, got, err := learning.Propose(g, tc.text)
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tc.wants) {
				t.Fatalf("got %d candidates %+v, want %d", len(got), got, len(tc.wants))
			}
			for i, w := range tc.wants {
				c := got[i]
				if c.Name != w.name || c.Selected != w.selected || c.Known != w.known {
					t.Errorf("candidate %d = %s selected=%v known=%v, want %s selected=%v known=%v",
						i, c.Name, c.Selected, c.Known, w.name, w.selected, w.known)
				}
				lvl, ok := tc.level[c.Name]
				if !ok {
					lvl = learning.Intermediate
				}
				if c.Level != lvl {
					t.Errorf("%s level = %s, want %s", c.Name, c.Level, lvl)
				}
				if _, ok := g.Skill(c.SkillID); !ok {
					t.Errorf("%s: candidate id %d is not in the graph", c.Name, c.SkillID)
				}
			}
		})
	}
}

func TestProposeRejectsBadText(t *testing.T) {
	g := graph(t)
	for _, text := range []string{"", "   \n\t ", strings.Repeat("k8s ", 80)} {
		if _, _, err := learning.Propose(g, text); !errors.Is(err, learning.ErrInvalid) {
			t.Errorf("Propose(%.20q) err = %v, want ErrInvalid", text, err)
		}
	}
	clean, _, err := learning.Propose(g, "  learn\x00 Kubernetes\r\n ")
	if err != nil || clean != "learn  Kubernetes" {
		t.Errorf("clean = %q, %v", clean, err)
	}
}

func TestAliasesResolveToGraphSkills(t *testing.T) {
	if bad := learning.AliasesValid(graph(t)); len(bad) > 0 {
		t.Errorf("aliases that do not resolve or collide: %v", bad)
	}
}

func TestSetCustomGoal(t *testing.T) {
	g := graph(t)
	tests := []struct {
		name    string
		text    string
		targets []learning.Target
		wantErr string
	}{
		{"unknown skill", "x", []learning.Target{{SkillID: 999999, Level: learning.Beginner}}, "unknown skill"},
		{"bad level", "x", []learning.Target{{SkillID: kubernetes, Level: 9}}, "level must be"},
		{"none", "x", nil, "pick at least one skill"},
		{"empty text", " ", []learning.Target{{SkillID: kubernetes, Level: learning.Beginner}}, "describe your goal"},
		{"too many", "x", func() []learning.Target {
			var ts []learning.Target
			for _, id := range []int{13, 233, 204, 88, 152, 1183, 134, 97, 52} {
				ts = append(ts, learning.Target{SkillID: id, Level: learning.Beginner})
			}
			return ts
		}(), "at most 8"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			p := learning.SampleProfile()
			err := p.SetCustomGoal(g, tc.text, tc.targets)
			if !errors.Is(err, learning.ErrInvalid) || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, want ErrInvalid containing %q", err, tc.wantErr)
			}
			if p.GoalID != "k8s-stack" || p.Custom != nil {
				t.Errorf("a rejected custom goal changed the profile: %q %+v", p.GoalID, p.Custom)
			}
		})
	}

	// Duplicates merge at the higher level.
	p := learning.SampleProfile()
	err := p.SetCustomGoal(g, "Kubernetes and Terraform", []learning.Target{
		{SkillID: kubernetes, Level: learning.Beginner},
		{SkillID: terraform, Level: learning.Beginner},
		{SkillID: kubernetes, Level: learning.Advanced},
	})
	if err != nil {
		t.Fatal(err)
	}
	goal, ok := p.Goal(g)
	if !ok || goal.Kind != learning.KindCustom || goal.Title != "Learn Kubernetes and Terraform" || goal.Short != "Kubernetes and Terraform" {
		t.Fatalf("goal = %+v, %v", goal, ok)
	}
	if want := []learning.Target{{SkillID: kubernetes, Level: learning.Advanced}, {SkillID: terraform, Level: learning.Beginner}}; !slices.Equal(goal.Targets, want) {
		t.Errorf("targets = %+v, want %+v", goal.Targets, want)
	}
}

// Completed work carries across custom and preset goals in both directions.
func TestCustomGoalKeepsEarnedProgress(t *testing.T) {
	g := graph(t)
	p := learning.SampleProfile()
	if err := p.SetGoal(learning.CustomGoalID); err == nil {
		t.Fatal("switching to a custom goal that was never saved must fail")
	}
	if err := learning.CompleteStep(g, &p, devOps, "delivery diagram", true, now); err != nil {
		t.Fatal(err)
	}
	if err := p.SetCustomGoal(g, "I want Terraform", []learning.Target{{SkillID: terraform, Level: learning.Beginner}}); err != nil {
		t.Fatal(err)
	}
	_, path, err := learning.Plan(g, p)
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := path.Step(devOps); s.Status != learning.StepDone {
		t.Fatalf("DevOps not carried into the custom goal: %+v", s)
	}
	if err := learning.CompleteStep(g, &p, terraform, "plan applied", true, now); err != nil {
		t.Fatal(err)
	}
	if c := p.Completed[len(p.Completed)-1]; c.GoalID != learning.CustomGoalID || c.GoalTitle != "Learn Terraform" {
		t.Errorf("completion goal = %q %q", c.GoalID, c.GoalTitle)
	}

	// To a preset and back: both completions count, the custom goal is kept.
	if err := p.SetGoal("platform-role"); err != nil {
		t.Fatal(err)
	}
	_, path, _ = learning.Plan(g, p)
	for _, id := range []int{devOps, terraform} {
		if s, _ := path.Step(id); s.Status != learning.StepDone {
			t.Errorf("platform-role: %d not done: %+v", id, s)
		}
	}
	if err := p.SetGoal(learning.CustomGoalID); err != nil {
		t.Fatal(err)
	}
	_, path, _ = learning.Plan(g, p)
	if !path.Complete() {
		t.Errorf("custom goal should be complete again, done %d of %d", path.Done(), len(path.Steps))
	}
}
