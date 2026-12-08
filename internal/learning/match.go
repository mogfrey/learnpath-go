package learning

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"learnpath/internal/skills"
)

// Candidate is a skill found in a learner's goal description. It is only a
// proposal: nothing is saved until the learner confirms it.
type Candidate struct {
	SkillID int
	Name    string
	// Matched is the text that matched, as written (lower-cased).
	Matched string
	// Level is the suggested target level.
	Level Level
	// Known is true when the sentence describes the skill as something the
	// learner already has ("I use Docker daily"), so it is not pre-selected.
	Known bool
	// Common is true for skill names that are also everyday words
	// ("design"), so they are not pre-selected either.
	Common bool
	// Selected is the suggested default for the confirmation form.
	Selected bool
}

// MaxCandidates bounds the proposal list.
const MaxCandidates = 12

// aliases are extra spellings for skills in skills.json, lower-case. They are
// abbreviations and alternative names only; none adds a skill that is not
// in the graph. The bare word "go" is handled by goHits, because it is
// usually the verb.
var aliases = map[int][]string{
	88:   {"k8s"},
	14:   {"postgres"},
	1183: {"github action", "gh actions"},
	52:   {"go lang", "go language"},
	377:  {"restful", "restful api", "rest service", "rest endpoint"},
	7:    {"js"},
	33:   {"nodejs", "node js"},
	9:    {"react", "reactjs"},
	10:   {"vue", "vuejs"},
	113:  {"nextjs"},
	49:   {"expressjs"},
	163:  {"nestjs"},
	104:  {"dotnet"},
	156:  {"dotnet core"},
	91:   {"csharp", "c sharp"},
	90:   {"cpp"},
	17:   {"amazon web services"},
	96:   {"s3"},
	133:  {"gcp", "google cloud platform"},
	103:  {"microsoft azure"},
	12:   {"mongo"},
	68:   {"sql server"},
	385:  {"ml"},
	1336: {"artificial intelligence"},
	130:  {"power bi", "powerbi"},
	238:  {"rabbit mq"},
	1226: {"copilot"},
	558:  {"openai"},
	1319: {"retrieval augmented generation", "retrieval-augmented generation"},
	1203: {"json web token"},
	129:  {"tailwindcss", "tailwind css"},
	414:  {"test automation", "automated testing"},
	71:   {"microservice"},
	1574: {"ai engineer"},
	179:  {"data engineer"},
	315:  {"data analyst"},
	97:   {"shell script", "shell scripting"},
}

// commonWords are skill names that are also everyday words. They are still
// proposed, but not pre-selected.
var commonWords = map[int]bool{78: true, 388: true} // Design, Mobile

// Cues that decide whether a skill is described as known or wanted. The cue
// nearest before the skill in the same sentence wins; with no cue the skill
// is treated as a target.
var (
	knownCues = []string{"i know", "we know", "already", "familiar with", "experience with",
		"experience in", "experienced with", "experienced in", "comfortable with", "i use", "i've used",
		"i have used", "i work with", "i work in", "coming from", "background in", "proficient in",
		"fluent in", "good at", "i am a", "i'm a"}
	goalCues = []string{"learn", "learning", "want", "would like", "like to", "need", "goal", "become",
		"get into", "move to", "move into", "switch to", "transition", "master", "pick up", "improve",
		"deeper", "deploy", "plan to", "aim", "try", "start", "looking to", "hoping to", "interested in"}
	beginnerCues = []string{"basic", "basics", "beginner", "intro", "introduction", "get started",
		"getting started", "fundamentals"}
	advancedCues = []string{"advanced", "expert", "master", "in depth", "in-depth", "deep dive", "senior"}
)

// Words next to "go" that make it the language rather than the verb.
var (
	goBefore = []string{"learn", "in", "with", "write", "writing", "using", "use", "know", "about"}
	goAfter  = []string{"developer", "developers", "engineer", "backend", "service", "services", "api",
		"apis", "rest", "code", "programming", "programmer", "module", "modules", "project", "projects",
		"cli", "tool", "tools", "microservice", "microservices", "web", "server", "app", "apps"}
)

// goHits returns spans of the word "go" used as the language: next to a
// word from goBefore/goAfter, or written "Go" with a capital letter in the
// middle of a sentence. The span is the word "go" alone, so "Go REST API"
// also matches REST API.
func goHits(text, lower string) [][2]int {
	var out [][2]int
	for _, at := range findWord(lower, "go") {
		if at[1]-at[0] != 2 { // "gos" is not the language
			continue
		}
		prev, next := wordBefore(lower, at[0]), wordAfter(lower, at[1])
		capital := len(text) == len(lower) && text[at[0]:at[1]] == "Go" &&
			strings.TrimSpace(lower[sentenceStart(lower, at[0]):at[0]]) != ""
		if capital || slices.Contains(goBefore, prev) || slices.Contains(goAfter, next) {
			out = append(out, at)
		}
	}
	return out
}

// wordBefore returns the letters-only word that ends before offset i,
// skipping spaces.
func wordBefore(s string, i int) string {
	end := i
	for end > 0 && s[end-1] == ' ' {
		end--
	}
	start := end
	for start > 0 && s[start-1] >= 'a' && s[start-1] <= 'z' {
		start--
	}
	return s[start:end]
}

// wordAfter returns the letters-only word that starts after offset i,
// skipping spaces.
func wordAfter(s string, i int) string {
	for i < len(s) && s[i] == ' ' {
		i++
	}
	end := i
	for end < len(s) && s[end] >= 'a' && s[end] <= 'z' {
		end++
	}
	return s[i:end]
}

// AliasesValid reports alias entries that do not resolve to a graph skill or
// that collide with another skill's name; tests use it.
func AliasesValid(g *skills.Graph) []string {
	var bad []string
	all := map[int][]string{}
	for _, m := range []map[int][]string{aliases, knownAliases} {
		for id, list := range m {
			all[id] = append(all[id], list...)
		}
	}
	for id, list := range all {
		if _, ok := g.Skill(id); !ok {
			bad = append(bad, g.Name(id))
			continue
		}
		for _, a := range list {
			if s, ok := g.Lookup(a); ok && s.ID != id {
				bad = append(bad, a)
			}
		}
	}
	return bad
}

// Propose finds skills from the graph named in text. Matching is
// deterministic: case-insensitive, whole words only (a trailing plural "s"
// is allowed), longest match first so "Azure DevOps" is not also "Azure"
// and "DevOps". Skills described as already known, and skill names that
// are everyday words, are proposed but not pre-selected. It never invents a
// skill: no match returns no candidates.
func Propose(g *skills.Graph, text string) (string, []Candidate, error) {
	text, err := CleanGoalText(text)
	if err != nil {
		return "", nil, err
	}
	lower := strings.ToLower(text)
	kept := skillHits(g, text, lower, nil)

	var out []Candidate
	index := map[int]int{}
	for _, h := range kept {
		sentence := sentenceBefore(lower, h.start)
		known := lastCue(sentence, knownCues) > lastCue(sentence, goalCues)
		if i, ok := index[h.id]; ok {
			// Mentioned again: any mention as a target makes it a target.
			out[i].Known = out[i].Known && known
			continue
		}
		if len(out) == MaxCandidates {
			continue
		}
		index[h.id] = len(out)
		out = append(out, Candidate{
			SkillID: h.id,
			Name:    g.Name(h.id),
			Matched: lower[h.start:h.end],
			Level:   levelHint(sentenceAround(lower, h.start)),
			Known:   known,
			Common:  commonWords[h.id],
		})
	}
	selected := 0
	for i := range out {
		c := &out[i]
		if !c.Known && !c.Common && selected < MaxCustomTargets {
			c.Selected = true
			selected++
		}
	}
	return text, out, nil
}

// hit is one skill named in a text, at lower[start:end].
type hit struct{ start, end, id int }

// skillHits finds the graph skills named in text (lower is its lower-case
// form): names, aliases, any extra aliases, and "go" as the language.
// Overlaps keep the longest match, so "Azure DevOps" is not also "Azure".
// Hits are returned in text order.
func skillHits(g *skills.Graph, text, lower string, extra map[int][]string) []hit {
	var hits []hit
	for _, s := range g.All() {
		phrases := append([]string{strings.ToLower(s.Name)}, aliases[s.ID]...)
		phrases = append(phrases, extra[s.ID]...)
		for _, ph := range phrases {
			for _, at := range findWord(lower, ph) {
				hits = append(hits, hit{at[0], at[1], s.ID})
			}
		}
	}
	if _, ok := g.Skill(skillGolang); ok {
		for _, at := range goHits(text, lower) {
			hits = append(hits, hit{at[0], at[1], skillGolang})
		}
	}
	// Longest first, then leftmost; keep hits that do not overlap a kept one.
	slices.SortFunc(hits, func(a, b hit) int {
		if d := (b.end - b.start) - (a.end - a.start); d != 0 {
			return d
		}
		return a.start - b.start
	})
	var kept []hit
	for _, h := range hits {
		if !slices.ContainsFunc(kept, func(k hit) bool { return h.start < k.end && k.start < h.end }) {
			kept = append(kept, h)
		}
	}
	slices.SortFunc(kept, func(a, b hit) int { return a.start - b.start })
	return kept
}

// findWord returns the [start, end) offsets of every whole-word occurrence
// of phrase in s. Both are lower-case.
func findWord(s, phrase string) [][2]int {
	var out [][2]int
	for from := 0; from < len(s); {
		i := strings.Index(s[from:], phrase)
		if i < 0 {
			break
		}
		start := from + i
		end := start + len(phrase)
		from = start + 1
		if before, _ := utf8.DecodeLastRuneInString(s[:start]); start > 0 && isWordRune(before) {
			continue
		}
		if end < len(s) {
			after, size := utf8.DecodeRuneInString(s[end:])
			if after == 's' && isWordRune(lastRune(phrase)) {
				// Allow a plural: "REST APIs", "microservices".
				next, _ := utf8.DecodeRuneInString(s[end+size:])
				if end+size == len(s) || !isWordRune(next) {
					out = append(out, [2]int{start, end + size})
					continue
				}
			}
			if isWordRune(after) {
				continue
			}
		}
		out = append(out, [2]int{start, end})
	}
	return out
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

func lastRune(s string) rune {
	r, _ := utf8.DecodeLastRuneInString(s)
	return r
}

// sentenceStart returns the offset where the sentence containing pos
// starts. Sentences end at ! ? ; or a newline, or a "." followed by a space,
// so "Node.js" stays one word.
func sentenceStart(s string, pos int) int {
	for i := pos - 1; i >= 0; i-- {
		switch s[i] {
		case '!', '?', ';', '\n':
			return i + 1
		case '.':
			if i+1 < len(s) && s[i+1] == ' ' {
				return i + 1
			}
		}
	}
	return 0
}

func sentenceEnd(s string, pos int) int {
	for i := pos; i < len(s); i++ {
		switch s[i] {
		case '!', '?', ';', '\n':
			return i
		case '.':
			if i+1 == len(s) || s[i+1] == ' ' {
				return i
			}
		}
	}
	return len(s)
}

func sentenceBefore(s string, pos int) string { return s[sentenceStart(s, pos):pos] }

func sentenceAround(s string, pos int) string {
	return s[sentenceStart(s, pos):sentenceEnd(s, pos)]
}

// lastCue returns the end offset of the last whole-word cue in s, or -1.
func lastCue(s string, cues []string) int {
	best := -1
	for _, c := range cues {
		for _, at := range findWord(s, c) {
			best = max(best, at[1])
		}
	}
	return best
}

// levelHint suggests a target level from words in the sentence.
func levelHint(sentence string) Level {
	switch {
	case lastCue(sentence, advancedCues) >= 0:
		return Advanced
	case lastCue(sentence, beginnerCues) >= 0:
		return Beginner
	}
	return Intermediate
}
