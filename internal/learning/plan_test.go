package learning

import (
	"slices"
	"testing"
)

const (
	golang int64 = 52
	docker int64 = 13
	sql    int64 = 92
	redis  int64 = 19
)

func ids(reqs []Requirement) []int64 {
	out := make([]int64, len(reqs))
	for i, r := range reqs {
		out[i] = r.SkillID
	}
	return out
}

func TestAssess(t *testing.T) {
	reqs := []Requirement{
		{SkillID: golang, Target: Working},
		{SkillID: docker, Target: Working},
		{SkillID: sql, Target: Proficient},
	}

	tests := []struct {
		name     string
		levels   map[int64]Level
		wantMet  []bool
		wantNext int64
		wantDone bool
	}{
		{
			name:     "nothing held",
			levels:   nil,
			wantMet:  []bool{false, false, false},
			wantNext: golang,
		},
		{
			name:     "partial level is not met",
			levels:   map[int64]Level{golang: Novice, docker: Working},
			wantMet:  []bool{false, true, false},
			wantNext: golang,
		},
		{
			name:     "level above target is met",
			levels:   map[int64]Level{golang: Expert, docker: Working, sql: Working},
			wantMet:  []bool{true, true, false},
			wantNext: sql,
		},
		{
			name:     "all met",
			levels:   map[int64]Level{golang: Working, docker: Working, sql: Proficient},
			wantMet:  []bool{true, true, true},
			wantDone: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			as := Assess(reqs, tt.levels)
			met := 0
			for i, a := range as {
				if a.Met() != tt.wantMet[i] {
					t.Errorf("requirement %d: Met() = %v, want %v", i, a.Met(), tt.wantMet[i])
				}
				if tt.wantMet[i] {
					met++
				}
			}
			if got := Summarize(as); got != (Progress{Met: met, Total: len(reqs)}) {
				t.Errorf("Summarize = %+v, want %d of %d", got, met, len(reqs))
			}
			next, ok := Next(as)
			if ok == tt.wantDone {
				t.Fatalf("Next found a step = %v, want %v", ok, !tt.wantDone)
			}
			if ok && next.SkillID != tt.wantNext {
				t.Errorf("Next = skill %d, want %d", next.SkillID, tt.wantNext)
			}
		})
	}
}

// A skill reached at one target is open again when a new plan asks for more.
func TestAssessAfterTargetRaised(t *testing.T) {
	levels := map[int64]Level{golang: Working}

	before := Assess([]Requirement{{SkillID: golang, Target: Working}}, levels)
	after := Assess([]Requirement{{SkillID: golang, Target: Proficient}}, levels)

	if !before[0].Met() {
		t.Error("Golang at Working should meet a Working target")
	}
	if after[0].Met() {
		t.Error("Golang at Working should not meet a Proficient target")
	}
}

func TestCompare(t *testing.T) {
	current := []Requirement{
		{SkillID: golang, Target: Working},
		{SkillID: docker, Target: Working},
		{SkillID: sql, Target: Proficient},
	}
	draft := []Requirement{
		{SkillID: redis, Target: Novice},
		{SkillID: golang, Target: Proficient},
		{SkillID: sql, Target: Proficient},
	}
	want := []Change{
		{Kind: Added, SkillID: redis, NewTarget: Novice},
		{Kind: Retargeted, SkillID: golang, OldTarget: Working, NewTarget: Proficient},
		{Kind: Kept, SkillID: sql, OldTarget: Proficient, NewTarget: Proficient},
		{Kind: Dropped, SkillID: docker, OldTarget: Working},
	}
	if got := Compare(current, draft); !slices.Equal(got, want) {
		t.Errorf("Compare =\n%+v\nwant\n%+v", got, want)
	}
	if got := Compare(nil, nil); len(got) != 0 {
		t.Errorf("Compare(nil, nil) = %+v, want none", got)
	}
}

func TestEditingRequirements(t *testing.T) {
	base := []Requirement{
		{SkillID: golang, Target: Working},
		{SkillID: docker, Target: Working},
		{SkillID: sql, Target: Proficient},
	}

	tests := []struct {
		name string
		edit func() []Requirement
		want []int64
	}{
		{"add new skill at the end", func() []Requirement { return With(base, Requirement{SkillID: redis, Target: Novice}) }, []int64{golang, docker, sql, redis}},
		{"add existing skill keeps its place", func() []Requirement { return With(base, Requirement{SkillID: docker, Target: Expert}) }, []int64{golang, docker, sql}},
		{"remove", func() []Requirement { return Without(base, docker) }, []int64{golang, sql}},
		{"remove unknown", func() []Requirement { return Without(base, redis) }, []int64{golang, docker, sql}},
		{"move down", func() []Requirement { return Moved(base, golang, 1) }, []int64{docker, golang, sql}},
		{"move up", func() []Requirement { return Moved(base, sql, -1) }, []int64{golang, sql, docker}},
		{"move up at the top", func() []Requirement { return Moved(base, golang, -1) }, []int64{golang, docker, sql}},
		{"move down at the bottom", func() []Requirement { return Moved(base, sql, 1) }, []int64{golang, docker, sql}},
		{"move unknown", func() []Requirement { return Moved(base, redis, 1) }, []int64{golang, docker, sql}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ids(tt.edit()); !slices.Equal(got, tt.want) {
				t.Errorf("got %v, want %v", got, tt.want)
			}
			if got := ids(base); !slices.Equal(got, []int64{golang, docker, sql}) {
				t.Errorf("edit changed its input: %v", got)
			}
		})
	}

	replaced := With(base, Requirement{SkillID: docker, Target: Expert})
	if replaced[1].Target != Expert {
		t.Errorf("replaced target = %v, want Expert", replaced[1].Target)
	}
}
