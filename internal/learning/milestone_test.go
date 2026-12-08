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

func TestRetargeted(t *testing.T) {
	r := Requirement{SkillID: golang, Target: Proficient, Milestones: steps(Novice, Working, Proficient)}

	lowered := r.Retargeted(Working)
	if lowered.Target != Working || !reflect.DeepEqual(lowered.Milestones, steps(Novice, Working)) {
		t.Errorf("lowered = %+v, want target Working with two milestones", lowered)
	}
	raised := r.Retargeted(Expert)
	if raised.Target != Expert || len(raised.Milestones) != 3 {
		t.Errorf("raised = %+v, want target Expert with the three milestones kept", raised)
	}
	if len(r.Milestones) != 3 {
		t.Errorf("Retargeted changed its receiver: %+v", r)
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
