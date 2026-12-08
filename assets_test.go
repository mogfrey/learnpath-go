package learnpath_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"

	"learnpath"
	"learnpath/internal/learning"
	"learnpath/internal/skills"
)

// skillsJSONSHA256 pins the official skills.json. The graph and the
// offline catalog's provenance depend on it staying byte-for-byte as shipped.
const skillsJSONSHA256 = "5252059e5f96d00962be5c049b8726047dc417ef97dac1d51f4dee6d9dec713e"

func TestSkillsJSONUnchanged(t *testing.T) {
	sum := sha256.Sum256(learnpath.SkillsJSON)
	if got := hex.EncodeToString(sum[:]); got != skillsJSONSHA256 {
		t.Fatalf("embedded skills.json sha256 = %s, want %s: the official graph was modified", got, skillsJSONSHA256)
	}
	disk, err := os.ReadFile("skills.json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(disk, learnpath.SkillsJSON) {
		t.Fatal("skills.json on disk differs from the embedded copy")
	}
}

// preserved pins the files that must stay exactly as delivered: the
// challenge's own files and the prior offline catalog, which the checklist
// artifact extends in a separate file instead of editing it.
var preserved = map[string]string{
	"skills.json":          skillsJSONSHA256,
	"PROXIFY_BRIEF.md":     "0204e5dd653a32a869d58914c240535913d77f2f0394da4c63902550f8fbdf56",
	"STACK_TIERS.md":       "2f4ef5351600af0c4327cd03eb2ef7fb53824604dff3e809addac4965b7b683f",
	"skills.enriched.json": "2078342d2b5d901978cf52769cdfc4f6a1924ee2e51a24cfab6c445ba1b4166c",
}

func TestPreservedFilesUnchanged(t *testing.T) {
	for name, want := range preserved {
		b, err := os.ReadFile(name)
		if errors.Is(err, fs.ErrNotExist) && name == learning.EnrichedFile {
			t.Logf("%s NOT PRESENT: nothing to pin", name)
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(b)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s sha256 = %s, want %s: a preserved file was modified", name, got, want)
		}
	}
	if en, ok := learnpath.EnrichedJSON(); ok {
		disk, err := os.ReadFile(learning.EnrichedFile)
		if err != nil || !bytes.Equal(disk, en) {
			t.Errorf("%s on disk differs from the embedded copy (%v)", learning.EnrichedFile, err)
		}
	}
}

// TestPreservedFilesMatchGit compares each preserved file Git tracks with
// its committed copy at HEAD. It skips where Git or the history is not
// available (a source archive); the SHA-256 pins above still apply.
func TestPreservedFilesMatchGit(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not available")
	}
	checked := 0
	for name := range preserved {
		if exec.Command("git", "ls-files", "--error-unmatch", "--", name).Run() != nil {
			continue // not tracked (yet)
		}
		head, err := exec.Command("git", "show", "HEAD:"+name).Output()
		if err != nil {
			t.Skipf("no git history here: %v", err)
		}
		disk, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(head, disk) {
			t.Errorf("%s differs from its committed copy at HEAD", name)
		}
		checked++
	}
	if checked == 0 {
		t.Skip("no preserved file is tracked by git here")
	}
}

// TestChecklistArtifact is the integration check for skills.checklists.json.
// It runs only when the file is present; then it must extend the embedded
// skills.enriched.json row for row (checked here independently of
// ParseChecklists) with three distinct mini-tasks per skill.
func TestChecklistArtifact(t *testing.T) {
	_, statErr := os.Stat(learning.ChecklistFile)
	data, ok := learnpath.ChecklistsJSON()
	if statErr == nil && !ok {
		t.Fatalf("%s is on disk but not embedded; check the go:embed pattern", learning.ChecklistFile)
	}
	if !ok {
		t.Skipf("%s NOT PRESENT: milestones show no checklist; add the validated artifact and rerun", learning.ChecklistFile)
	}
	disk, err := os.ReadFile(learning.ChecklistFile)
	if err != nil || !bytes.Equal(disk, data) {
		t.Fatalf("checklist disk and embedded bytes differ: %v", err)
	}
	en, ok := learnpath.EnrichedJSON()
	if !ok {
		t.Fatalf("%s needs %s beside it", learning.ChecklistFile, learning.EnrichedFile)
	}
	cat, err := learning.ParseChecklists(learnpath.SkillsJSON, en, data)
	if err != nil {
		t.Fatal(err)
	}
	g, err := skills.Parse(bytes.NewReader(learnpath.SkillsJSON))
	if err != nil {
		t.Fatal(err)
	}
	if g.Len() != 100 || cat.Checklists() != 100 {
		t.Fatalf("%d checklists for %d skills", cat.Checklists(), g.Len())
	}
	var prior, rows []map[string]any
	if err := json.Unmarshal(en, &prior); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &rows); err != nil {
		t.Fatal(err)
	}
	texts := map[string]bool{}
	for i, row := range rows {
		ex := row["exercise"].(map[string]any)
		tasks := ex["mini_tasks"].([]any)
		delete(ex, "mini_tasks")
		if !reflect.DeepEqual(row, prior[i]) {
			t.Errorf("row %d (%v) differs from %s beyond mini_tasks", i, row["name"], learning.EnrichedFile)
		}
		for j, raw := range tasks {
			task := raw.(map[string]any)
			if task["id"] != learning.MiniTaskIDs[j] || len(task) != 2 {
				t.Errorf("%v mini-task %d: %v", row["name"], j, task)
			}
			texts[strings.ToLower(task["text"].(string))] = true
		}
	}
	if len(texts) != 300 {
		t.Errorf("%d distinct mini-task texts, want %d", len(texts), 3*g.Len())
	}
}

// TestEnrichedCatalog is the integration check for the offline catalog. It
// runs only when skills.enriched.json is present; then the artifact must
// match skills.json node for node (IDs, names, parents, order) and give
// every one of the graph's skills its own exercise.
func TestEnrichedCatalog(t *testing.T) {
	_, statErr := os.Stat(learning.EnrichedFile)
	data, ok := learnpath.EnrichedJSON()
	if statErr == nil && !ok {
		t.Fatalf("%s is on disk but not embedded; check the go:embed pattern", learning.EnrichedFile)
	}
	if !ok {
		t.Skipf("%s NOT PRESENT: the app falls back to the %d-exercise starter set; add the artifact and rerun", learning.EnrichedFile, learning.StarterCatalog().Len())
	}
	cat, err := learning.ParseEnriched(learnpath.SkillsJSON, data)
	if err != nil {
		t.Fatal(err)
	}
	g, err := skills.Parse(bytes.NewReader(learnpath.SkillsJSON))
	if err != nil {
		t.Fatal(err)
	}
	if cat.Len() != g.Len() || cat.Source() != learning.SourceEnriched {
		t.Fatalf("catalog has %d exercises from %q, graph has %d skills", cat.Len(), cat.Source(), g.Len())
	}
	for _, s := range g.All() {
		e := cat.For(s.ID, s.Name, learning.Beginner)
		if !cat.Has(s.ID) || e.Generic || e.Outcome == "" || e.Task == "" || e.PassCheck == "" {
			t.Errorf("%s (%d): no complete catalog exercise", s.Name, s.ID)
		}
	}
	// Provenance, independently of ParseEnriched: same nodes, same order.
	var official, enriched []map[string]any
	if err := json.Unmarshal(learnpath.SkillsJSON, &official); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &enriched); err != nil {
		t.Fatal(err)
	}
	for i := range official {
		for _, k := range []string{"id", "name", "parent_id"} {
			if official[i][k] != enriched[i][k] {
				t.Errorf("entry %d %s: %v, skills.json has %v", i, k, enriched[i][k], official[i][k])
			}
		}
	}
}
