// Package advisor asks Claude to propose the requirements for a goal.
package advisor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/donbytyqi/skillpath/internal/learning"
)

// DefaultModel is used when New is given no model.
const DefaultModel = "claude-opus-5-5"

const (
	maxTokens = 16000
	// The SDK retries a failed attempt once, for connection errors, timeouts,
	// rate limits and server errors. Nothing else is retried.
	maxRetries     = 1
	attemptTimeout = 90 * time.Second
)

// Client proposes plans through the Anthropic API.
type Client struct {
	api   anthropic.Client
	model anthropic.Model
}

// New returns a client for the given model. Credentials and the base URL come
// from the SDK's defaults (ANTHROPIC_API_KEY, ANTHROPIC_BASE_URL or a stored
// profile) unless opts say otherwise.
func New(model string, opts ...option.RequestOption) *Client {
	if model == "" {
		model = DefaultModel
	}
	defaults := []option.RequestOption{
		option.WithMaxRetries(maxRetries),
		option.WithRequestTimeout(attemptTimeout),
	}
	return &Client{
		api:   anthropic.NewClient(append(defaults, opts...)...),
		model: model,
	}
}

// Propose implements learning.Advisor. Every error it returns wraps one of
// learning.ErrAdvisorTemporary, learning.ErrAdvisorUnavailable or
// learning.ErrInvalidProposal, except when ctx is cancelled.
func (c *Client) Propose(ctx context.Context, req learning.AdviceRequest) (learning.Proposal, error) {
	msg, err := c.api.Messages.New(ctx, anthropic.MessageNewParams{
		Model:     c.model,
		MaxTokens: maxTokens,
		System:    []anthropic.TextBlockParam{{Text: systemPrompt}},
		Messages: []anthropic.MessageParam{
			anthropic.NewUserMessage(anthropic.NewTextBlock(userPrompt(req))),
		},
		OutputConfig: anthropic.OutputConfigParam{
			Effort: anthropic.OutputConfigEffortMedium,
			Format: anthropic.JSONOutputFormatParam{Schema: proposalSchema},
		},
	})
	if err != nil {
		return learning.Proposal{}, classify(ctx, err)
	}

	switch msg.StopReason {
	case anthropic.StopReasonRefusal:
		return learning.Proposal{}, fmt.Errorf("%w: the model declined the request", learning.ErrAdvisorUnavailable)
	case anthropic.StopReasonMaxTokens:
		return learning.Proposal{}, fmt.Errorf("%w: the answer was cut off", learning.ErrInvalidProposal)
	}
	for _, block := range msg.Content {
		if text, ok := block.AsAny().(anthropic.TextBlock); ok {
			return decodeProposal(text.Text)
		}
	}
	return learning.Proposal{}, fmt.Errorf("%w: the answer held no text", learning.ErrInvalidProposal)
}

// classify sorts an SDK error into temporary (worth trying again) or
// unavailable (trying again cannot help).
func classify(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}

	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		switch code := apiErr.StatusCode; {
		case code == http.StatusRequestTimeout,
			code == http.StatusConflict,
			code == http.StatusTooManyRequests,
			code >= http.StatusInternalServerError:
			return fmt.Errorf("%w: status %d", learning.ErrAdvisorTemporary, code)
		default:
			// Rejected credentials, no access to the model, a malformed request.
			return fmt.Errorf("%w: status %d", learning.ErrAdvisorUnavailable, code)
		}
	}

	// No HTTP response. A network failure or a timed-out attempt may pass;
	// anything else, such as missing credentials, will not fix itself.
	var netErr net.Error
	if errors.As(err, &netErr) || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%w: %w", learning.ErrAdvisorTemporary, err)
	}
	return fmt.Errorf("%w: %w", learning.ErrAdvisorUnavailable, err)
}

type wireProposal struct {
	Requirements []wireRequirement `json:"requirements"`
}

type wireRequirement struct {
	SkillID      *int64  `json:"skill_id"`
	NewSkill     *string `json:"new_skill"`
	TargetLevel  int     `json:"target_level"`
	Reason       string  `json:"reason"`
	DoneWhen     string  `json:"done_when"`
	TransferNote *string `json:"transfer_note"`
}

func decodeProposal(text string) (learning.Proposal, error) {
	var wire wireProposal
	dec := json.NewDecoder(strings.NewReader(text))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wire); err != nil {
		return learning.Proposal{}, fmt.Errorf("%w: unreadable answer: %w", learning.ErrInvalidProposal, err)
	}

	p := learning.Proposal{Suggestions: make([]learning.Suggestion, len(wire.Requirements))}
	for i, w := range wire.Requirements {
		s := learning.Suggestion{
			Target:   learning.Level(w.TargetLevel),
			Reason:   w.Reason,
			DoneWhen: w.DoneWhen,
		}
		if w.SkillID != nil {
			s.SkillID = *w.SkillID
		}
		if w.NewSkill != nil {
			s.NewSkill = *w.NewSkill
		}
		if w.TransferNote != nil {
			s.TransferNote = *w.TransferNote
		}
		p.Suggestions[i] = s
	}
	return p, nil
}

func nullable(kind string) []string { return []string{kind, "null"} }

var proposalSchema = map[string]any{
	"type":                 "object",
	"additionalProperties": false,
	"required":             []string{"requirements"},
	"properties": map[string]any{
		"requirements": map[string]any{
			"type":        "array",
			"description": "The skills the goal requires, in the order they should be learned.",
			"items": map[string]any{
				"type":                 "object",
				"additionalProperties": false,
				"required":             []string{"skill_id", "new_skill", "target_level", "reason", "done_when", "transfer_note"},
				"properties": map[string]any{
					"skill_id": map[string]any{
						"type":        nullable("integer"),
						"description": "ID of a skill from the catalog. Null only when the skill is not in the catalog.",
					},
					"new_skill": map[string]any{
						"type":        nullable("string"),
						"description": "Name of a skill that is not in the catalog. Null when skill_id is set.",
					},
					"target_level": map[string]any{
						"type":        "integer",
						"enum":        []int{1, 2, 3, 4},
						"description": "Level the goal needs: 1 Novice, 2 Working, 3 Proficient, 4 Expert.",
					},
					"reason": map[string]any{
						"type":        "string",
						"description": "One sentence on why the goal needs this skill and why it sits at this point in the order.",
					},
					"done_when": map[string]any{
						"type":        "string",
						"description": "A concrete, checkable outcome showing the target level was reached.",
					},
					"transfer_note": map[string]any{
						"type":        nullable("string"),
						"description": "How the person's existing experience may help with this skill, or null.",
					},
				},
			},
		},
	},
}
