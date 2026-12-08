package learning_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"learnpath"
	"learnpath/internal/learning"
)

const (
	sqlTasks = `[{"id":"setup","text":"Create a tiny SQLite file with two tables."},{"id":"build","text":"Write the JOIN query into a saved .sql file."},{"id":"verify","text":"Run it and compare the rows with your prediction."}]`
	pgTasks  = `[{"id":"setup","text":"Start a disposable PostgreSQL container locally."},{"id":"build","text":"Add an index on the join column of one table."},{"id":"verify","text":"Run EXPLAIN and confirm the plan uses the index."}]`
)

// withTasks turns an enriched node into its checklist row.
func withTasks(node, tasks string) string {
	return strings.Replace(node, `"pass_check":`, `"mini_tasks":`+tasks+`,"pass_check":`, 1)
}

func TestParseChecklists(t *testing.T) {
	cat, err := learning.ParseChecklists([]byte(tinyGraph), enriched(sqlNode, pgNode), enriched(withTasks(sqlNode, sqlTasks), withTasks(pgNode, pgTasks)))
	if err != nil {
		t.Fatal(err)
	}
	if cat.Len() != 2 || cat.Checklists() != 2 || cat.Source() != learning.SourceEnriched {
		t.Fatalf("catalog: %d exercises, %d checklists, from %q", cat.Len(), cat.Checklists(), cat.Source())
	}
	e := cat.For(2, "PostgreSQL", learning.Beginner)
	if e.Outcome != "Index a table" || len(e.MiniTasks) != 3 || e.MiniTasks[1] != (learning.MiniTask{ID: "build", Text: "Add an index on the join column of one table."}) {
		t.Fatalf("exercise: %+v", e)
	}
	// The catalog is immutable: changing a returned exercise changes nothing.
	e.MiniTasks[0].Text = "changed"
	if cat.For(2, "PostgreSQL", learning.Beginner).MiniTasks[0].Text == "changed" {
		t.Fatal("For returned the catalog's own mini-task slice")
	}
	// The enriched catalog alone and the starter set have no checklists.
	plain, _ := learning.ParseEnriched([]byte(tinyGraph), enriched(sqlNode, pgNode))
	if plain.Checklists() != 0 || len(plain.For(1, "SQL", learning.Beginner).MiniTasks) != 0 ||
		learning.StarterCatalog().Checklists() != 0 || len(learning.ExerciseFor(88, "Kubernetes", learning.Intermediate).MiniTasks) != 0 {
		t.Fatal("a catalog without the checklist artifact has mini-tasks")
	}
	// A skill outside the catalog gets the generic exercise, never mini-tasks.
	if g := cat.For(99, "Zig", learning.Beginner); !g.Generic || len(g.MiniTasks) != 0 {
		t.Fatalf("generic exercise: %+v", g)
	}
}

func TestParseChecklistsRejects(t *testing.T) {
	good := withTasks(pgNode, pgTasks)
	sqlRow := withTasks(sqlNode, sqlTasks)
	replace := func(old, new string) []byte { return enriched(sqlRow, strings.Replace(good, old, new, 1)) }
	for _, tc := range []struct {
		name string
		data []byte
		want string
	}{
		{"not json", []byte("{"), "not a valid checklist"},
		{"missing row", enriched(sqlRow), "1 entries"},
		{"wrong order", enriched(good, sqlRow), "entry 0"},
		{"renamed", replace("PostgreSQL", "Postgres"), "entry 1"},
		{"no exercise", enriched(sqlRow, `{"id":2,"name":"PostgreSQL","parent_id":1}`), "has no exercise"},
		{"exercise text changed", replace("Add an index.", "Add two indexes."), "differs from skills.enriched.json"},
		{"no mini_tasks", enriched(sqlRow, pgNode), "has 0 mini-tasks"},
		{"two mini_tasks", replace(`,{"id":"verify","text":"Run EXPLAIN and confirm the plan uses the index."}`, ""), "has 2 mini-tasks"},
		{"wrong id order", replace(`"id":"setup"`, `"id":"build"`), `is "build", want "setup"`},
		{"too short", replace("Start a disposable PostgreSQL container locally.", "Start it."), "shorter than 20"},
		{"too long", replace("Start a disposable PostgreSQL container locally.", strings.Repeat("x", learning.MaxMiniTaskChars+1)), "longer than 240"},
		{"control char", replace("Start a disposable", `Start a\u0007disposable`), "control character"},
		{"duplicate text", replace("Start a disposable PostgreSQL container locally.", "write the JOIN query, into a saved .SQL file!"), `repeats a mini-task of "SQL"`},
		{"unknown field", replace(`"text":"Start`, `"done":true,"text":"Start`), "unknown field"},
		{"trailing data", append(enriched(sqlRow, good), []byte(" []")...), "trailing data"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := learning.ParseChecklists([]byte(tinyGraph), enriched(sqlNode, pgNode), tc.data)
			if !errors.Is(err, learning.ErrBadChecklists) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want ErrBadChecklists mentioning %q", err, tc.want)
			}
		})
	}
	// The enriched catalog is validated first, so its own errors come back.
	if _, err := learning.ParseChecklists([]byte(tinyGraph), enriched(sqlNode), enriched(sqlRow, good)); !errors.Is(err, learning.ErrBadCatalog) {
		t.Fatalf("bad enriched file: %v", err)
	}
}

func TestLoadCatalogs(t *testing.T) {
	en, cl := enriched(sqlNode, pgNode), enriched(withTasks(sqlNode, sqlTasks), withTasks(pgNode, pgTasks))
	if cat, err := learning.LoadCatalogs([]byte(tinyGraph), nil, false, nil, false); err != nil || cat != learning.StarterCatalog() {
		t.Fatalf("nothing embedded: %v, %v", cat, err)
	}
	if cat, err := learning.LoadCatalogs([]byte(tinyGraph), en, true, nil, false); err != nil || cat.Checklists() != 0 || cat.Len() != 2 {
		t.Fatalf("enriched only: %v, %v", cat, err)
	}
	if cat, err := learning.LoadCatalogs([]byte(tinyGraph), en, true, cl, true); err != nil || cat.Checklists() != 2 {
		t.Fatalf("both: %v, %v", cat, err)
	}
	// Checklists without the catalog they extend, or a broken checklist
	// file, stop start-up instead of falling back.
	if _, err := learning.LoadCatalogs([]byte(tinyGraph), nil, false, cl, true); !errors.Is(err, learning.ErrBadChecklists) {
		t.Fatalf("checklists without enriched: %v", err)
	}
	if _, err := learning.LoadCatalogs([]byte(tinyGraph), en, true, []byte("[]"), true); !errors.Is(err, learning.ErrBadChecklists) {
		t.Fatalf("broken checklists: %v", err)
	}
}

func TestChecklistVariant(t *testing.T) {
	e := learning.Exercise{Outcome: "o", Task: "t", PassCheck: "p", MiniTasks: []learning.MiniTask{{"setup", "a"}, {"build", "b"}, {"verify", "c"}}}
	v := e.ChecklistVariant()
	if !strings.HasPrefix(v, "builtin-") || v != e.ChecklistVariant() {
		t.Fatalf("variant %q is not stable", v)
	}
	changed := e
	changed.MiniTasks = slices.Clone(e.MiniTasks)
	changed.MiniTasks[2].Text = "c2"
	retasked := e
	retasked.Task = "t2"
	if changed.ChecklistVariant() == v || retasked.ChecklistVariant() == v {
		t.Fatal("a changed exercise kept the same checklist variant")
	}
	if (learning.Exercise{Task: "t"}).ChecklistVariant() != "" {
		t.Fatal("an exercise without mini-tasks has a checklist variant")
	}
}

// checklistCatalog is the offline catalog with synthetic mini-tasks: test
// data only, built from the synthetic enriched stand-in.
func checklistCatalog(t *testing.T) *learning.Catalog {
	t.Helper()
	en := syntheticEnriched(t)
	var nodes []map[string]any
	if err := json.Unmarshal(en, &nodes); err != nil {
		t.Fatal(err)
	}
	for _, n := range nodes {
		ex := n["exercise"].(map[string]any)
		var tasks []map[string]string
		for _, id := range learning.MiniTaskIDs {
			tasks = append(tasks, map[string]string{"id": id, "text": fmt.Sprintf("Synthetic %s step for skill %v (%s).", id, n["id"], n["name"])})
		}
		ex["mini_tasks"] = tasks
	}
	cl, err := json.Marshal(nodes)
	if err != nil {
		t.Fatal(err)
	}
	cat, err := learning.ParseChecklists(learnpath.SkillsJSON, en, cl)
	if err != nil {
		t.Fatal(err)
	}
	return cat
}

// TestMiniTasksGateCompletion walks one milestone: ticks are saved and
// unticked freely, never complete it on their own, and finishing needs all
// of them plus the existing evidence check.
func TestMiniTasksGateCompletion(t *testing.T) {
	g, cat := graph(t), checklistCatalog(t)
	at := time.Date(2026, 12, 8, 9, 0, 0, 0, time.UTC)
	p := learning.SampleProfile()
	_, path, err := learning.PlanWith(g, p, cat)
	if err != nil {
		t.Fatal(err)
	}
	step, _ := path.Step(devOps)
	v := step.Exercise.ChecklistVariant()
	set := func(lvl learning.Level, variant string, done ...string) error {
		return learning.SetMiniTasks(g, &p, cat, devOps, lvl, variant, done, at)
	}

	for name, err := range map[string]error{
		"wrong level":    set(learning.Advanced, v, "setup"),
		"wrong variant":  set(step.To, "builtin-0000000000000000", "setup"),
		"no variant":     set(step.To, "", "setup"),
		"unknown task":   set(step.To, v, "deploy"),
		"too many":       set(step.To, v, "setup", "build", "verify", "setup"),
		"locked step":    learning.SetMiniTasks(g, &p, cat, kubernetes, learning.Intermediate, v, []string{"setup"}, at),
		"not in path":    learning.SetMiniTasks(g, &p, cat, 92, learning.Beginner, v, []string{"setup"}, at),
		"finish 0 of 3":  learning.CompleteStepWith(g, &p, cat, devOps, learning.Finish{Evidence: "e", Confirmed: true}, at),
		"finish stale v": set(step.To, v+"x", "setup", "build", "verify"),
	} {
		if !errors.Is(err, learning.ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	if len(p.Checklists) != 0 || len(p.Completed) != 0 {
		t.Fatalf("refused changes were applied: %+v %+v", p.Checklists, p.Completed)
	}

	// Two ticks in any order are saved in checklist order; saving the same
	// ticks again is a no-op, not a duplicate.
	if err := set(step.To, v, "verify", "setup", "verify"); err != nil {
		t.Fatal(err)
	}
	before := slices.Clone(p.Checklists)
	if err := learning.SetMiniTasks(g, &p, cat, devOps, step.To, v, []string{"setup", "verify"}, at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got := p.Ticks(devOps, step.To, v); !slices.Equal(got, []string{"setup", "verify"}) || len(p.Checklists) != 1 || !p.Checklists[0].At.Equal(before[0].At) {
		t.Fatalf("ticks = %v, entries %+v", got, p.Checklists)
	}

	// 2 of 3 does not finish, and readiness is unchanged.
	err = learning.CompleteStepWith(g, &p, cat, devOps, learning.Finish{Evidence: "diagram.png", Confirmed: true}, at)
	if err == nil || !strings.Contains(err.Error(), "tick all 3 mini-tasks before finishing (2 of 3 done)") {
		t.Fatalf("finish with 2 of 3: %v", err)
	}
	if a, _, _ := learning.PlanWith(g, p, cat); len(p.Completed) != 0 || a.Requirements[0].Earned != learning.None {
		t.Fatalf("an incomplete checklist gave credit: %+v", p.Completed)
	}

	// Unticking before finishing works, down to nothing.
	if err := set(step.To, v, "setup"); err != nil || !slices.Equal(p.Ticks(devOps, step.To, v), []string{"setup"}) {
		t.Fatalf("untick: %v, %v", err, p.Ticks(devOps, step.To, v))
	}
	if err := set(step.To, v); err != nil || len(p.Checklists) != 0 {
		t.Fatalf("untick all: %v, %+v", err, p.Checklists)
	}

	// All three, plus the evidence check, finish the milestone.
	if err := set(step.To, v, "setup", "build", "verify"); err != nil {
		t.Fatal(err)
	}
	if err := learning.CompleteStepWith(g, &p, cat, devOps, learning.Finish{Evidence: "diagram.png", Confirmed: false}, at); err == nil {
		t.Fatal("finished without confirming the pass check")
	}
	if err := learning.CompleteStepWith(g, &p, cat, devOps, learning.Finish{Evidence: "diagram.png", Confirmed: true}, at); err != nil {
		t.Fatal(err)
	}
	// A finished milestone's ticks are kept but can no longer change.
	if err := set(step.To, v, "setup"); !errors.Is(err, learning.ErrInvalid) || len(p.Ticks(devOps, step.To, v)) != 3 {
		t.Fatalf("ticks changed on a finished milestone: %v", err)
	}
}

// TestGeneratedAlternativeSkipsBuiltinChecklist: an accepted generated
// exercise has no checklist, so its completion does not need the built-in
// ticks, and the built-in ticks are left as they were.
func TestGeneratedAlternativeSkipsBuiltinChecklist(t *testing.T) {
	g, cat := graph(t), checklistCatalog(t)
	p := learning.SampleProfile()
	_, path, _ := learning.PlanWith(g, p, cat)
	step, _ := path.Step(devOps)
	v := step.Exercise.ChecklistVariant()
	at := now
	if err := learning.SetMiniTasks(g, &p, cat, devOps, step.To, v, []string{"build"}, at); err != nil {
		t.Fatal(err)
	}
	if err := learning.CompleteStepWith(g, &p, cat, devOps, learning.Finish{Evidence: "e", Confirmed: true, Generated: true}, at); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.Ticks(devOps, step.To, v), []string{"build"}) {
		t.Fatalf("built-in ticks changed: %v", p.Ticks(devOps, step.To, v))
	}
}

// TestTicksFollowSkillLevelAcrossGoals: ticks belong to a skill at a level
// and exercise, not to a goal. Another goal with the same milestone shows
// them; a goal needing a different level starts that checklist fresh.
func TestTicksFollowSkillLevelAcrossGoals(t *testing.T) {
	g, cat := graph(t), checklistCatalog(t)
	p := learning.SampleProfile()
	at := now
	_, path, _ := learning.PlanWith(g, p, cat)
	dv, _ := path.Step(devOps)
	if err := learning.SetMiniTasks(g, &p, cat, devOps, dv.To, dv.Exercise.ChecklistVariant(), []string{"setup", "build", "verify"}, at); err != nil {
		t.Fatal(err)
	}
	if err := learning.CompleteStepWith(g, &p, cat, devOps, learning.Finish{Evidence: "e", Confirmed: true}, at); err != nil {
		t.Fatal(err)
	}
	_, path, _ = learning.PlanWith(g, p, cat)
	k8s, _ := path.Step(kubernetes)
	if err := learning.SetMiniTasks(g, &p, cat, kubernetes, k8s.To, k8s.Exercise.ChecklistVariant(), []string{"setup", "build"}, at); err != nil {
		t.Fatal(err)
	}

	if err := p.SetGoal("platform-role"); err != nil {
		t.Fatal(err)
	}
	_, path, _ = learning.PlanWith(g, p, cat)
	if s, _ := path.Step(devOps); s.Status != learning.StepDone {
		t.Fatalf("DevOps lost its completion on a goal switch: %s", s.Status)
	}
	if s, _ := path.Step(kubernetes); s.To != k8s.To || len(p.Ticks(kubernetes, s.To, s.Exercise.ChecklistVariant())) != 2 {
		t.Fatal("Kubernetes ticks did not carry to a goal with the same milestone")
	}

	if err := p.SetCustomGoal(g, "Run Kubernetes in production", []learning.Target{{SkillID: kubernetes, Level: learning.Advanced}}); err != nil {
		t.Fatal(err)
	}
	_, path, _ = learning.PlanWith(g, p, cat)
	s, _ := path.Step(kubernetes)
	if s.To != learning.Advanced || len(p.Ticks(kubernetes, s.To, s.Exercise.ChecklistVariant())) != 0 {
		t.Fatalf("ticks for %s level counted at %s", k8s.To, s.To)
	}
	if err := learning.CompleteStepWith(g, &p, cat, kubernetes, learning.Finish{Evidence: "e", Confirmed: true}, at); err == nil {
		t.Fatal("the advanced milestone finished on intermediate ticks")
	}
	if len(p.Ticks(kubernetes, learning.Intermediate, k8s.Exercise.ChecklistVariant())) != 2 {
		t.Fatal("the intermediate ticks were dropped")
	}
}

// TestEarlierCompletionsNeedNoChecklist: work finished before checklists
// existed stays finished and keeps its credit when they arrive.
func TestEarlierCompletionsNeedNoChecklist(t *testing.T) {
	g, cat := graph(t), checklistCatalog(t)
	p := learning.SampleProfile()
	if err := learning.CompleteStep(g, &p, devOps, "old diagram", true, time.Now()); err != nil {
		t.Fatal(err)
	}
	old := slices.Clone(p.Completed)
	a, path, err := learning.PlanWith(g, p, cat)
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := path.Step(devOps); s.Status != learning.StepDone || s.Completion == nil || s.Completion.Evidence != "old diagram" {
		t.Fatalf("earlier completion not credited: %+v", s)
	}
	for _, r := range a.Requirements {
		if r.SkillID == devOps && r.Status != learning.StatusMet {
			t.Fatalf("DevOps readiness changed: %s", r.Status)
		}
	}
	if !slices.Equal(p.Completed, old) || len(p.Checklists) != 0 {
		t.Fatal("planning with checklists changed the record")
	}
}
