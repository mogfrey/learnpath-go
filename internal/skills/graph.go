// Package skills loads the skill graph and answers structural questions
// about it. The graph is a forest: every skill has at most one parent.
package skills

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
)

// Skill is one node of the skill graph, as stored in skills.json.
type Skill struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	ParentID *int   `json:"parent_id"`
}

// Graph is an immutable, validated skill graph.
type Graph struct {
	byID   map[int]Skill
	byName map[string]int
	sorted []Skill
}

// ErrUnknownSkill is returned when a skill ID or name is not in the graph.
var ErrUnknownSkill = errors.New("unknown skill")

// Parse reads skills.json-formatted data and validates it: IDs and names
// must be unique, parents must exist and there must be no cycles.
func Parse(r io.Reader) (*Graph, error) {
	var list []Skill
	if err := json.NewDecoder(r).Decode(&list); err != nil {
		return nil, fmt.Errorf("decode skill graph: %w", err)
	}
	g := &Graph{
		byID:   make(map[int]Skill, len(list)),
		byName: make(map[string]int, len(list)),
	}
	for _, s := range list {
		if _, dup := g.byID[s.ID]; dup {
			return nil, fmt.Errorf("duplicate skill id %d", s.ID)
		}
		key := strings.ToLower(s.Name)
		if _, dup := g.byName[key]; dup {
			return nil, fmt.Errorf("duplicate skill name %q", s.Name)
		}
		g.byID[s.ID] = s
		g.byName[key] = s.ID
	}
	for _, s := range list {
		if s.ParentID == nil {
			continue
		}
		if _, ok := g.byID[*s.ParentID]; !ok {
			return nil, fmt.Errorf("skill %q: parent %d: %w", s.Name, *s.ParentID, ErrUnknownSkill)
		}
	}
	for _, s := range list {
		if _, err := g.ancestors(s.ID); err != nil {
			return nil, err
		}
	}
	g.sorted = append([]Skill(nil), list...)
	sort.Slice(g.sorted, func(i, j int) bool {
		return strings.ToLower(g.sorted[i].Name) < strings.ToLower(g.sorted[j].Name)
	})
	return g, nil
}

// Skill returns the skill with the given ID.
func (g *Graph) Skill(id int) (Skill, bool) {
	s, ok := g.byID[id]
	return s, ok
}

// Name returns the skill name, or a placeholder for unknown IDs.
func (g *Graph) Name(id int) string {
	if s, ok := g.byID[id]; ok {
		return s.Name
	}
	return fmt.Sprintf("skill #%d", id)
}

// Lookup finds a skill by case-insensitive name.
func (g *Graph) Lookup(name string) (Skill, bool) {
	id, ok := g.byName[strings.ToLower(strings.TrimSpace(name))]
	if !ok {
		return Skill{}, false
	}
	return g.byID[id], true
}

// All returns every skill sorted by name. The slice must not be modified.
func (g *Graph) All() []Skill { return g.sorted }

// Len reports the number of skills in the graph.
func (g *Graph) Len() int { return len(g.byID) }

// Ancestors returns the chain of parents of id, root first, excluding id.
func (g *Graph) Ancestors(id int) []int {
	chain, _ := g.ancestors(id)
	return chain
}

func (g *Graph) ancestors(id int) ([]int, error) {
	s, ok := g.byID[id]
	if !ok {
		return nil, fmt.Errorf("skill %d: %w", id, ErrUnknownSkill)
	}
	var chain []int
	seen := map[int]bool{id: true}
	for s.ParentID != nil {
		p := *s.ParentID
		if seen[p] {
			return nil, fmt.Errorf("cycle in skill graph at %q", s.Name)
		}
		seen[p] = true
		chain = append(chain, p)
		s = g.byID[p]
	}
	// Reverse so the root comes first.
	for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
		chain[i], chain[j] = chain[j], chain[i]
	}
	return chain, nil
}
