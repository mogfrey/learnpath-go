package web

import (
	"strings"
	"testing"
	"time"

	"learnpath/internal/learning"
)

// TestRecordMarkdownOrder lists milestones oldest first, ties by skill name,
// across goals, and never reorders the saved slice.
func TestRecordMarkdownOrder(t *testing.T) {
	day := func(d int) time.Time { return time.Date(2026, 12, d, 9, 0, 0, 0, time.UTC) }
	names := map[int]string{1: "Python", 2: "Docker", 3: "Git"}
	done := []learning.Completion{
		{SkillID: 1, Level: learning.Intermediate, Evidence: "third", GoalTitle: "Learn Python", At: day(7)},
		{SkillID: 1, Level: learning.Beginner, Evidence: "second", GoalTitle: "Learn Python", At: day(5)},
		{SkillID: 3, Level: learning.Beginner, Evidence: "tie-b", GoalID: "k8s-stack", At: day(3)},
		{SkillID: 2, Level: learning.Beginner, Evidence: "tie-a", GoalID: "k8s-stack", At: day(3)},
	}
	orig := append([]learning.Completion(nil), done...)
	ex := func(c learning.Completion) exerciseView {
		return exerciseView{Exercise: learning.Exercise{Task: "task " + names[c.SkillID], PassCheck: "check " + c.Evidence}}
	}
	md := string(recordMarkdown(done, "Learn Python", func(id int) string { return names[id] }, ex, false, day(8)))
	inOrder := []string{"1. **Docker**, beginner", "Exercise: task Docker", "Evidence check: check tie-a", "tie-a", "2. **Git**, beginner", "Goal: Run my containers on Kubernetes", "tie-b",
		"3. **Python**, beginner", "second", "4. **Python**, intermediate", "third"}
	at := 0
	for _, m := range inOrder {
		i := strings.Index(md[at:], m)
		if i < 0 {
			t.Fatalf("%q missing or out of order:\n%s", m, md)
		}
		at += i + len(m)
	}
	for i := range done {
		if done[i] != orig[i] {
			t.Fatal("recordMarkdown reordered the saved completions")
		}
	}
	if !strings.Contains(md, "## Finished milestones (4)") {
		t.Error("count missing")
	}
}

func TestMDEscape(t *testing.T) {
	for in, want := range map[string]string{
		"plain words":           "plain words",
		"https://example.com/a": "https://example.com/a",
		"C# and .NET":           "C# and .NET",
		"a\r\n\tb\x00c":         "a b c",
		"<b>x</b>":              `\<b\>x\</b\>`,
		"[t](u)":                `\[t\](u)`,
	} {
		if got := mdEscape(in); got != want {
			t.Errorf("mdEscape(%q) = %q, want %q", in, got, want)
		}
	}
}
