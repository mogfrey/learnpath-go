package learning_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"learnpath"
	"learnpath/internal/learning"
)

const tinyGraph = `[{"id":1,"name":"SQL","parent_id":null},{"id":2,"name":"PostgreSQL","parent_id":1}]`

func enriched(nodes ...string) []byte { return []byte("[" + strings.Join(nodes, ",") + "]") }

const (
	sqlNode = `{"id":1,"name":"SQL","parent_id":null,"exercise":{"outcome":"Query data","task":"Write a JOIN.","pass_check":"It returns the predicted rows."}}`
	pgNode  = `{"id":2,"name":"PostgreSQL","parent_id":1,"exercise":{"outcome":"Index a table","task":"Add an index.","pass_check":"EXPLAIN uses it."}}`
)

func TestParseEnriched(t *testing.T) {
	cat, err := learning.ParseEnriched([]byte(tinyGraph), enriched(sqlNode, pgNode))
	if err != nil {
		t.Fatal(err)
	}
	if cat.Len() != 2 || cat.Source() != learning.SourceEnriched {
		t.Fatalf("catalog: %d from %q", cat.Len(), cat.Source())
	}
	if e := cat.For(2, "PostgreSQL", learning.Beginner); e.Outcome != "Index a table" || e.PassCheck != "EXPLAIN uses it." || e.Generic {
		t.Errorf("exercise: %+v", e)
	}
	// A skill outside the catalog (a graph extension) stays generic and is
	// never labelled as generated.
	if e := cat.For(99, "Zig", learning.Beginner); !e.Generic || !strings.Contains(e.Task, "Zig") {
		t.Errorf("unknown skill: %+v", e)
	}
}

func TestParseEnrichedRejects(t *testing.T) {
	long := `{"id":2,"name":"PostgreSQL","parent_id":1,"exercise":{"outcome":"` + strings.Repeat("x", learning.MaxOutcomeChars+1) + `","task":"t","pass_check":"p"}}`
	for _, tc := range []struct {
		name string
		data []byte
		want string
	}{
		{"not json", []byte("{"), "not a valid"},
		{"missing node", enriched(sqlNode), "1 entries, skills.json has 2"},
		{"extra node", enriched(sqlNode, pgNode, `{"id":3,"name":"X","parent_id":null,"exercise":{"outcome":"o","task":"t","pass_check":"p"}}`), "3 entries"},
		{"wrong order", enriched(pgNode, sqlNode), "entry 0"},
		{"renamed", enriched(sqlNode, strings.Replace(pgNode, "PostgreSQL", "Postgres", 1)), "entry 1"},
		{"reparented", enriched(sqlNode, strings.Replace(pgNode, `"parent_id":1`, `"parent_id":null`, 1)), "entry 1"},
		{"no exercise", enriched(sqlNode, `{"id":2,"name":"PostgreSQL","parent_id":1}`), "has no exercise"},
		{"empty task", enriched(sqlNode, strings.Replace(pgNode, `"Add an index."`, `"  "`, 1)), "task is empty"},
		{"too long", enriched(sqlNode, long), "longer than"},
		{"control char", enriched(sqlNode, strings.Replace(pgNode, "Add an index.", `Add\u0007`, 1)), "control character"},
		{"unknown field", enriched(sqlNode, strings.Replace(pgNode, `"pass_check"`, `"passCheck"`, 1)), "unknown field"},
		{"trailing data", append(enriched(sqlNode, pgNode), []byte(" []")...), "trailing data"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := learning.ParseEnriched([]byte(tinyGraph), tc.data)
			if !errors.Is(err, learning.ErrBadCatalog) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want ErrBadCatalog mentioning %q", err, tc.want)
			}
		})
	}
}

func TestLoadCatalog(t *testing.T) {
	cat, err := learning.LoadCatalog([]byte(tinyGraph), nil, false)
	if err != nil || cat != learning.StarterCatalog() || cat.Source() != learning.SourceStarter {
		t.Fatalf("absent artifact: %v, %v", cat, err)
	}
	// A present but broken artifact is an error, never a silent fallback.
	if _, err := learning.LoadCatalog([]byte(tinyGraph), []byte("[]"), true); !errors.Is(err, learning.ErrBadCatalog) {
		t.Fatalf("broken artifact: %v", err)
	}
}

// syntheticEnriched builds a well-formed stand-in for skills.enriched.json
// from the real skills.json, so tests do not depend on the artifact.
func syntheticEnriched(t *testing.T) []byte {
	t.Helper()
	var nodes []map[string]any
	if err := json.Unmarshal(learnpath.SkillsJSON, &nodes); err != nil {
		t.Fatal(err)
	}
	for _, n := range nodes {
		n["exercise"] = map[string]string{"outcome": fmt.Sprintf("Synthetic outcome for %s", n["name"]), "task": "Synthetic task.", "pass_check": "Synthetic check."}
	}
	b, err := json.Marshal(nodes)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestPlanWithCatalog proves the injected catalog supplies every step's
// exercise and that exercise text changes nothing about the plan itself.
func TestPlanWithCatalog(t *testing.T) {
	g := graph(t)
	cat, err := learning.ParseEnriched(learnpath.SkillsJSON, syntheticEnriched(t))
	if err != nil {
		t.Fatal(err)
	}
	if cat.Len() != g.Len() {
		t.Fatalf("catalog covers %d of %d skills", cat.Len(), g.Len())
	}
	for _, goal := range learning.Goals() {
		p := learning.SampleProfile()
		p.GoalID = goal.ID
		_, base, err := learning.Plan(g, p)
		if err != nil {
			t.Fatal(err)
		}
		_, withCat, err := learning.PlanWith(g, p, cat)
		if err != nil {
			t.Fatal(err)
		}
		if len(base.Steps) == 0 || len(base.Steps) != len(withCat.Steps) {
			t.Fatalf("%s steps: %d vs %d", goal.ID, len(base.Steps), len(withCat.Steps))
		}
		for i, s := range withCat.Steps {
			b := base.Steps[i]
			if s.SkillID != b.SkillID || s.Status != b.Status || s.To != b.To || s.Number != b.Number {
				t.Errorf("%s step %d differs: %+v vs %+v", goal.ID, i, s, b)
			}
			if s.Exercise.Outcome != "Synthetic outcome for "+s.Name || s.Exercise.Generic {
				t.Errorf("%s step %s exercise not from the catalog: %+v", goal.ID, s.Name, s.Exercise)
			}
		}
	}
}
