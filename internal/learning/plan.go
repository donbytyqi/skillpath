package learning

import "slices"

// GoalKind is what a person is working towards.
type GoalKind string

const (
	GoalRole    GoalKind = "role"
	GoalProject GoalKind = "project"
	GoalStack   GoalKind = "stack"
)

// Valid reports whether k is one of the known goal kinds.
func (k GoalKind) Valid() bool {
	return k == GoalRole || k == GoalProject || k == GoalStack
}

// Goal is a kind plus the person's own description of it.
type Goal struct {
	Kind GoalKind
	Text string
}

// Source says who drafted a plan.
type Source string

const (
	SourceAI     Source = "ai"
	SourceManual Source = "manual"
)

// Requirement is one skill a plan asks for, at a target level. Milestones
// describe the levels on the way there; they may cover only some of them.
// A milestone above the target is kept but not part of the path, so lowering
// a target and raising it again loses nothing.
type Requirement struct {
	SkillID      int64
	Target       Level
	Reason       string
	TransferNote string
	Milestones   []Milestone
}

// Plan is a goal and the ordered requirements for reaching it. A plan stores
// what the goal needs, never what the person still lacks: that is derived from
// their current levels by Assess.
type Plan struct {
	Goal Goal
	// Interpretation is how the advisor read the goal. Empty for manual plans.
	Interpretation string
	Source         Source
	Requirements   []Requirement
}

// Assessment is a requirement seen against the person's current level.
type Assessment struct {
	Requirement
	Current Level
}

// Met reports whether the current level reaches the target.
func (a Assessment) Met() bool {
	return a.Current >= a.Target
}

// NextLevel returns the level of the milestone the person is working on, or
// None when the requirement is met.
func (a Assessment) NextLevel() Level {
	if a.Met() {
		return None
	}
	return a.Current + 1
}

// Assess pairs each requirement with the current level of its skill, keeping
// plan order. A skill missing from levels counts as None.
func Assess(reqs []Requirement, levels map[int64]Level) []Assessment {
	out := make([]Assessment, len(reqs))
	for i, r := range reqs {
		out[i] = Assessment{Requirement: r, Current: levels[r.SkillID]}
	}
	return out
}

// Progress counts met requirements.
type Progress struct {
	Met, Total int
}

// Summarize counts how many assessments are met.
func Summarize(as []Assessment) Progress {
	p := Progress{Total: len(as)}
	for _, a := range as {
		if a.Met() {
			p.Met++
		}
	}
	return p
}

// Next returns the first requirement that is not yet met.
func Next(as []Assessment) (Assessment, bool) {
	for _, a := range as {
		if !a.Met() {
			return a, true
		}
	}
	return Assessment{}, false
}

// ChangeKind says how a requirement differs between two plans.
type ChangeKind string

const (
	Kept       ChangeKind = "kept"
	Retargeted ChangeKind = "retargeted"
	Added      ChangeKind = "added"
	Dropped    ChangeKind = "dropped"
)

// Change describes one skill's place in a move from one plan to another.
// OldTarget is None for an added skill, NewTarget is None for a dropped one.
type Change struct {
	Kind      ChangeKind
	SkillID   int64
	OldTarget Level
	NewTarget Level
}

// Compare lists what moving from current to draft would change: the draft's
// requirements in draft order, then the ones only current has.
func Compare(current, draft []Requirement) []Change {
	old := make(map[int64]Level, len(current))
	for _, r := range current {
		old[r.SkillID] = r.Target
	}
	inDraft := make(map[int64]bool, len(draft))

	changes := make([]Change, 0, len(draft))
	for _, r := range draft {
		inDraft[r.SkillID] = true
		c := Change{Kind: Added, SkillID: r.SkillID, NewTarget: r.Target}
		if was, ok := old[r.SkillID]; ok {
			c.OldTarget = was
			c.Kind = Kept
			if was != r.Target {
				c.Kind = Retargeted
			}
		}
		changes = append(changes, c)
	}
	for _, r := range current {
		if !inDraft[r.SkillID] {
			changes = append(changes, Change{Kind: Dropped, SkillID: r.SkillID, OldTarget: r.Target})
		}
	}
	return changes
}

// With returns reqs with r appended, or with the existing requirement for the
// same skill replaced in place.
func With(reqs []Requirement, r Requirement) []Requirement {
	out := slices.Clone(reqs)
	if i := indexOf(out, r.SkillID); i >= 0 {
		out[i] = r
		return out
	}
	return append(out, r)
}

// Without returns reqs with the requirement for skillID removed.
func Without(reqs []Requirement, skillID int64) []Requirement {
	return slices.DeleteFunc(slices.Clone(reqs), func(r Requirement) bool {
		return r.SkillID == skillID
	})
}

// Moved returns reqs with the requirement for skillID shifted by delta places,
// stopping at either end.
func Moved(reqs []Requirement, skillID int64, delta int) []Requirement {
	out := slices.Clone(reqs)
	from := indexOf(out, skillID)
	if from < 0 {
		return out
	}
	to := min(max(from+delta, 0), len(out)-1)
	r := out[from]
	out = slices.Delete(out, from, from+1)
	return slices.Insert(out, to, r)
}

func indexOf(reqs []Requirement, skillID int64) int {
	return slices.IndexFunc(reqs, func(r Requirement) bool { return r.SkillID == skillID })
}
