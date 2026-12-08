package learning

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// ErrInvalidCatalog reports a set of skills that cannot form a catalog.
var ErrInvalidCatalog = errors.New("invalid catalog")

// Catalog is the set of known skills: the taxonomy plus skills added later.
type Catalog struct {
	skills []Skill
	byID   map[int64]int
	byName map[string]int
}

// ParseTaxonomy decodes the skill graph file. Every skill it returns has
// OriginTaxonomy. Parents may appear after their children.
func ParseTaxonomy(r io.Reader) ([]Skill, error) {
	var entries []struct {
		ID       int64  `json:"id"`
		Name     string `json:"name"`
		ParentID *int64 `json:"parent_id"`
	}
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&entries); err != nil {
		return nil, fmt.Errorf("decoding taxonomy: %w", err)
	}
	skills := make([]Skill, 0, len(entries))
	for _, e := range entries {
		s := Skill{ID: e.ID, Name: strings.TrimSpace(e.Name), Origin: OriginTaxonomy}
		if e.ParentID != nil {
			s.ParentID = *e.ParentID
		}
		skills = append(skills, s)
	}
	return skills, nil
}

// NewCatalog builds a catalog, keeping the given order. It rejects
// non-positive or duplicate IDs, empty names, names that normalize to the same
// form, parents that do not exist and parent cycles.
func NewCatalog(skills []Skill) (*Catalog, error) {
	c := &Catalog{
		skills: make([]Skill, len(skills)),
		byID:   make(map[int64]int, len(skills)),
		byName: make(map[string]int, len(skills)),
	}
	copy(c.skills, skills)

	for i, s := range c.skills {
		if s.ID <= 0 {
			return nil, fmt.Errorf("%w: skill %q has id %d", ErrInvalidCatalog, s.Name, s.ID)
		}
		if _, dup := c.byID[s.ID]; dup {
			return nil, fmt.Errorf("%w: duplicate id %d", ErrInvalidCatalog, s.ID)
		}
		key := Normalize(s.Name)
		if key == "" {
			return nil, fmt.Errorf("%w: skill %d has no usable name", ErrInvalidCatalog, s.ID)
		}
		if j, dup := c.byName[key]; dup {
			return nil, fmt.Errorf("%w: %q and %q are the same name", ErrInvalidCatalog, c.skills[j].Name, s.Name)
		}
		c.byID[s.ID] = i
		c.byName[key] = i
	}

	for _, s := range c.skills {
		if s.ParentID == 0 {
			continue
		}
		if _, ok := c.byID[s.ParentID]; !ok {
			return nil, fmt.Errorf("%w: skill %q has unknown parent %d", ErrInvalidCatalog, s.Name, s.ParentID)
		}
	}
	for _, s := range c.skills {
		steps := 0
		for at := s; at.ParentID != 0; at = c.skills[c.byID[at.ParentID]] {
			if steps++; steps > len(c.skills) {
				return nil, fmt.Errorf("%w: skill %q is in a parent cycle", ErrInvalidCatalog, s.Name)
			}
		}
	}
	return c, nil
}

// Skills returns every skill in catalog order.
func (c *Catalog) Skills() []Skill {
	out := make([]Skill, len(c.skills))
	copy(out, c.skills)
	return out
}

// Skill returns the skill with the given ID.
func (c *Catalog) Skill(id int64) (Skill, bool) {
	i, ok := c.byID[id]
	if !ok {
		return Skill{}, false
	}
	return c.skills[i], true
}

// Lookup returns the skill whose name matches after normalization.
func (c *Catalog) Lookup(name string) (Skill, bool) {
	i, ok := c.byName[Normalize(name)]
	if !ok {
		return Skill{}, false
	}
	return c.skills[i], true
}
