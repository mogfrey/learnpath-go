package skills_test

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"learnpath"
	"learnpath/internal/skills"
)

func TestParseOfficialGraph(t *testing.T) {
	g, err := skills.Parse(bytes.NewReader(learnpath.SkillsJSON))
	if err != nil {
		t.Fatalf("Parse official graph: %v", err)
	}
	if g.Len() != 100 {
		t.Errorf("Len = %d, want 100", g.Len())
	}
	k8s, ok := g.Lookup("kubernetes")
	if !ok || k8s.ID != 88 {
		t.Fatalf("Lookup(kubernetes) = %+v, %v", k8s, ok)
	}
	if got := g.Ancestors(88); !slices.Equal(got, []int{177}) {
		t.Errorf("Ancestors(Kubernetes) = %v, want [177 DevOps]", got)
	}
	// Azure DevOps -> Azure -> DevOps: root comes first.
	if got := g.Ancestors(1491); !slices.Equal(got, []int{177, 103}) {
		t.Errorf("Ancestors(Azure DevOps) = %v, want [177 103]", got)
	}
	if got := g.Ancestors(13); len(got) != 0 {
		t.Errorf("Docker is a root, got ancestors %v", got)
	}
}

func TestParseRejectsBadGraphs(t *testing.T) {
	tests := map[string]string{
		"unknown parent": `[{"id":1,"name":"A","parent_id":2}]`,
		"cycle":          `[{"id":1,"name":"A","parent_id":2},{"id":2,"name":"B","parent_id":1}]`,
		"duplicate id":   `[{"id":1,"name":"A","parent_id":null},{"id":1,"name":"B","parent_id":null}]`,
		"duplicate name": `[{"id":1,"name":"A","parent_id":null},{"id":2,"name":"a","parent_id":null}]`,
		"not json":       `nope`,
	}
	for name, in := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := skills.Parse(strings.NewReader(in)); err == nil {
				t.Fatal("expected error")
			}
		})
	}
	_, err := skills.Parse(strings.NewReader(tests["unknown parent"]))
	if !errors.Is(err, skills.ErrUnknownSkill) {
		t.Errorf("unknown parent error = %v, want ErrUnknownSkill", err)
	}
}
