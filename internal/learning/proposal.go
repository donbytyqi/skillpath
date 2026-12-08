package learning

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// MaxSuggestions is the most requirements a proposal may hold.
const MaxSuggestions = 25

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
	DoneWhen     string
	TransferNote string
}

// Proposal is an advisor's ordered answer to a goal.
type Proposal struct {
	Suggestions []Suggestion
}

// ProfileSkill is a skill a person holds.
type ProfileSkill struct {
	Skill Skill
	Level Level
	Years float64
}

// AdviceRequest is everything an advisor is given.
type AdviceRequest struct {
	Goal       Goal
	Background string
	Profile    []ProfileSkill
	Catalog    *Catalog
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
func Suggest(ctx context.Context, a Advisor, req AdviceRequest) ([]Suggestion, error) {
	const attempts = 2
	var invalid error
	for range attempts {
		suggestions, err := propose(ctx, a, req)
		if err == nil {
			return suggestions, nil
		}
		if !errors.Is(err, ErrInvalidProposal) {
			return nil, err
		}
		invalid = err
	}
	return nil, invalid
}

func propose(ctx context.Context, a Advisor, req AdviceRequest) ([]Suggestion, error) {
	p, err := a.Propose(ctx, req)
	if err != nil {
		return nil, err
	}
	return ValidateProposal(p, req.Catalog)
}

// ValidateProposal checks a proposal against the catalog. It returns the
// suggestions with harmless irregularities normalized, or ErrInvalidProposal
// for the whole proposal. It never drops part of a proposal.
//
// Normalized: surrounding whitespace, a "new" skill whose name matches one in
// the catalog, and a skill listed twice (first position, higher target).
// Rejected: no suggestions or more than MaxSuggestions, an unknown skill ID,
// a new skill without a name, a target that is not attainable, and a missing
// "done when", which the progress check depends on.
func ValidateProposal(p Proposal, c *Catalog) ([]Suggestion, error) {
	if n := len(p.Suggestions); n == 0 || n > MaxSuggestions {
		return nil, fmt.Errorf("%w: %d requirements, want 1 to %d", ErrInvalidProposal, n, MaxSuggestions)
	}

	out := make([]Suggestion, 0, len(p.Suggestions))
	seen := make(map[string]int, len(p.Suggestions))
	for i, s := range p.Suggestions {
		s.NewSkill = strings.TrimSpace(s.NewSkill)
		s.Reason = strings.TrimSpace(s.Reason)
		s.DoneWhen = strings.TrimSpace(s.DoneWhen)
		s.TransferNote = strings.TrimSpace(s.TransferNote)

		if !s.Target.Attainable() {
			return nil, fmt.Errorf("%w: requirement %d has target level %d", ErrInvalidProposal, i+1, int(s.Target))
		}

		var key string
		switch {
		case s.SkillID != 0:
			if _, ok := c.Skill(s.SkillID); !ok {
				return nil, fmt.Errorf("%w: requirement %d names unknown skill id %d", ErrInvalidProposal, i+1, s.SkillID)
			}
			s.NewSkill = ""
		case Normalize(s.NewSkill) == "":
			return nil, fmt.Errorf("%w: requirement %d names no skill", ErrInvalidProposal, i+1)
		default:
			if existing, ok := c.Lookup(s.NewSkill); ok {
				s.SkillID = existing.ID
				s.NewSkill = ""
			}
		}
		if s.SkillID != 0 {
			key = fmt.Sprintf("id:%d", s.SkillID)
		} else {
			key = "new:" + Normalize(s.NewSkill)
		}

		if s.DoneWhen == "" {
			return nil, fmt.Errorf("%w: requirement %d does not say when it is done", ErrInvalidProposal, i+1)
		}

		if at, dup := seen[key]; dup {
			out[at].Target = max(out[at].Target, s.Target)
			continue
		}
		seen[key] = len(out)
		out = append(out, s)
	}
	return out, nil
}
