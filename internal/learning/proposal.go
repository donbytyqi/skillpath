package learning

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// MaxSuggestions is the most requirements a proposal may hold.
const MaxSuggestions = 25

// MaxAdviceTextLen is the longest any one text in a proposal may be, in
// runes. The advisor is asked for single sentences.
const MaxAdviceTextLen = 500

var (
	// ErrInvalidProposal reports advisor output that was rejected whole.
	ErrInvalidProposal = errors.New("invalid proposal")
	// ErrAdvisorTemporary reports a failure that may succeed if tried again.
	ErrAdvisorTemporary = errors.New("advisor temporarily unavailable")
	// ErrAdvisorUnavailable reports a failure that trying again will not fix.
	ErrAdvisorUnavailable = errors.New("advisor unavailable")
)

// Suggestion is one proposed requirement. It names its skill either by
// SkillID, for a skill already in the catalog, or by NewSkill.
type Suggestion struct {
	SkillID      int64
	NewSkill     string
	Target       Level
	Reason       string
	TransferNote string
	Milestones   []Milestone
}

// Option is one way of reading an unclear goal.
type Option struct {
	Title  string
	Detail string
}

// Question asks the person which reading of their goal they mean.
type Question struct {
	Text    string
	Options []Option
}

// Proposal is an advisor's raw answer to a goal: either a question about it
// or an ordered list of suggestions with the reading they were planned for.
type Proposal struct {
	Question       *Question
	Interpretation string
	Suggestions    []Suggestion
}

// Advice is a proposal that passed validation. Question is set when the goal
// has to be clarified first; otherwise Suggestions holds the plan.
type Advice struct {
	Question       *Question
	Interpretation string
	Suggestions    []Suggestion
}

// Draft is a plan as it is first saved for review.
type Draft struct {
	Goal           Goal
	Interpretation string
	Source         Source
	Suggestions    []Suggestion
}

// ProfileSkill is a skill a person holds.
type ProfileSkill struct {
	Skill Skill
	Level Level
	Years float64
}

// AdviceRequest is everything an advisor is given.
type AdviceRequest struct {
	Goal Goal
	// Clarification is the person's answer to an earlier Question. Once it
	// is set the advisor may not ask again.
	Clarification string
	Background    string
	Profile       []ProfileSkill
	Catalog       *Catalog
}

// Advisor proposes the requirements for a goal. Implementations wrap
// ErrAdvisorTemporary, ErrAdvisorUnavailable or ErrInvalidProposal in the
// errors they return.
type Advisor interface {
	Propose(ctx context.Context, req AdviceRequest) (Proposal, error)
}

// Suggest asks the advisor for a proposal and validates it. An answer that is
// invalid, whether the advisor says so or validation does, is requested once
// more, since a second answer often differs. Other errors are returned as
// they are.
func Suggest(ctx context.Context, a Advisor, req AdviceRequest) (Advice, error) {
	const attempts = 2
	var invalid error
	for range attempts {
		advice, err := propose(ctx, a, req)
		if err == nil {
			return advice, nil
		}
		if !errors.Is(err, ErrInvalidProposal) {
			return Advice{}, err
		}
		invalid = err
	}
	return Advice{}, invalid
}

func propose(ctx context.Context, a Advisor, req AdviceRequest) (Advice, error) {
	p, err := a.Propose(ctx, req)
	if err != nil {
		return Advice{}, err
	}
	return ValidateProposal(p, req)
}

// ValidateProposal checks a proposal against the request it answers. It
// returns the proposal with harmless irregularities normalized, or
// ErrInvalidProposal for the whole proposal. It never drops part of one.
//
// Normalized: surrounding whitespace, a "new" skill whose name matches one in
// the catalog, a skill listed twice (first position, the entry with the
// higher target), milestones out of order, a full stop after the
// interpretation, and suggestions sent along with a question (the question
// wins).
//
// Rejected: a question without text or with fewer than two or more than four
// options, a question when the person has already answered one, no
// suggestions or more than MaxSuggestions, an unknown skill ID, a new skill
// without a name or with one that is too long or spans lines, a target that
// is not attainable, any text longer than MaxAdviceTextLen, and milestones
// that do not cover every level between the person's current level and the
// target with an outcome and one to MaxActivities activities each.
func ValidateProposal(p Proposal, req AdviceRequest) (Advice, error) {
	if p.Question != nil {
		q, err := validateQuestion(*p.Question, req)
		if err != nil {
			return Advice{}, err
		}
		return Advice{Question: &q}, nil
	}

	if n := len(p.Suggestions); n == 0 || n > MaxSuggestions {
		return Advice{}, fmt.Errorf("%w: %d requirements, want 1 to %d", ErrInvalidProposal, n, MaxSuggestions)
	}
	held := make(map[int64]Level, len(req.Profile))
	for _, ps := range req.Profile {
		held[ps.Skill.ID] = ps.Level
	}

	out := make([]Suggestion, 0, len(p.Suggestions))
	seen := make(map[string]int, len(p.Suggestions))
	for i, s := range p.Suggestions {
		s.NewSkill = strings.TrimSpace(s.NewSkill)
		s.Reason = strings.TrimSpace(s.Reason)
		s.TransferNote = strings.TrimSpace(s.TransferNote)

		if !s.Target.Attainable() {
			return Advice{}, fmt.Errorf("%w: requirement %d has target level %d", ErrInvalidProposal, i+1, int(s.Target))
		}
		if tooLong(s.Reason, s.TransferNote) {
			return Advice{}, fmt.Errorf("%w: requirement %d has a text over %d characters", ErrInvalidProposal, i+1, MaxAdviceTextLen)
		}

		var key string
		switch {
		case s.SkillID != 0:
			if _, ok := req.Catalog.Skill(s.SkillID); !ok {
				return Advice{}, fmt.Errorf("%w: requirement %d names unknown skill id %d", ErrInvalidProposal, i+1, s.SkillID)
			}
			s.NewSkill = ""
		case !ValidSkillName(s.NewSkill):
			return Advice{}, fmt.Errorf("%w: requirement %d has no usable skill name", ErrInvalidProposal, i+1)
		default:
			if existing, ok := req.Catalog.Lookup(s.NewSkill); ok {
				s.SkillID = existing.ID
				s.NewSkill = ""
			}
		}
		if s.SkillID != 0 {
			key = fmt.Sprintf("id:%d", s.SkillID)
		} else {
			key = "new:" + Normalize(s.NewSkill)
		}

		milestones, err := validateMilestones(s.Milestones, held[s.SkillID], s.Target)
		if err != nil {
			return Advice{}, fmt.Errorf("%w: requirement %d: %w", ErrInvalidProposal, i+1, err)
		}
		s.Milestones = milestones

		if at, dup := seen[key]; dup {
			if s.Target > out[at].Target {
				out[at].Target = s.Target
				out[at].Milestones = s.Milestones
			}
			continue
		}
		seen[key] = len(out)
		out = append(out, s)
	}
	// The interpretation is shown mid-sentence, so it loses its full stop.
	interpretation := strings.TrimRight(strings.TrimSpace(p.Interpretation), ". ")
	if tooLong(interpretation) {
		return Advice{}, fmt.Errorf("%w: interpretation over %d characters", ErrInvalidProposal, MaxAdviceTextLen)
	}
	return Advice{Interpretation: interpretation, Suggestions: out}, nil
}

func tooLong(texts ...string) bool {
	for _, t := range texts {
		if utf8.RuneCountInString(t) > MaxAdviceTextLen {
			return true
		}
	}
	return false
}

func validateQuestion(q Question, req AdviceRequest) (Question, error) {
	if req.Clarification != "" {
		return Question{}, fmt.Errorf("%w: asked a second question", ErrInvalidProposal)
	}
	q.Text = strings.TrimSpace(q.Text)
	if q.Text == "" || tooLong(q.Text) {
		return Question{}, fmt.Errorf("%w: question without text or with too much", ErrInvalidProposal)
	}
	if n := len(q.Options); n < 2 || n > 4 {
		return Question{}, fmt.Errorf("%w: question with %d options, want 2 to 4", ErrInvalidProposal, n)
	}
	q.Options = slices.Clone(q.Options)
	for i, o := range q.Options {
		o.Title = strings.TrimSpace(o.Title)
		o.Detail = strings.TrimSpace(o.Detail)
		if o.Title == "" || tooLong(o.Title, o.Detail) {
			return Question{}, fmt.Errorf("%w: option %d has no title or too much text", ErrInvalidProposal, i+1)
		}
		q.Options[i] = o
	}
	return q, nil
}

// validateMilestones returns ms sorted by level. Every level above held and up
// to target must be described; levels the person already holds may be.
func validateMilestones(ms []Milestone, held, target Level) ([]Milestone, error) {
	out := slices.Clone(ms)
	described := make(map[Level]bool, len(out))
	for i, m := range out {
		if !m.Level.Attainable() || m.Level > target {
			return nil, fmt.Errorf("milestone for level %d with target %d", int(m.Level), int(target))
		}
		if described[m.Level] {
			return nil, fmt.Errorf("two milestones for level %d", int(m.Level))
		}
		described[m.Level] = true

		m.DoneWhen = strings.TrimSpace(m.DoneWhen)
		if m.DoneWhen == "" || tooLong(m.DoneWhen) {
			return nil, fmt.Errorf("milestone %d has no usable outcome", int(m.Level))
		}
		if n := len(m.Activities); n == 0 || n > MaxActivities {
			return nil, fmt.Errorf("milestone %d has %d activities, want 1 to %d", int(m.Level), n, MaxActivities)
		}
		m.Activities = slices.Clone(m.Activities)
		for j, a := range m.Activities {
			a.Text = strings.TrimSpace(a.Text)
			if !a.Kind.Valid() || a.Text == "" || tooLong(a.Text) {
				return nil, fmt.Errorf("milestone %d has an unusable activity", int(m.Level))
			}
			m.Activities[j] = a
		}
		out[i] = m
	}
	for l := held + 1; l <= target; l++ {
		if !described[l] {
			return nil, fmt.Errorf("no milestone for level %d", int(l))
		}
	}
	slices.SortFunc(out, func(a, b Milestone) int { return int(a.Level) - int(b.Level) })
	return out, nil
}
