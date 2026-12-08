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
	attemptTimeout = 60 * time.Second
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
			Effort: anthropic.OutputConfigEffortLow,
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
	Question       *wireQuestion     `json:"question"`
	Interpretation string            `json:"interpretation"`
	Requirements   []wireRequirement `json:"requirements"`
}

type wireQuestion struct {
	Text    string `json:"text"`
	Options []struct {
		Title  string `json:"title"`
		Detail string `json:"detail"`
	} `json:"options"`
}

type wireRequirement struct {
	SkillID      *int64          `json:"skill_id"`
	NewSkill     *string         `json:"new_skill"`
	TargetLevel  int             `json:"target_level"`
	Reason       string          `json:"reason"`
	TransferNote *string         `json:"transfer_note"`
	Milestones   []wireMilestone `json:"milestones"`
}

type wireMilestone struct {
	Level      int    `json:"level"`
	DoneWhen   string `json:"done_when"`
	Activities []struct {
		Kind string `json:"kind"`
		Text string `json:"text"`
	} `json:"activities"`
}

func decodeProposal(text string) (learning.Proposal, error) {
	var wire wireProposal
	dec := json.NewDecoder(strings.NewReader(text))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wire); err != nil {
		return learning.Proposal{}, fmt.Errorf("%w: unreadable answer: %w", learning.ErrInvalidProposal, err)
	}

	p := learning.Proposal{Interpretation: wire.Interpretation}
	if q := wire.Question; q != nil {
		p.Question = &learning.Question{Text: q.Text}
		for _, o := range q.Options {
			p.Question.Options = append(p.Question.Options, learning.Option{Title: o.Title, Detail: o.Detail})
		}
	}
	for _, w := range wire.Requirements {
		s := learning.Suggestion{
			Target: learning.Level(w.TargetLevel),
			Reason: w.Reason,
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
		for _, wm := range w.Milestones {
			m := learning.Milestone{Level: learning.Level(wm.Level), DoneWhen: wm.DoneWhen}
			for _, a := range wm.Activities {
				m.Activities = append(m.Activities, learning.Activity{Kind: learning.ActivityKind(a.Kind), Text: a.Text})
			}
			s.Milestones = append(s.Milestones, m)
		}
		p.Suggestions = append(p.Suggestions, s)
	}
	return p, nil
}

// proposalSchema is kept as JSON text because field order matters and a Go
// map is sent with its keys sorted. The model writes fields in schema order,
// so each decision comes before what depends on it: the question before the
// plan, the skill before its target, the target before its milestones. With
// the keys sorted, live answers left early fields empty and spilled their
// text into later ones.
var proposalSchema = map[string]any{
	"type":                 "object",
	"additionalProperties": false,
	"required":             []string{"question", "interpretation", "requirements"},
	"properties":           json.RawMessage(proposalProperties),
}

const proposalProperties = `{
	"question": {
		"description": "Null unless the goal must be clarified before it can be planned.",
		"anyOf": [
			{"type": "null"},
			{
				"type": "object",
				"additionalProperties": false,
				"required": ["text", "options"],
				"properties": {
					"text": {
						"type": "string",
						"description": "One short question to the person."
					},
					"options": {
						"type": "array",
						"description": "Two to four distinct readings of the goal.",
						"items": {
							"type": "object",
							"additionalProperties": false,
							"required": ["title", "detail"],
							"properties": {
								"title": {"type": "string", "description": "The reading in a few words."},
								"detail": {"type": "string", "description": "What that work consists of, in under ten words."}
							}
						}
					}
				}
			}
		]
	},
	"interpretation": {
		"type": "string",
		"description": "How the goal was read, in one short phrase that completes 'Planned for: '. Empty when a question is asked."
	},
	"requirements": {
		"type": "array",
		"description": "The skills the goal requires, in the order they should be learned. Empty when a question is asked.",
		"items": {
			"type": "object",
			"additionalProperties": false,
			"required": ["skill_id", "new_skill", "target_level", "reason", "transfer_note", "milestones"],
			"properties": {
				"skill_id": {
					"type": ["integer", "null"],
					"description": "ID of a skill from the catalog. Null only when the skill is not in the catalog."
				},
				"new_skill": {
					"type": ["string", "null"],
					"description": "Name of a skill that is not in the catalog. Null when skill_id is set."
				},
				"target_level": {
					"type": "integer",
					"enum": [1, 2, 3, 4],
					"description": "Level the goal needs: 1 Novice, 2 Working, 3 Proficient, 4 Expert."
				},
				"reason": {
					"type": "string",
					"description": "One short sentence on why the goal needs this skill."
				},
				"transfer_note": {
					"type": ["string", "null"],
					"description": "A direct, specific carry-over from the person's experience, or null. Null for most skills."
				},
				"milestones": {
					"type": "array",
					"description": "One entry per level from the level above the person's current one up to target_level, lowest first.",
					"items": {
						"type": "object",
						"additionalProperties": false,
						"required": ["level", "done_when", "activities"],
						"properties": {
							"level": {"type": "integer", "enum": [1, 2, 3, 4]},
							"done_when": {
								"type": "string",
								"description": "A concrete, checkable outcome showing this level was reached."
							},
							"activities": {
								"type": "array",
								"description": "Two or three ways to get to this level.",
								"items": {
									"type": "object",
									"additionalProperties": false,
									"required": ["kind", "text"],
									"properties": {
										"kind": {"type": "string", "enum": ["build", "practise", "read"]},
										"text": {"type": "string", "description": "What to build, practise or read, in under fifteen words."}
									}
								}
							}
						}
					}
				}
			}
		}
	}
}`
