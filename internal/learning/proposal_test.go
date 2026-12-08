package learning

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func testCatalog(t *testing.T) *Catalog {
	t.Helper()
	c, err := NewCatalog([]Skill{
		{ID: golang, Name: "Golang", Origin: OriginTaxonomy},
		{ID: docker, Name: "Docker", Origin: OriginTaxonomy},
		{ID: sql, Name: "SQL", Origin: OriginTaxonomy},
		{ID: 100000, Name: "Swift", Origin: OriginUser},
	})
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}
	return c
}

func TestValidateProposalNormalizes(t *testing.T) {
	c := testCatalog(t)

	tests := []struct {
		name string
		in   []Suggestion
		want []Suggestion
	}{
		{
			name: "trims text",
			in:   []Suggestion{{SkillID: golang, Target: Working, DoneWhen: "done", Reason: "  core language \n"}},
			want: []Suggestion{{SkillID: golang, Target: Working, DoneWhen: "done", Reason: "core language"}},
		},
		{
			name: "new skill that matches the catalog becomes that skill",
			in:   []Suggestion{{NewSkill: " swift ", Target: Novice, DoneWhen: "done"}},
			want: []Suggestion{{SkillID: 100000, Target: Novice, DoneWhen: "done"}},
		},
		{
			name: "id wins over a stray new name",
			in:   []Suggestion{{SkillID: docker, NewSkill: "Containers", Target: Working, DoneWhen: "done"}},
			want: []Suggestion{{SkillID: docker, Target: Working, DoneWhen: "done"}},
		},
		{
			name: "genuinely new skill is kept by name",
			in:   []Suggestion{{NewSkill: "Go concurrency", Target: Working, DoneWhen: "done"}},
			want: []Suggestion{{NewSkill: "Go concurrency", Target: Working, DoneWhen: "done"}},
		},
		{
			name: "duplicate keeps first position and higher target",
			in: []Suggestion{
				{SkillID: golang, Target: Working, DoneWhen: "done", Reason: "first"},
				{SkillID: docker, Target: Novice, DoneWhen: "done"},
				{NewSkill: "golang", Target: Proficient, DoneWhen: "done", Reason: "second"},
			},
			want: []Suggestion{
				{SkillID: golang, Target: Proficient, DoneWhen: "done", Reason: "first"},
				{SkillID: docker, Target: Novice, DoneWhen: "done"},
			},
		},
		{
			name: "duplicate new skills are merged",
			in: []Suggestion{
				{NewSkill: "Go concurrency", Target: Working, DoneWhen: "done"},
				{NewSkill: "go-concurrency", Target: Novice, DoneWhen: "done"},
			},
			want: []Suggestion{{NewSkill: "Go concurrency", Target: Working, DoneWhen: "done"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ValidateProposal(Proposal{Suggestions: tt.in}, c)
			if err != nil {
				t.Fatalf("ValidateProposal: %v", err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("got\n%+v\nwant\n%+v", got, tt.want)
			}
		})
	}
}

func TestValidateProposalRejects(t *testing.T) {
	c := testCatalog(t)
	valid := Suggestion{SkillID: golang, Target: Working, DoneWhen: "done"}

	tooMany := make([]Suggestion, MaxSuggestions+1)
	for i := range tooMany {
		tooMany[i] = valid
	}

	tests := []struct {
		name string
		in   []Suggestion
	}{
		{"empty", nil},
		{"too many", tooMany},
		{"unknown skill id", []Suggestion{valid, {SkillID: 4242, Target: Working, DoneWhen: "done"}}},
		{"no skill named", []Suggestion{valid, {NewSkill: "  ", Target: Working, DoneWhen: "done"}}},
		{"target of none", []Suggestion{valid, {SkillID: docker, Target: None, DoneWhen: "done"}}},
		{"target above expert", []Suggestion{valid, {SkillID: docker, Target: 5, DoneWhen: "done"}}},
		{"negative target", []Suggestion{{SkillID: docker, Target: -1}}},
		{"no done-when", []Suggestion{valid, {SkillID: docker, Target: Working}}},
		{"blank done-when", []Suggestion{valid, {SkillID: docker, Target: Working, DoneWhen: " \n"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ValidateProposal(Proposal{Suggestions: tt.in}, c)
			if !errors.Is(err, ErrInvalidProposal) {
				t.Errorf("error = %v, want ErrInvalidProposal", err)
			}
			if got != nil {
				t.Errorf("a rejected proposal returned %d suggestions; it must return none", len(got))
			}
		})
	}
}

type scriptedAdvisor struct {
	answers []Proposal
	errs    []error
	calls   int
}

func (a *scriptedAdvisor) Propose(context.Context, AdviceRequest) (Proposal, error) {
	i := a.calls
	a.calls++
	return a.answers[i], a.errs[i]
}

func TestSuggest(t *testing.T) {
	good := Proposal{Suggestions: []Suggestion{{SkillID: golang, Target: Working, DoneWhen: "done"}}}
	bad := Proposal{Suggestions: []Suggestion{{SkillID: 4242, Target: Working, DoneWhen: "done"}}}

	tests := []struct {
		name      string
		answers   []Proposal
		errs      []error
		wantCalls int
		wantErr   error
	}{
		{"valid first time", []Proposal{good}, []error{nil}, 1, nil},
		{"invalid then valid", []Proposal{bad, good}, []error{nil, nil}, 2, nil},
		{"invalid twice", []Proposal{bad, bad}, []error{nil, nil}, 2, ErrInvalidProposal},
		{"advisor reports an unreadable answer, then a valid one", []Proposal{{}, good}, []error{ErrInvalidProposal, nil}, 2, nil},
		{"temporary failure is not retried here", []Proposal{{}}, []error{ErrAdvisorTemporary}, 1, ErrAdvisorTemporary},
		{"permanent failure is not retried", []Proposal{{}}, []error{ErrAdvisorUnavailable}, 1, ErrAdvisorUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := &scriptedAdvisor{answers: tt.answers, errs: tt.errs}
			got, err := Suggest(context.Background(), a, AdviceRequest{Catalog: testCatalog(t)})
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("error = %v, want %v", err, tt.wantErr)
			}
			if a.calls != tt.wantCalls {
				t.Errorf("advisor called %d times, want %d", a.calls, tt.wantCalls)
			}
			if tt.wantErr == nil && len(got) != 1 {
				t.Errorf("got %d suggestions, want 1", len(got))
			}
		})
	}
}
