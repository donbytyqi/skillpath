package learning

import "slices"

// MaxActivities is the most ways of learning a milestone may list.
const MaxActivities = 4

// ActivityKind says how an activity teaches.
type ActivityKind string

const (
	ActivityBuild    ActivityKind = "build"
	ActivityPractise ActivityKind = "practise"
	ActivityRead     ActivityKind = "read"
)

// Valid reports whether k is one of the known activity kinds.
func (k ActivityKind) Valid() bool {
	return k == ActivityBuild || k == ActivityPractise || k == ActivityRead
}

// Activity is one concrete way to work towards a milestone.
type Activity struct {
	Kind ActivityKind
	Text string
}

// Milestone is the step up to one level of a skill: how to tell the level is
// reached and how to get there. Both are optional; a plan written by hand may
// say neither.
type Milestone struct {
	Level      Level
	DoneWhen   string
	Activities []Activity
}

// Milestone returns the step up to level l. A level the requirement says
// nothing about yields a milestone that holds only the level.
func (r Requirement) Milestone(l Level) Milestone {
	for _, m := range r.Milestones {
		if m.Level == l {
			return m
		}
	}
	return Milestone{Level: l}
}

// Path returns one milestone for every level from Novice to the target.
func (r Requirement) Path() []Milestone {
	out := make([]Milestone, 0, int(r.Target))
	for l := Novice; l <= r.Target; l++ {
		out = append(out, r.Milestone(l))
	}
	return out
}

// Retargeted returns r aiming at target, without the milestones above it.
func (r Requirement) Retargeted(target Level) Requirement {
	r.Target = target
	r.Milestones = slices.DeleteFunc(slices.Clone(r.Milestones), func(m Milestone) bool {
		return m.Level > target
	})
	return r
}
