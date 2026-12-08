package learning_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"learnpath/internal/learning"
)

// k8sGoal is the sample goal's skills in learning order: DevOps, Docker,
// Linux, Kubernetes.
var k8sGoal = []int{177, 13, 204, 88}

// suggested renders suggestions as "Name level basis[*]" (* = pre-ticked).
func suggested(t *testing.T, text string, goal []int) []string {
	t.Helper()
	_, got, err := learning.SuggestKnown(graph(t), text, goal)
	if err != nil {
		t.Fatalf("SuggestKnown(%q): %v", text, err)
	}
	var out []string
	for _, s := range got {
		basis := map[learning.Basis]string{learning.LevelStated: "stated", learning.LevelNotStated: "unstated",
			learning.MentionOnly: "mention", learning.Unsure: "unsure"}[s.Basis]
		row := fmt.Sprintf("%s %s %s", s.Name, s.Level, basis)
		if s.Preselect() {
			row += "*"
		}
		out = append(out, row)
	}
	return out
}

func TestSuggestKnown(t *testing.T) {
	cases := []struct {
		name, text string
		want       []string
	}{
		{"levels from the learner's own words",
			"I use Docker and Linux every day. I've written a bit of YAML and tried kubectl once.",
			[]string{"Docker advanced stated*", "Linux advanced stated*", "Kubernetes beginner stated*"}},
		{"production use", "I run Kubernetes in production", []string{"Kubernetes advanced stated*"}},
		{"known without a level is a conservative beginner", "I know Docker",
			[]string{"Docker beginner unstated*"}},
		{"goal first, then the rest in text order; other skills are not ticked",
			"Comfortable with Git, I know Docker",
			[]string{"Docker beginner unstated*", "Git intermediate stated"}},
		{"negation before the skill", "I have not used Kubernetes in production", nil},
		{"negation after the skill", "Docker daily. Kubernetes? Not really.", []string{"Docker advanced stated*"}},
		{"contrast splits clauses", "I use Docker daily but never touched Kubernetes",
			[]string{"Docker advanced stated*"}},
		{"and I starts a new clause", "I want to learn Kubernetes and I use Linux often",
			[]string{"Linux intermediate stated*"}},
		{"wanting to learn is not knowing", "I want to learn Kubernetes", nil},
		{"don't know", "I don't know Terraform at all", nil},
		{"hedges are unsure and unticked", "I think I know Linux", []string{"Linux beginner unsure"}},
		{"not sure is a hedge, not a negation", "Not sure how good my Docker is", []string{"Docker beginner unsure"}},
		{"a bare mention is not ticked", "Kubernetes looks interesting", []string{"Kubernetes beginner mention"}},
		{"as well is not a level", "I use Git as well", []string{"Git beginner unstated"}},
		{"first clear mention wins", "Never used Docker in prod. I use Docker a bit at home.",
			[]string{"Docker beginner stated*"}},
		{"a question is unsure", "Docker? I use it a bit", []string{"Docker beginner unsure"}},
		{"go as the language", "I write Go every day", []string{"Golang advanced stated"}},
		{"curly apostrophes", "I haven’t used Kubernetes", nil},
		{"no catalog skill", "I like building web apps", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := suggested(t, tc.text, k8sGoal)
			if strings.Join(got, "|") != strings.Join(tc.want, "|") {
				t.Errorf("SuggestKnown(%q)\n got  %q\n want %q", tc.text, got, tc.want)
			}
		})
	}
}

// The goal never adds a skill: the same words give the same skills under
// any goal, only ordering and ticks change.
func TestSuggestKnownGoalOnlyRanks(t *testing.T) {
	text := "I use Git daily and Docker a bit"
	if got := suggested(t, text, nil); strings.Join(got, "|") != "Git advanced stated|Docker beginner stated" {
		t.Errorf("no goal: %q", got)
	}
	if got := suggested(t, text, k8sGoal); strings.Join(got, "|") != "Docker beginner stated*|Git advanced stated" {
		t.Errorf("k8s goal: %q", got)
	}
}

func TestSuggestKnownEvidenceAndBounds(t *testing.T) {
	g := graph(t)
	_, got, err := learning.SuggestKnown(g, "I run   Kubernetes in production", nil)
	if err != nil || len(got) != 1 || got[0].Evidence != "Kubernetes in production" {
		t.Errorf("evidence = %+v, %v", got, err)
	}
	for _, text := range []string{"", "  \n ", strings.Repeat("Docker ", 50)} {
		if _, _, err := learning.SuggestKnown(g, text, nil); !errors.Is(err, learning.ErrInvalid) {
			t.Errorf("SuggestKnown(%.20q) err = %v, want ErrInvalid", text, err)
		}
	}
	long := "I use " + strings.Repeat("x", 120) + " Docker daily"
	if _, got, err := learning.SuggestKnown(g, long, nil); err != nil || len([]rune(got[0].Evidence)) > 60 {
		t.Errorf("long evidence = %+v, %v", got, err)
	}
}
