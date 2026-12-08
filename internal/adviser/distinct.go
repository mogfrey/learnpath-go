package adviser

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

// SameExerciseError reports a draft that is practically the exercise the
// learner already has. Its message is built only from the app's own text
// (the built-in or accepted exercise), never from the model's answer, so it
// is safe to log and show.
type SameExerciseError struct {
	// Reason is "same task" or "same deliverable: <identifier>".
	Reason string
}

func (e *SameExerciseError) Error() string {
	return "the generator returned practically the same exercise you already have (" + e.Reason +
		"), so it was not offered. Your exercise is unchanged"
}

// Thresholds for "very near" task text. Dice similarity over content words
// must reach nearDice, and both tasks need at least nearMinWords content
// words: short tasks share words by chance, so only exact matches count.
const (
	nearDice     = 0.8
	nearMinWords = 5
)

// checkDistinct rejects a draft that repeats one of the exercises in
// against. It is conservative on purpose: drafts on the same topic pass.
// Only these count as the same exercise:
//   - the normalized task is identical, or its content words are very near
//     (Dice >= 0.8);
//   - the draft names an output file of the other exercise (summary.csv; see
//     outputFiles), ignoring conventional file names and technology names.
//
// ignore holds skill names (Node.js) that look like files but are not.
func checkDistinct(draft ExerciseText, against []ExerciseText, ignore []string) error {
	draftWords := contentWords(draft.Task)
	draftFiles := deliverables(draft.Task+" "+draft.PassCheck+" "+draft.Deliverable, ignore)
	for _, old := range against {
		if strings.TrimSpace(old.Task) == "" {
			continue
		}
		if normalize(draft.Task) == normalize(old.Task) {
			return &SameExerciseError{Reason: "same task"}
		}
		oldWords := contentWords(old.Task)
		if len(draftWords) >= nearMinWords && len(oldWords) >= nearMinWords && dice(draftWords, oldWords) >= nearDice {
			return &SameExerciseError{Reason: "nearly the same task"}
		}
		for _, f := range outputFiles(old, ignore) {
			if slices.Contains(draftFiles, f) {
				return &SameExerciseError{Reason: "same deliverable: " + f}
			}
		}
	}
	return nil
}

// Difference describes, from the two texts alone, what the draft produces
// compared with the exercise it would replace. It only ever names file
// names copied from the texts, never the model's own description, and
// returns "" unless both sides are known: the draft's deliverable is a file
// name its task or pass check mentions (CleanExercise drops it otherwise),
// and the current exercise has exactly one output file.
func Difference(draft, old ExerciseText, ignore []string) string {
	if draft.Deliverable == "" {
		return ""
	}
	made := deliverables(draft.Deliverable, ignore)
	was := outputFiles(old, ignore)
	if len(made) != 1 || len(was) != 1 {
		return ""
	}
	return fmt.Sprintf("Produces %s instead of %s.", made[0], was[0])
}

// normalize lowercases s and keeps only letters and digits, one space apart.
func normalize(s string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), " ")
}

// stopWords are dropped before comparing tasks: they carry no meaning about
// what the learner does.
var stopWords = map[string]bool{
	"a": true, "an": true, "and": true, "the": true, "of": true, "to": true, "in": true, "on": true,
	"for": true, "with": true, "by": true, "it": true, "its": true, "is": true, "are": true, "be": true,
	"that": true, "this": true, "each": true, "your": true, "you": true, "from": true, "into": true,
	"as": true, "at": true, "or": true, "then": true, "so": true, "one": true, "use": true, "using": true,
	"min": true, "minutes": true,
}

// contentWords is the set of meaningful words in s, with a plural "s"
// trimmed so "rows" and "row" match.
func contentWords(s string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(normalize(s)) {
		if stopWords[w] || isNumber(w) {
			continue
		}
		if len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") {
			w = w[:len(w)-1]
		}
		out[w] = true
	}
	return out
}

func isNumber(w string) bool {
	return strings.IndexFunc(w, func(r rune) bool { return !unicode.IsDigit(r) }) < 0
}

// dice is 2|A∩B| / (|A|+|B|).
func dice(a, b map[string]bool) float64 {
	if len(a)+len(b) == 0 {
		return 0
	}
	n := 0
	for w := range a {
		if b[w] {
			n++
		}
	}
	return 2 * float64(n) / float64(len(a)+len(b))
}

// fileName matches an explicit file name with a common extension, such as
// summary.csv or test_parser.py.
var fileName = regexp.MustCompile(`(?i)\b[a-z0-9][a-z0-9_-]*\.(csv|tsv|json|jsonl|ya?ml|toml|txt|md|log|sql|db|xml|html|py|go|rs|js|ts|rb|java|kt|cs|sh|tf|ipynb|png|svg|pdf)\b`)

// conventional names appear in many unrelated exercises, so sharing one
// says nothing about the deliverable.
var conventional = map[string]bool{
	"main.go": true, "go.mod": true, "go.sum": true, "main.py": true, "app.py": true, "setup.py": true,
	"pyproject.toml": true, "requirements.txt": true, "__init__.py": true, "index.html": true,
	"index.js": true, "index.ts": true, "app.js": true, "app.ts": true, "server.js": true, "server.ts": true,
	"package.json": true, "tsconfig.json": true, "readme.md": true, "cargo.toml": true, "main.rs": true,
	"lib.rs": true, "docker-compose.yml": true, "docker-compose.yaml": true, "compose.yml": true,
	"compose.yaml": true, "appsettings.json": true, "claude.md": true,
	// Technology names written like files.
	"node.js": true, "next.js": true, "nest.js": true, "vue.js": true, "nuxt.js": true, "express.js": true,
	"react.js": true, "d3.js": true, "chart.js": true, "three.js": true, "asp.net": true,
}

// outputFiles names the files an existing exercise produces: its declared
// deliverable when that is a file name (an accepted draft), otherwise every
// distinctive file its task and pass check name. The offline catalog names
// outputs, not inputs, so a shared input file of an accepted draft (it reads
// budgets.json) does not count against a new one.
func outputFiles(t ExerciseText, ignore []string) []string {
	if f := deliverables(t.Deliverable, ignore); len(f) > 0 {
		return f
	}
	return deliverables(t.Task+" "+t.PassCheck, ignore)
}

// deliverables lists the distinctive file names in s, lowercased, in order
// of first mention. Conventional names and names in ignore are skipped.
func deliverables(s string, ignore []string) []string {
	var out []string
	for _, m := range fileName.FindAllString(s, -1) {
		f := strings.ToLower(m)
		if conventional[f] || slices.ContainsFunc(ignore, func(n string) bool { return strings.EqualFold(n, f) }) {
			continue
		}
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}
