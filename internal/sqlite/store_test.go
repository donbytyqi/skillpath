package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"github.com/donbytyqi/skillpath/internal/learning"
)

const (
	golang int64 = 52
	docker int64 = 13
	jira   int64 = 225
)

var taxonomy = []learning.Skill{
	{ID: jira, Name: "Jira", ParentID: 60, Origin: learning.OriginTaxonomy},
	{ID: 60, Name: "Project Management", Origin: learning.OriginTaxonomy},
	{ID: golang, Name: "Golang", Origin: learning.OriginTaxonomy},
	{ID: docker, Name: "Docker", Origin: learning.OriginTaxonomy},
}

func openStore(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	if err := s.SeedTaxonomy(ctx, taxonomy); err != nil {
		t.Fatalf("SeedTaxonomy: %v", err)
	}
	return s
}

func newUser(t *testing.T, s *Store) learning.User {
	t.Helper()
	u, err := s.CreateUser(context.Background(), "Maya")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	return u
}

func skillIDs(reqs []learning.Requirement) []int64 {
	out := make([]int64, len(reqs))
	for i, r := range reqs {
		out[i] = r.SkillID
	}
	return out
}

func TestSeedTaxonomy(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)

	if err := s.SeedTaxonomy(ctx, taxonomy); err != nil {
		t.Fatalf("seeding twice: %v", err)
	}
	c, err := s.Catalog(ctx)
	if err != nil {
		t.Fatalf("Catalog: %v", err)
	}
	if got := len(c.Skills()); got != len(taxonomy) {
		t.Errorf("catalog holds %d skills, want %d", got, len(taxonomy))
	}
	if sk, _ := c.Skill(jira); sk.ParentID != 60 {
		t.Errorf("Jira parent = %d, want 60", sk.ParentID)
	}
}

func TestEnsureSkill(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)

	existing, err := s.EnsureSkill(ctx, " golang ", learning.OriginUser)
	if err != nil {
		t.Fatalf("EnsureSkill: %v", err)
	}
	if existing.ID != golang || existing.Origin != learning.OriginTaxonomy {
		t.Errorf("matching a taxonomy name gave %+v, want the taxonomy skill", existing)
	}

	swift, err := s.EnsureSkill(ctx, "Swift", learning.OriginUser)
	if err != nil {
		t.Fatalf("EnsureSkill: %v", err)
	}
	if swift.ID < firstCustomID {
		t.Errorf("custom skill id = %d, want at least %d", swift.ID, firstCustomID)
	}
	again, err := s.EnsureSkill(ctx, "SWIFT", learning.OriginAI)
	if err != nil {
		t.Fatalf("EnsureSkill: %v", err)
	}
	if again != swift {
		t.Errorf("second Swift = %+v, want the first one %+v", again, swift)
	}

	if _, err := s.EnsureSkill(ctx, " - ", learning.OriginUser); err == nil {
		t.Error("EnsureSkill accepted a name with no letters or digits")
	}
}

func TestProfile(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	u := newUser(t, s)

	if err := s.SetProfileSkill(ctx, u.ID, golang, learning.Novice, 1.5); err != nil {
		t.Fatalf("SetProfileSkill: %v", err)
	}
	if err := s.SetLevel(ctx, u.ID, golang, learning.Working); err != nil {
		t.Fatalf("SetLevel: %v", err)
	}
	if err := s.SetLevel(ctx, u.ID, docker, learning.Novice); err != nil {
		t.Fatalf("SetLevel on a skill not yet held: %v", err)
	}
	if err := s.SetLevel(ctx, u.ID, docker, learning.None); err == nil {
		t.Error("SetLevel accepted None")
	}

	profile, err := s.Profile(ctx, u.ID)
	if err != nil {
		t.Fatalf("Profile: %v", err)
	}
	if len(profile) != 2 {
		t.Fatalf("profile holds %d skills, want 2", len(profile))
	}
	gotGo := profile[1]
	if gotGo.Skill.ID != golang || gotGo.Level != learning.Working || gotGo.Years != 1.5 {
		t.Errorf("Golang = %+v, want Working with 1.5 years kept", gotGo)
	}

	if err := s.RemoveProfileSkill(ctx, u.ID, docker); err != nil {
		t.Fatalf("RemoveProfileSkill: %v", err)
	}
	if profile, _ = s.Profile(ctx, u.ID); len(profile) != 1 {
		t.Errorf("profile holds %d skills after removal, want 1", len(profile))
	}
}

func TestUserNotFound(t *testing.T) {
	s := openStore(t)
	if _, err := s.User(context.Background(), 99); !errors.Is(err, learning.ErrNotFound) {
		t.Errorf("User error = %v, want ErrNotFound", err)
	}
}

func TestDraftLifecycle(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	u := newUser(t, s)
	goal := learning.Goal{Kind: learning.GoalRole, Text: "Go backend developer"}

	if _, err := s.DraftPlan(ctx, u.ID); !errors.Is(err, learning.ErrNotFound) {
		t.Fatalf("DraftPlan before any draft: error = %v, want ErrNotFound", err)
	}
	if err := s.AcceptDraft(ctx, u.ID); !errors.Is(err, learning.ErrNotFound) {
		t.Fatalf("AcceptDraft without a draft: error = %v, want ErrNotFound", err)
	}

	suggestions := []learning.Suggestion{
		{SkillID: golang, Target: learning.Working, Reason: "core language", DoneWhen: "ship a service"},
		{NewSkill: "Go concurrency", Target: learning.Working},
		{SkillID: docker, Target: learning.Novice},
	}
	if err := s.SaveDraft(ctx, u.ID, goal, learning.SourceAI, suggestions, learning.OriginAI); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}

	draft, err := s.DraftPlan(ctx, u.ID)
	if err != nil {
		t.Fatalf("DraftPlan: %v", err)
	}
	if draft.Goal != goal || draft.Source != learning.SourceAI {
		t.Errorf("draft = %+v, want goal %+v from the AI", draft, goal)
	}
	if len(draft.Requirements) != 3 || draft.Requirements[0].DoneWhen != "ship a service" {
		t.Fatalf("draft requirements = %+v", draft.Requirements)
	}
	concurrency := draft.Requirements[1].SkillID
	c, _ := s.Catalog(ctx)
	if sk, ok := c.Skill(concurrency); !ok || sk.Origin != learning.OriginAI {
		t.Errorf("suggested skill = %+v, %v; want an AI-origin skill", sk, ok)
	}

	reordered := learning.Moved(draft.Requirements, docker, -2)
	if err := s.SetDraftRequirements(ctx, u.ID, reordered); err != nil {
		t.Fatalf("SetDraftRequirements: %v", err)
	}
	if _, err := s.ActivePlan(ctx, u.ID); !errors.Is(err, learning.ErrNotFound) {
		t.Errorf("a draft became active before it was accepted: %v", err)
	}

	if err := s.AcceptDraft(ctx, u.ID); err != nil {
		t.Fatalf("AcceptDraft: %v", err)
	}
	active, err := s.ActivePlan(ctx, u.ID)
	if err != nil {
		t.Fatalf("ActivePlan: %v", err)
	}
	if got, want := skillIDs(active.Requirements), []int64{docker, golang, concurrency}; !slices.Equal(got, want) {
		t.Errorf("active plan order = %v, want %v", got, want)
	}
	if _, err := s.DraftPlan(ctx, u.ID); !errors.Is(err, learning.ErrNotFound) {
		t.Errorf("draft still exists after accept: %v", err)
	}
}

func TestDiscardDraftLeavesActivePlan(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	u := newUser(t, s)

	first := []learning.Suggestion{{SkillID: golang, Target: learning.Working}}
	if err := s.SaveDraft(ctx, u.ID, learning.Goal{Kind: learning.GoalRole, Text: "first"}, learning.SourceManual, first, learning.OriginUser); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	if err := s.AcceptDraft(ctx, u.ID); err != nil {
		t.Fatalf("AcceptDraft: %v", err)
	}

	second := []learning.Suggestion{{NewSkill: "WebSockets", Target: learning.Novice}}
	if err := s.SaveDraft(ctx, u.ID, learning.Goal{Kind: learning.GoalProject, Text: "second"}, learning.SourceAI, second, learning.OriginAI); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	if err := s.DiscardDraft(ctx, u.ID); err != nil {
		t.Fatalf("DiscardDraft: %v", err)
	}

	active, err := s.ActivePlan(ctx, u.ID)
	if err != nil {
		t.Fatalf("ActivePlan: %v", err)
	}
	if active.Goal.Text != "first" || len(active.Requirements) != 1 {
		t.Errorf("active plan changed by a discarded draft: %+v", active)
	}
	c, _ := s.Catalog(ctx)
	if _, ok := c.Lookup("WebSockets"); ok {
		t.Error("an unused AI-suggested skill was left in the catalog")
	}
}

// A second proposal can name, by ID, a skill that the first proposal added
// and that only the draft being replaced still refers to.
func TestSaveDraftReplacesADraftWithSuggestedSkills(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	u := newUser(t, s)
	goal := learning.Goal{Kind: learning.GoalStack, Text: "Elixir"}

	first := []learning.Suggestion{
		{NewSkill: "Elixir", Target: learning.Working},
		{NewSkill: "Phoenix", Target: learning.Working},
	}
	if err := s.SaveDraft(ctx, u.ID, goal, learning.SourceAI, first, learning.OriginAI); err != nil {
		t.Fatalf("first SaveDraft: %v", err)
	}
	c, err := s.Catalog(ctx)
	if err != nil {
		t.Fatalf("Catalog: %v", err)
	}
	elixir, ok := c.Lookup("Elixir")
	if !ok {
		t.Fatal("Elixir was not added to the catalog")
	}

	second := []learning.Suggestion{
		{SkillID: elixir.ID, Target: learning.Proficient},
		{SkillID: docker, Target: learning.Novice},
	}
	if err := s.SaveDraft(ctx, u.ID, goal, learning.SourceAI, second, learning.OriginAI); err != nil {
		t.Fatalf("second SaveDraft: %v", err)
	}

	draft, err := s.DraftPlan(ctx, u.ID)
	if err != nil {
		t.Fatalf("DraftPlan: %v", err)
	}
	if got, want := skillIDs(draft.Requirements), []int64{elixir.ID, docker}; !slices.Equal(got, want) {
		t.Errorf("draft skills = %v, want %v", got, want)
	}
	c, _ = s.Catalog(ctx)
	if _, ok := c.Lookup("Phoenix"); ok {
		t.Error("Phoenix is no longer referred to but was left in the catalog")
	}
}

func TestAcceptDraftPrunesSkillsOnlyTheOldPlanUsed(t *testing.T) {
	ctx := context.Background()
	s := openStore(t)
	u := newUser(t, s)
	goal := learning.Goal{Kind: learning.GoalStack, Text: "Elixir"}

	old := []learning.Suggestion{{NewSkill: "Phoenix", Target: learning.Working}}
	if err := s.SaveDraft(ctx, u.ID, goal, learning.SourceAI, old, learning.OriginAI); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	if err := s.AcceptDraft(ctx, u.ID); err != nil {
		t.Fatalf("AcceptDraft: %v", err)
	}

	replacement := []learning.Suggestion{{SkillID: golang, Target: learning.Working}}
	if err := s.SaveDraft(ctx, u.ID, goal, learning.SourceManual, replacement, learning.OriginUser); err != nil {
		t.Fatalf("SaveDraft: %v", err)
	}
	c, _ := s.Catalog(ctx)
	if _, ok := c.Lookup("Phoenix"); !ok {
		t.Fatal("Phoenix was pruned while the active plan still used it")
	}
	if err := s.AcceptDraft(ctx, u.ID); err != nil {
		t.Fatalf("AcceptDraft: %v", err)
	}
	c, _ = s.Catalog(ctx)
	if _, ok := c.Lookup("Phoenix"); ok {
		t.Error("Phoenix was left in the catalog after the plan using it was replaced")
	}
}
