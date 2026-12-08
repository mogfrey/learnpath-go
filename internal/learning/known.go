package learning

import (
	"slices"
	"strings"
	"unicode/utf8"

	"learnpath/internal/skills"
)

// MaxAboutLen bounds the "What do you already know?" description.
const MaxAboutLen = 300

// maxEvidence bounds the quoted evidence shown next to a suggestion.
const maxEvidence = 60

// Basis says how a suggestion's level was found.
type Basis int

// Bases, from most to least certain.
const (
	// LevelStated: the learner's words give a level ("daily", "a bit").
	LevelStated Basis = iota + 1
	// LevelNotStated: the learner says they use or know the skill, but not
	// how well ("I know Docker"). The level is a conservative guess.
	LevelNotStated
	// MentionOnly: the skill is named with no sign that it is known.
	MentionOnly
	// Unsure: the learner hedged ("I think", "maybe").
	Unsure
)

// Suggestion is a skill the learner's own description says they know. It
// is only a proposal: nothing is saved until the learner confirms it.
type Suggestion struct {
	SkillID int
	Name    string
	// Level is the suggested level; Beginner unless the words state one.
	Level Level
	Basis Basis
	// Evidence is the part of the description the suggestion came from.
	Evidence string
	// Relevant is true when the current goal needs the skill. It only
	// orders and pre-ticks suggestions; it is never evidence of knowing.
	Relevant bool
	// Common marks skill names that are also everyday words ("design").
	Common bool
}

// Preselect reports whether the suggestion should start ticked: the goal
// needs it and the learner plainly said they know it.
func (s Suggestion) Preselect() bool {
	return s.Relevant && !s.Common && (s.Basis == LevelStated || s.Basis == LevelNotStated)
}

// knownAliases are tool names that show a learner knows a skill. They only
// apply to describing what you know, so goal matching is unchanged.
var knownAliases = map[int][]string{88: {"kubectl", "minikube"}}

type cueKind int

const (
	cueNone   cueKind = iota + 1 // negation, or something still to learn
	cueUnsure                    // a hedge
	cueLevel                     // words that give a level
	cueClaim                     // says the skill is used, not how well
)

type cue struct {
	phrase string
	kind   cueKind
	level  Level
}

// knownCues decide each mention's meaning. Overlapping cues keep the
// longest, so "not sure" is a hedge, not a negation.
var knownWordCues = func() []cue {
	var out []cue
	add := func(kind cueKind, level Level, phrases ...string) {
		for _, p := range phrases {
			out = append(out, cue{p, kind, level})
		}
	}
	add(cueNone, None, "never", "not", "no", "haven't", "havent", "have not", "hasn't", "don't", "dont",
		"do not", "didn't", "did not", "doesn't", "can't", "cannot", "without", "zero", "no experience",
		"to learn", "want to", "wanna", "would like", "i'd like", "like to", "hope to", "hoping to",
		"plan to", "planning to", "going to", "interested in", "curious about", "yet to")
	add(cueUnsure, None, "maybe", "not sure", "unsure", "i think", "i guess", "kind of", "kinda",
		"sort of", "probably", "might", "possibly", "not certain")
	add(cueLevel, Beginner, "a bit", "a little", "basic", "basics", "beginner", "tried", "dabbled",
		"learning", "new to", "tutorial", "once", "some", "started", "rusty", "played with")
	add(cueLevel, Intermediate, "comfortable", "regularly", "often", "intermediate", "familiar",
		"solid", "decent", "good", "working knowledge")
	add(cueLevel, Advanced, "daily", "every day", "everyday", "years", "production", "prod",
		"confident", "expert", "advanced", "fluent", "extensively", "professionally", "well", "deep")
	add(cueClaim, None, "know", "use", "used", "using", "uses", "work with", "worked with",
		"working with", "write", "wrote", "written", "writing", "built", "build", "run", "ran",
		"running", "deploy", "deployed", "experience", "maintain", "maintained", "manage", "managed")
	return out
}()

// clauseWords end one clause and start the next.
var clauseWords = []string{"but", "however", "though", "although", "whereas", "except"}

// CleanAboutText validates a description of what the learner knows, like
// CleanGoalText, with curly apostrophes made straight.
func CleanAboutText(s string) (string, error) {
	s = strings.NewReplacer("’", "'", "‘", "'").Replace(s)
	s, err := CleanGoalText(s)
	if err != nil || utf8.RuneCountInString(s) > MaxAboutLen {
		return "", invalid("describe what you know in 1-%d characters", MaxAboutLen)
	}
	return s, nil
}

// SuggestKnown reads which catalog skills a learner says they already know,
// and how well. Only the learner's own words count: goal lists the current
// goal's skills in learning order, and only decides relevance and order.
// Each clause is read on its own; a mention with a negation or "want to"
// before it, or a negation as its nearest cue, is not suggested. Without
// stated level words the level is Beginner, for the learner to check. It
// returns the cleaned text; no match gives no suggestions.
func SuggestKnown(g *skills.Graph, text string, goal []int) (string, []Suggestion, error) {
	text, err := CleanAboutText(text)
	if err != nil {
		return "", nil, err
	}
	lower := strings.ToLower(text)
	show := text
	if len(show) != len(lower) {
		show = lower // offsets only line up in the lower-case text
	}
	found := map[int]Suggestion{}
	var order []int
	for _, h := range skillHits(g, text, lower, knownAliases) {
		if _, ok := found[h.id]; ok {
			continue // the first clear mention wins
		}
		cs, ce := clauseAround(lower, h.start)
		s, ok := readMention(lower[cs:ce], h.start-cs, h.end-cs)
		if !ok {
			continue
		}
		if se := sentenceEnd(lower, h.start); se < len(lower) && lower[se] == '?' {
			// A question is no claim; "Kubernetes? Not really." says no.
			answer := cuesIn(strings.TrimLeft(lower[se+1:], " \n"))
			if slices.ContainsFunc(answer, func(c cueHit) bool { return c.start == 0 && c.kind == cueNone }) {
				continue
			}
			s.Basis, s.Level = Unsure, Beginner
		}
		s.SkillID, s.Name, s.Common = h.id, g.Name(h.id), commonWords[h.id]
		s.Evidence = evidence(show[cs+s.from : cs+s.to])
		found[h.id] = s.Suggestion
		order = append(order, h.id)
	}

	var out []Suggestion
	for _, id := range goal {
		if s, ok := found[id]; ok {
			s.Relevant = true
			out = append(out, s)
			delete(found, id)
		}
	}
	for _, id := range order {
		if s, ok := found[id]; ok {
			out = append(out, s)
		}
	}
	if len(out) > MaxCandidates {
		out = out[:MaxCandidates]
	}
	return text, out, nil
}

// mention is a suggestion with the span of its evidence in the clause.
type mention struct {
	Suggestion
	from, to int
}

type cueHit struct {
	cue
	start, end int
}

// readMention reads one skill mention at clause[start:end]. ok is false
// when the clause says the skill is not known (yet).
func readMention(clause string, start, end int) (mention, bool) {
	cues := cuesIn(clause)
	m := mention{Suggestion: Suggestion{Level: Beginner, Basis: MentionOnly}, from: start, to: end}
	var nearest, claim *cueHit
	best := -1
	unsure := false
	for i := range cues {
		c := &cues[i]
		if c.start < end && start < c.end {
			continue // part of the skill name
		}
		switch c.kind {
		case cueNone:
			if c.end <= start {
				return m, false // "never used Docker", "want to learn Docker"
			}
		case cueUnsure:
			unsure = true
		case cueClaim:
			claim = c
			continue
		}
		// Distance in half-characters: a cue before the skill wins a tie.
		d := 2*(c.start-end) + 1
		if c.end <= start {
			d = 2 * (start - c.end)
		}
		if best < 0 || d < best {
			nearest, best = c, d
		}
	}
	span := nearest
	switch {
	case nearest != nil && nearest.kind == cueNone:
		return m, false // "Docker? not really"
	case unsure:
		m.Basis = Unsure
	case nearest != nil:
		m.Basis, m.Level = LevelStated, nearest.level
	case claim != nil:
		m.Basis, span = LevelNotStated, claim
	}
	if span != nil {
		m.from, m.to = min(m.from, span.start), max(m.to, span.end)
	}
	return m, true
}

// cuesIn finds the cue words in a clause; overlaps keep the longest cue.
func cuesIn(clause string) []cueHit {
	var all []cueHit
	for _, c := range knownWordCues {
		for _, at := range findWord(clause, c.phrase) {
			if c.phrase == "well" && wordBefore(clause, at[0]) == "as" {
				continue // "as well" is not a level
			}
			all = append(all, cueHit{c, at[0], at[1]})
		}
	}
	slices.SortFunc(all, func(a, b cueHit) int {
		if d := (b.end - b.start) - (a.end - a.start); d != 0 {
			return d
		}
		return a.start - b.start
	})
	var kept []cueHit
	for _, h := range all {
		if !slices.ContainsFunc(kept, func(k cueHit) bool { return h.start < k.end && k.start < h.end }) {
			kept = append(kept, h)
		}
	}
	return kept
}

// clauseAround returns the clause containing pos: a sentence part ended by
// punctuation, "but"-like words, or "and" starting a new "I ..." clause.
func clauseAround(s string, pos int) (start, end int) {
	start, end = sentenceStart(s, pos), sentenceEnd(s, pos)
	for i := pos - 1; i >= start; i-- {
		if s[i] == ',' || s[i] == ':' {
			start = i + 1
			break
		}
	}
	for i := pos; i < end; i++ {
		if s[i] == ',' || s[i] == ':' {
			end = i
			break
		}
	}
	for _, w := range append(clauseWords, "and") {
		for _, at := range findWord(s[start:end], w) {
			a, b := start+at[0], start+at[1]
			if w == "and" && !startsClause(wordAfter(s, b)) {
				continue
			}
			if b <= pos && a >= start {
				start = b
			} else if a >= pos && a < end {
				end = a
			}
		}
	}
	return start, end
}

// startsClause reports whether the word after "and" begins a new clause
// about the learner ("and I", "and we").
func startsClause(word string) bool { return word == "i" || word == "we" }

// evidence tidies a quoted span: single spaces, at most maxEvidence runes.
func evidence(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > maxEvidence {
		s = string(r[:maxEvidence-1]) + "…"
	}
	return s
}
