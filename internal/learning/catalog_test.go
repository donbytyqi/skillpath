package learning

import (
	"errors"
	"os"
	"strings"
	"testing"
)

func TestNormalize(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{"Golang", "golang"},
		{"  Node.js ", "nodejs"},
		{"node JS", "nodejs"},
		{"REST API", "restapi"},
		{"C++", "c++"},
		{"C#", "c#"},
		{"C", "c"},
		{".NET Core", "netcore"},
		{"...", ""},
	}
	for _, tt := range tests {
		if got := Normalize(tt.in); got != tt.want {
			t.Errorf("Normalize(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestParseTaxonomy(t *testing.T) {
	const doc = `[
		{"id": 225, "name": "Jira", "parent_id": 60},
		{"id": 60, "name": "Project Management", "parent_id": null}
	]`
	skills, err := ParseTaxonomy(strings.NewReader(doc))
	if err != nil {
		t.Fatalf("ParseTaxonomy: %v", err)
	}
	want := []Skill{
		{ID: 225, Name: "Jira", ParentID: 60, Origin: OriginTaxonomy},
		{ID: 60, Name: "Project Management", Origin: OriginTaxonomy},
	}
	if len(skills) != len(want) {
		t.Fatalf("got %d skills, want %d", len(skills), len(want))
	}
	for i := range want {
		if skills[i] != want[i] {
			t.Errorf("skill %d = %+v, want %+v", i, skills[i], want[i])
		}
	}
}

func TestParseTaxonomyRejectsUnknownFields(t *testing.T) {
	const doc = `[{"id": 1, "name": "PHP", "parent_id": null, "level": 3}]`
	if _, err := ParseTaxonomy(strings.NewReader(doc)); err == nil {
		t.Fatal("ParseTaxonomy accepted an unknown field")
	}
}

func TestNewCatalogRejects(t *testing.T) {
	tests := []struct {
		name   string
		skills []Skill
	}{
		{"zero id", []Skill{{ID: 0, Name: "Go"}}},
		{"duplicate id", []Skill{{ID: 1, Name: "Go"}, {ID: 1, Name: "Rust"}}},
		{"empty name", []Skill{{ID: 1, Name: " . "}}},
		{"same name after normalizing", []Skill{{ID: 1, Name: "Node.js"}, {ID: 2, Name: "node js"}}},
		{"unknown parent", []Skill{{ID: 1, Name: "Go", ParentID: 9}}},
		{"self parent", []Skill{{ID: 1, Name: "Go", ParentID: 1}}},
		{"cycle", []Skill{{ID: 1, Name: "A", ParentID: 2}, {ID: 2, Name: "B", ParentID: 1}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := NewCatalog(tt.skills)
			if !errors.Is(err, ErrInvalidCatalog) {
				t.Errorf("NewCatalog error = %v, want ErrInvalidCatalog", err)
			}
		})
	}
}

func TestCatalogLookup(t *testing.T) {
	c, err := NewCatalog([]Skill{
		{ID: 52, Name: "Golang", Origin: OriginTaxonomy},
		{ID: 100000, Name: "Swift", Origin: OriginUser},
	})
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}
	tests := []struct {
		name   string
		wantID int64
		found  bool
	}{
		{"golang", 52, true},
		{" SWIFT ", 100000, true},
		{"Go", 0, false},
	}
	for _, tt := range tests {
		got, ok := c.Lookup(tt.name)
		if ok != tt.found || got.ID != tt.wantID {
			t.Errorf("Lookup(%q) = %d, %v; want %d, %v", tt.name, got.ID, ok, tt.wantID, tt.found)
		}
	}
	if _, ok := c.Skill(52); !ok {
		t.Error("Skill(52) not found")
	}
	if _, ok := c.Skill(7); ok {
		t.Error("Skill(7) found in a catalog that does not hold it")
	}
}

func TestShippedTaxonomyIsValid(t *testing.T) {
	f, err := os.Open("../../skills.json")
	if err != nil {
		t.Fatalf("opening taxonomy: %v", err)
	}
	defer f.Close()

	skills, err := ParseTaxonomy(f)
	if err != nil {
		t.Fatalf("ParseTaxonomy: %v", err)
	}
	c, err := NewCatalog(skills)
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}
	if got := len(c.Skills()); got != 100 {
		t.Errorf("taxonomy holds %d skills, want 100", got)
	}
	if s, ok := c.Lookup("golang"); !ok || s.ID != 52 {
		t.Errorf("Lookup(golang) = %+v, %v", s, ok)
	}
}
