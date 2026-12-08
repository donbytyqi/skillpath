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

// Described reports whether the requirement says how to learn its skill,
// which a step added by hand does not.
func (r Requirement) Described() bool {
	return slices.ContainsFunc(r.Milestones, func(m Milestone) bool { return len(m.Activities) > 0 })
}

// Outcome is the one completion criterion a step added by hand may carry.
func (r Requirement) Outcome() string {
	for _, m := range r.Milestones {
		if m.DoneWhen != "" {
			return m.DoneWhen
		}
	}
	return ""
}

// WithOutcome returns r with text as its only completion criterion, placed at
// the target level. An empty text leaves it with none.
func (r Requirement) WithOutcome(text string) Requirement {
	r.Milestones = nil
	if text != "" {
		r.Milestones = []Milestone{{Level: r.Target, DoneWhen: text}}
	}
	return r
}
