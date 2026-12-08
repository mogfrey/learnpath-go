package learning

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Catalog is an immutable set of default exercises keyed by skill ID. The
// web server receives one at start-up and plans with it; nothing changes it
// afterwards.
type Catalog struct {
	byID   map[int]Exercise
	source string
	// checklists counts exercises with mini-tasks (ParseChecklists).
	checklists int
}

// Catalog sources, shown in logs and on the page.
const (
	SourceEnriched = "offline catalog"
	SourceStarter  = "hand-written starter set"
)

// EnrichedFile is the expected file name of the offline exercise catalog.
const EnrichedFile = "skills.enriched.json"

// Bounds on catalog exercise text. They are generous: the offline catalog
// holds expanded exercises, but a runaway field is a broken artifact.
const (
	MaxOutcomeChars   = 200
	MaxTaskChars      = 2000
	MaxPassCheckChars = 1000
)

// ErrBadCatalog wraps every problem found in the enriched artifact.
var ErrBadCatalog = errors.New(EnrichedFile + " is not a valid exercise catalog")

var starter = &Catalog{byID: exercises, source: SourceStarter}

// StarterCatalog is the 14 hand-written exercises for the preset goals. It is
// used when no offline catalog is embedded, and by unit tests.
func StarterCatalog() *Catalog { return starter }

// For returns the exercise for a skill. Skills the catalog does not cover
// (a graph extension or an unknown ID) get a generic but still checkable
// exercise, marked Generic; it is never presented as generated.
func (c *Catalog) For(id int, name string, lvl Level) Exercise {
	if c != nil {
		if e, ok := c.byID[id]; ok {
			e.MiniTasks = slices.Clone(e.MiniTasks) // the catalog stays immutable
			return e
		}
	}
	return genericExercise(name, lvl)
}

// Checklists is the number of exercises with mini-tasks.
func (c *Catalog) Checklists() int { return c.checklists }

// Has reports whether the catalog has its own exercise for a skill.
func (c *Catalog) Has(id int) bool {
	_, ok := c.byID[id]
	return ok
}

// Len is the number of skills with their own exercise.
func (c *Catalog) Len() int { return len(c.byID) }

// Source names where the exercises came from.
func (c *Catalog) Source() string { return c.source }

// enrichedNode is one entry of skills.enriched.json: the skills.json node
// unchanged, plus exactly one exercise.
type enrichedNode struct {
	ID       int               `json:"id"`
	Name     string            `json:"name"`
	ParentID *int              `json:"parent_id"`
	Exercise *enrichedExercise `json:"exercise"`
}

type enrichedExercise struct {
	Outcome   string `json:"outcome"`
	Task      string `json:"task"`
	PassCheck string `json:"pass_check"`
}

type graphNode struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	ParentID *int   `json:"parent_id"`
}

// ParseEnriched checks the enriched artifact against the official graph
// JSON and returns its catalog. The two files must list the same IDs,
// names and parents in the same order, and every node needs one exercise
// with a non-empty outcome, task and pass check within the length bounds.
// Unknown fields are rejected, so a different schema fails loudly.
func ParseEnriched(graphJSON, enrichedJSON []byte) (*Catalog, error) {
	var graph []graphNode
	if err := json.Unmarshal(graphJSON, &graph); err != nil {
		return nil, fmt.Errorf("decode skill graph: %w", err)
	}
	var nodes []enrichedNode
	if err := decodeStrict(enrichedJSON, &nodes); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrBadCatalog, err)
	}
	if len(nodes) != len(graph) {
		return nil, fmt.Errorf("%w: %d entries, skills.json has %d", ErrBadCatalog, len(nodes), len(graph))
	}
	byID := make(map[int]Exercise, len(nodes))
	for i, n := range nodes {
		g := graph[i]
		if n.ID != g.ID || n.Name != g.Name || !sameParent(n.ParentID, g.ParentID) {
			return nil, fmt.Errorf("%w: entry %d is %d %q, skills.json has %d %q with the same parent at that position",
				ErrBadCatalog, i, n.ID, n.Name, g.ID, g.Name)
		}
		if n.Exercise == nil {
			return nil, fmt.Errorf("%w: %q has no exercise", ErrBadCatalog, n.Name)
		}
		e := Exercise{
			Outcome:   strings.TrimSpace(n.Exercise.Outcome),
			Task:      strings.TrimSpace(n.Exercise.Task),
			PassCheck: strings.TrimSpace(n.Exercise.PassCheck),
		}
		for _, f := range []struct {
			name, text string
			max        int
		}{{"outcome", e.Outcome, MaxOutcomeChars}, {"task", e.Task, MaxTaskChars}, {"pass_check", e.PassCheck, MaxPassCheckChars}} {
			if err := checkText(f.text, f.max); err != nil {
				return nil, fmt.Errorf("%w: %q %s %v", ErrBadCatalog, n.Name, f.name, err)
			}
		}
		byID[n.ID] = e
	}
	return &Catalog{byID: byID, source: SourceEnriched}, nil
}

// LoadCatalog picks the catalog for the app: the enriched artifact when it
// is present (and it must then be valid), else the starter set. present is
// false only when the file was not embedded at all.
func LoadCatalog(graphJSON, enrichedJSON []byte, present bool) (*Catalog, error) {
	if !present {
		return StarterCatalog(), nil
	}
	return ParseEnriched(graphJSON, enrichedJSON)
}

func decodeStrict(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("trailing data after the JSON array")
	}
	return nil
}

func sameParent(a, b *int) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// checkText accepts non-empty valid UTF-8 of at most max runes, with no
// control characters other than newlines and tabs.
func checkText(s string, max int) error {
	switch {
	case s == "":
		return errors.New("is empty")
	case !utf8.ValidString(s):
		return errors.New("is not valid UTF-8")
	case utf8.RuneCountInString(s) > max:
		return fmt.Errorf("is longer than %d characters", max)
	}
	for _, r := range s {
		if unicode.IsControl(r) && r != '\n' && r != '\t' {
			return errors.New("contains a control character")
		}
	}
	return nil
}
