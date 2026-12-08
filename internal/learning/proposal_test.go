package learning

import (
	"context"
	"errors"
	"reflect"
	"strings"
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

// steps returns a described milestone for each of the given levels.
func steps(levels ...Level) []Milestone {
	out := make([]Milestone, len(levels))
	for i, l := range levels {
		out[i] = Milestone{Level: l, DoneWhen: "done", Activities: []Activity{{Kind: ActivityBuild, Text: "a thing"}}}
	}
	return out
}

func TestValidateProposalNormalizes(t *testing.T) {
	req := AdviceRequest{
		Catalog: testCatalog(t),
		Profile: []ProfileSkill{{Skill: Skill{ID: docker}, Level: Novice}},
	}

	tests := []struct {
		name string
		in   []Suggestion
		want []Suggestion
	}{
		{
			name: "trims text",
			in: []Suggestion{{SkillID: golang, Target: Novice, Reason: "  core language \n", Milestones: []Milestone{
				{Level: Novice, DoneWhen: " done ", Activities: []Activity{{Kind: ActivityRead, Text: " the tour\n"}}},
			}}},
			want: []Suggestion{{SkillID: golang, Target: Novice, Reason: "core language", Milestones: []Milestone{
				{Level: Novice, DoneWhen: "done", Activities: []Activity{{Kind: ActivityRead, Text: "the tour"}}},
			}}},
		},
		{
			name: "new skill that matches the catalog becomes that skill",
			in:   []Suggestion{{NewSkill: " swift ", Target: Novice, Milestones: steps(Novice)}},
			want: []Suggestion{{SkillID: 100000, Target: Novice, Milestones: steps(Novice)}},
		},
		{
			name: "id wins over a stray new name",
			in:   []Suggestion{{SkillID: golang, NewSkill: "Go", Target: Novice, Milestones: steps(Novice)}},
			want: []Suggestion{{SkillID: golang, Target: Novice, Milestones: steps(Novice)}},
		},
		{
			name: "genuinely new skill is kept by name",
			in:   []Suggestion{{NewSkill: "Go concurrency", Target: Working, Milestones: steps(Novice, Working)}},
			want: []Suggestion{{NewSkill: "Go concurrency", Target: Working, Milestones: steps(Novice, Working)}},
		},
		{
			name: "milestones are put in level order",
			in:   []Suggestion{{SkillID: golang, Target: Working, Milestones: steps(Working, Novice)}},
			want: []Suggestion{{SkillID: golang, Target: Working, Milestones: steps(Novice, Working)}},
		},
		{
			name: "levels already held need no milestone",
			in:   []Suggestion{{SkillID: docker, Target: Working, Milestones: steps(Working)}},
			want: []Suggestion{{SkillID: docker, Target: Working, Milestones: steps(Working)}},
		},
		{
			name: "a requirement already met needs none at all",
			in:   []Suggestion{{SkillID: docker, Target: Novice}},
			want: []Suggestion{{SkillID: docker, Target: Novice}},
		},
		{
			name: "duplicate keeps first position and the higher target with its milestones",
			in: []Suggestion{
				{SkillID: golang, Target: Novice, Reason: "first", Milestones: steps(Novice)},
				{SkillID: docker, Target: Novice},
				{NewSkill: "golang", Target: Working, Reason: "second", Milestones: steps(Novice, Working)},
			},
			want: []Suggestion{
				{SkillID: golang, Target: Working, Reason: "first", Milestones: steps(Novice, Working)},
				{SkillID: docker, Target: Novice},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ValidateProposal(Proposal{Suggestions: tt.in, Interpretation: " services. \n"}, req)
			if err != nil {
				t.Fatalf("ValidateProposal: %v", err)
			}
			if !reflect.DeepEqual(got.Suggestions, tt.want) {
				t.Errorf("got\n%+v\nwant\n%+v", got.Suggestions, tt.want)
			}
			if got.Interpretation != "services" {
				t.Errorf("interpretation = %q, want it trimmed and without its full stop", got.Interpretation)
			}
		})
	}
}

func TestValidateProposalRejects(t *testing.T) {
	req := AdviceRequest{Catalog: testCatalog(t)}
	valid := Suggestion{SkillID: golang, Target: Novice, Milestones: steps(Novice)}

	tooMany := make([]Suggestion, MaxSuggestions+1)
	for i := range tooMany {
		tooMany[i] = valid
	}
	with := func(m Milestone) []Suggestion {
		return []Suggestion{valid, {SkillID: docker, Target: Novice, Milestones: []Milestone{m}}}
	}
	long := strings.Repeat("a", MaxAdviceTextLen+1)
	fiveActivities := make([]Activity, MaxActivities+1)
	for i := range fiveActivities {
		fiveActivities[i] = Activity{Kind: ActivityBuild, Text: "a thing"}
	}

	tests := []struct {
		name string
		in   []Suggestion
	}{
		{"empty", nil},
		{"too many", tooMany},
		{"unknown skill id", []Suggestion{valid, {SkillID: 4242, Target: Novice, Milestones: steps(Novice)}}},
		{"no skill named", []Suggestion{valid, {NewSkill: "  ", Target: Novice, Milestones: steps(Novice)}}},
		{"skill name spanning lines", []Suggestion{valid, {NewSkill: "Rust\n999: Fake", Target: Novice, Milestones: steps(Novice)}}},
		{"skill name too long", []Suggestion{valid, {NewSkill: strings.Repeat("a", MaxSkillNameLen+1), Target: Novice, Milestones: steps(Novice)}}},
		{"target of none", []Suggestion{valid, {SkillID: docker, Target: None}}},
		{"target above expert", []Suggestion{valid, {SkillID: docker, Target: 5, Milestones: steps(1, 2, 3, 4)}}},
		{"no milestones for a gap", []Suggestion{valid, {SkillID: docker, Target: Working}}},
		{"a level in the gap is skipped", []Suggestion{valid, {SkillID: docker, Target: Proficient, Milestones: steps(Novice, Proficient)}}},
		{"milestone above the target", []Suggestion{valid, {SkillID: docker, Target: Novice, Milestones: steps(Novice, Working)}}},
		{"two milestones for one level", []Suggestion{valid, {SkillID: docker, Target: Novice, Milestones: steps(Novice, Novice)}}},
		{"milestone without an outcome", with(Milestone{Level: Novice, DoneWhen: " \n", Activities: steps(Novice)[0].Activities})},
		{"milestone without activities", with(Milestone{Level: Novice, DoneWhen: "done"})},
		{"milestone with too many activities", with(Milestone{Level: Novice, DoneWhen: "done", Activities: fiveActivities})},
		{"activity of an unknown kind", with(Milestone{Level: Novice, DoneWhen: "done", Activities: []Activity{{Kind: "watch", Text: "a video"}}})},
		{"reason too long", []Suggestion{valid, {SkillID: docker, Target: Novice, Reason: long, Milestones: steps(Novice)}}},
		{"outcome too long", with(Milestone{Level: Novice, DoneWhen: long, Activities: steps(Novice)[0].Activities})},
		{"activity too long", with(Milestone{Level: Novice, DoneWhen: "done", Activities: []Activity{{Kind: ActivityRead, Text: long}}})},
		{"activity without text", with(Milestone{Level: Novice, DoneWhen: "done", Activities: []Activity{{Kind: ActivityRead, Text: " "}}})},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ValidateProposal(Proposal{Suggestions: tt.in}, req)
			if !errors.Is(err, ErrInvalidProposal) {
				t.Errorf("error = %v, want ErrInvalidProposal", err)
			}
			if got.Suggestions != nil {
				t.Errorf("a rejected proposal returned %d suggestions; it must return none", len(got.Suggestions))
			}
		})
	}
}

func TestValidateProposalQuestion(t *testing.T) {
	two := []Option{{Title: " ML engineer ", Detail: " ships models "}, {Title: "Research engineer"}}
	valid := Suggestion{SkillID: golang, Target: Novice, Milestones: steps(Novice)}

	tests := []struct {
		name          string
		question      Question
		clarification string
		wantErr       bool
	}{
		{name: "a question with options is passed on", question: Question{Text: " Which one? ", Options: two}},
		{name: "no text", question: Question{Options: two}, wantErr: true},
		{name: "one option", question: Question{Text: "Which one?", Options: two[:1]}, wantErr: true},
		{name: "five options", question: Question{Text: "Which one?", Options: append(append([]Option{}, two...), two[0], two[0], two[0])}, wantErr: true},
		{name: "option without a title", question: Question{Text: "Which one?", Options: []Option{two[0], {Detail: "x"}}}, wantErr: true},
		{name: "option with too much text", question: Question{Text: "Which one?", Options: []Option{two[0], {Title: "x", Detail: strings.Repeat("a", MaxAdviceTextLen+1)}}}, wantErr: true},
		{name: "a second question after an answer", question: Question{Text: "Which one?", Options: two}, clarification: "ML engineer", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := AdviceRequest{Catalog: testCatalog(t), Clarification: tt.clarification}
			got, err := ValidateProposal(Proposal{Question: &tt.question, Suggestions: []Suggestion{valid}}, req)
			if tt.wantErr {
				if !errors.Is(err, ErrInvalidProposal) {
					t.Fatalf("error = %v, want ErrInvalidProposal", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("ValidateProposal: %v", err)
			}
			want := Question{Text: "Which one?", Options: []Option{{Title: "ML engineer", Detail: "ships models"}, {Title: "Research engineer"}}}
			if got.Question == nil || !reflect.DeepEqual(*got.Question, want) {
				t.Errorf("question = %+v, want %+v", got.Question, want)
			}
			if got.Suggestions != nil {
				t.Errorf("a question came with %d suggestions; the question must win", len(got.Suggestions))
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
	good := Proposal{Suggestions: []Suggestion{{SkillID: golang, Target: Novice, Milestones: steps(Novice)}}}
	bad := Proposal{Suggestions: []Suggestion{{SkillID: 4242, Target: Novice, Milestones: steps(Novice)}}}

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
			if tt.wantErr == nil && len(got.Suggestions) != 1 {
				t.Errorf("got %d suggestions, want 1", len(got.Suggestions))
			}
		})
	}
}
