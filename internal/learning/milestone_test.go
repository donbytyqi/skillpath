package learning

import (
	"reflect"
	"testing"
)

func TestRequirementPath(t *testing.T) {
	r := Requirement{SkillID: golang, Target: Proficient, Milestones: []Milestone{
		{Level: Working, DoneWhen: "ship a service"},
	}}
	want := []Milestone{
		{Level: Novice},
		{Level: Working, DoneWhen: "ship a service"},
		{Level: Proficient},
	}
	if got := r.Path(); !reflect.DeepEqual(got, want) {
		t.Errorf("Path = %+v, want %+v", got, want)
	}
}

func TestLoweringATargetKeepsTheMilestonesAboveIt(t *testing.T) {
	r := Requirement{SkillID: golang, Target: Proficient, Milestones: steps(Novice, Working, Proficient)}

	r.Target = Working
	if got := r.Path(); !reflect.DeepEqual(got, steps(Novice, Working)) {
		t.Errorf("path at Working = %+v, want two milestones", got)
	}
	r.Target = Proficient
	if got := r.Path(); !reflect.DeepEqual(got, steps(Novice, Working, Proficient)) {
		t.Errorf("path back at Proficient = %+v, want the third milestone restored", got)
	}
}

func TestOutcome(t *testing.T) {
	r := Requirement{SkillID: docker, Target: Working}
	if r.Described() || r.Outcome() != "" {
		t.Errorf("an empty requirement is described=%v with outcome %q", r.Described(), r.Outcome())
	}

	r = r.WithOutcome("run a container")
	r.Target = Proficient
	r = r.WithOutcome(r.Outcome())
	want := []Milestone{{Level: Proficient, DoneWhen: "run a container"}}
	if !reflect.DeepEqual(r.Milestones, want) {
		t.Errorf("milestones = %+v, want the outcome moved to the new target", r.Milestones)
	}
	if got := r.WithOutcome("").Milestones; got != nil {
		t.Errorf("clearing the outcome left %+v", got)
	}
	if described := (Requirement{Target: Novice, Milestones: steps(Novice)}); !described.Described() {
		t.Error("a requirement with activities is not reported as described")
	}
}

func TestNextLevel(t *testing.T) {
	tests := []struct {
		current, target, want Level
	}{
		{None, Working, Novice},
		{Novice, Working, Working},
		{Working, Working, None},
		{Expert, Working, None},
	}
	for _, tt := range tests {
		a := Assessment{Requirement: Requirement{Target: tt.target}, Current: tt.current}
		if got := a.NextLevel(); got != tt.want {
			t.Errorf("NextLevel at %s aiming for %s = %s, want %s", tt.current, tt.target, got, tt.want)
		}
	}
}
