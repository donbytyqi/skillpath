package advisor

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/donbytyqi/skillpath/internal/learning"
)

func request(t *testing.T) learning.AdviceRequest {
	t.Helper()
	swift := learning.Skill{ID: 100000, Name: "Swift", Origin: learning.OriginUser}
	catalog, err := learning.NewCatalog([]learning.Skill{
		{ID: 52, Name: "Golang", Origin: learning.OriginTaxonomy},
		{ID: 13, Name: "Docker", Origin: learning.OriginTaxonomy},
		swift,
	})
	if err != nil {
		t.Fatalf("NewCatalog: %v", err)
	}
	return learning.AdviceRequest{
		Goal:       learning.Goal{Kind: learning.GoalRole, Text: "Go backend developer"},
		Background: "8 years of iOS",
		Profile:    []learning.ProfileSkill{{Skill: swift, Level: learning.Expert, Years: 8}},
		Catalog:    catalog,
	}
}

// messageJSON is a Messages API response whose text block holds answer.
func messageJSON(t *testing.T, stopReason, answer string) string {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"id":            "msg_test",
		"type":          "message",
		"role":          "assistant",
		"model":         DefaultModel,
		"content":       []map[string]any{{"type": "text", "text": answer}},
		"stop_reason":   stopReason,
		"stop_sequence": nil,
		"usage":         map[string]any{"input_tokens": 10, "output_tokens": 10},
	})
	if err != nil {
		t.Fatalf("encoding response: %v", err)
	}
	return string(body)
}

func errorJSON(kind string) string {
	return `{"type":"error","error":{"type":"` + kind + `","message":"test"}}`
}

// fakeAPI serves one canned response and counts the requests it receives.
func fakeAPI(t *testing.T, status int, body string) (*Client, *atomic.Int32, *atomic.Value) {
	t.Helper()
	var calls atomic.Int32
	var lastBody atomic.Value
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		sent, _ := io.ReadAll(r.Body)
		lastBody.Store(string(sent))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(ts.Close)
	return New("", option.WithBaseURL(ts.URL), option.WithAPIKey("test-key")), &calls, &lastBody
}

func TestProposeDecodesTheAnswer(t *testing.T) {
	const answer = `{"question":null,"interpretation":"backend services","requirements":[
		{"skill_id":52,"new_skill":null,"target_level":2,"reason":"core language","transfer_note":"Swift helps","milestones":[
			{"level":1,"done_when":"finish the tour","activities":[{"kind":"read","text":"the tour of Go"}]},
			{"level":2,"done_when":"ship a service","activities":[{"kind":"build","text":"a URL shortener"},{"kind":"practise","text":"table-driven tests"}]}
		]},
		{"skill_id":null,"new_skill":"Go concurrency","target_level":1,"reason":"goroutines","transfer_note":null,"milestones":[]}
	]}`
	client, calls, lastBody := fakeAPI(t, http.StatusOK, messageJSON(t, "end_turn", answer))

	got, err := client.Propose(context.Background(), request(t))
	if err != nil {
		t.Fatalf("Propose: %v", err)
	}
	want := learning.Proposal{
		Interpretation: "backend services",
		Suggestions: []learning.Suggestion{
			{SkillID: 52, Target: learning.Working, Reason: "core language", TransferNote: "Swift helps", Milestones: []learning.Milestone{
				{Level: learning.Novice, DoneWhen: "finish the tour", Activities: []learning.Activity{{Kind: learning.ActivityRead, Text: "the tour of Go"}}},
				{Level: learning.Working, DoneWhen: "ship a service", Activities: []learning.Activity{
					{Kind: learning.ActivityBuild, Text: "a URL shortener"},
					{Kind: learning.ActivityPractise, Text: "table-driven tests"},
				}},
			}},
			{NewSkill: "Go concurrency", Target: learning.Novice, Reason: "goroutines"},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("proposal =\n%+v\nwant\n%+v", got, want)
	}
	if calls.Load() != 1 {
		t.Errorf("API called %d times, want 1", calls.Load())
	}

	sent := lastBody.Load().(string)
	// The model fills fields in schema order: each must follow what it depends on.
	order := []string{`"question":`, `"interpretation":`, `"requirements":`, `"skill_id":`, `"new_skill":`, `"target_level":`, `"reason":`, `"transfer_note":`, `"milestones":`, `"level":`, `"done_when":`, `"activities":`}
	schema := sent[strings.Index(sent, `"output_config"`):]
	last := -1
	for _, field := range order {
		at := strings.Index(schema, field)
		if at < 0 {
			t.Fatalf("schema sent to the API lacks %s", field)
		}
		if at < last {
			t.Errorf("schema field %s is out of order", field)
		}
		last = at
	}
	for _, want := range []string{`"json_schema"`, `"model":"claude-opus-5-5"`, "Go backend developer", "52: Golang", "Swift (id 100000): level 4 Expert, 8 years"} {
		if !strings.Contains(sent, want) {
			t.Errorf("request does not contain %q", want)
		}
	}
}

func TestProposeClassifiesFailures(t *testing.T) {
	tests := []struct {
		name      string
		status    int
		body      string
		want      error
		wantCalls int32
	}{
		{"server error is temporary and retried once", http.StatusInternalServerError, errorJSON("api_error"), learning.ErrAdvisorTemporary, 2},
		{"overload is temporary and retried once", 529, errorJSON("overloaded_error"), learning.ErrAdvisorTemporary, 2},
		{"rate limit is temporary and retried once", http.StatusTooManyRequests, errorJSON("rate_limit_error"), learning.ErrAdvisorTemporary, 2},
		{"rejected key is permanent and not retried", http.StatusUnauthorized, errorJSON("authentication_error"), learning.ErrAdvisorUnavailable, 1},
		{"no access is permanent and not retried", http.StatusForbidden, errorJSON("permission_error"), learning.ErrAdvisorUnavailable, 1},
		{"bad request is permanent and not retried", http.StatusBadRequest, errorJSON("invalid_request_error"), learning.ErrAdvisorUnavailable, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, calls, _ := fakeAPI(t, tt.status, tt.body)
			_, err := client.Propose(context.Background(), request(t))
			if !errors.Is(err, tt.want) {
				t.Errorf("error = %v, want %v", err, tt.want)
			}
			if calls.Load() != tt.wantCalls {
				t.Errorf("API called %d times, want %d", calls.Load(), tt.wantCalls)
			}
		})
	}
}

func TestProposeDecodesAQuestion(t *testing.T) {
	const answer = `{"question":{"text":"Which role?","options":[
		{"title":"ML engineer","detail":"ships models"},
		{"title":"Research engineer","detail":"runs experiments"}
	]},"interpretation":"","requirements":[]}`
	client, _, lastBody := fakeAPI(t, http.StatusOK, messageJSON(t, "end_turn", answer))

	req := request(t)
	req.Clarification = "ML engineer: ships models"
	got, err := client.Propose(context.Background(), req)
	if err != nil {
		t.Fatalf("Propose: %v", err)
	}
	want := &learning.Question{Text: "Which role?", Options: []learning.Option{
		{Title: "ML engineer", Detail: "ships models"},
		{Title: "Research engineer", Detail: "runs experiments"},
	}}
	if !reflect.DeepEqual(got.Question, want) || got.Suggestions != nil {
		t.Errorf("proposal = %+v, want only the question %+v", got, want)
	}
	if sent := lastBody.Load().(string); !strings.Contains(sent, "the person answered: ML engineer: ships models") {
		t.Error("the request does not carry the person's answer to the earlier question")
	}
}

func TestProposeRejectsUnusableAnswers(t *testing.T) {
	tests := []struct {
		name       string
		stopReason string
		answer     string
		want       error
	}{
		{"not JSON", "end_turn", "Here is your plan!", learning.ErrInvalidProposal},
		{"wrong shape", "end_turn", `{"plan":[]}`, learning.ErrInvalidProposal},
		{"cut off", "max_tokens", `{"requirements":[{"skill_id":52`, learning.ErrInvalidProposal},
		{"refusal", "refusal", "", learning.ErrAdvisorUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client, _, _ := fakeAPI(t, http.StatusOK, messageJSON(t, tt.stopReason, tt.answer))
			_, err := client.Propose(context.Background(), request(t))
			if !errors.Is(err, tt.want) {
				t.Errorf("error = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestProposeTimeoutIsTemporary(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(ts.Close)
	t.Cleanup(func() { close(release) })

	client := New("", option.WithBaseURL(ts.URL), option.WithAPIKey("test-key"), option.WithRequestTimeout(50*time.Millisecond))
	_, err := client.Propose(context.Background(), request(t))
	if !errors.Is(err, learning.ErrAdvisorTemporary) {
		t.Errorf("error = %v, want ErrAdvisorTemporary", err)
	}
	if calls.Load() != 2 {
		t.Errorf("API called %d times, want 2", calls.Load())
	}
}

func TestProposeUnreachableIsTemporary(t *testing.T) {
	ts := httptest.NewServer(http.NotFoundHandler())
	url := ts.URL
	ts.Close()

	client := New("", option.WithBaseURL(url), option.WithAPIKey("test-key"))
	_, err := client.Propose(context.Background(), request(t))
	if !errors.Is(err, learning.ErrAdvisorTemporary) {
		t.Errorf("error = %v, want ErrAdvisorTemporary", err)
	}
}

func TestProposeCancelledIsNotAnAdvisorFailure(t *testing.T) {
	client, _, _ := fakeAPI(t, http.StatusOK, messageJSON(t, "end_turn", `{"requirements":[]}`))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := client.Propose(ctx, request(t))
	if !errors.Is(err, context.Canceled) {
		t.Errorf("error = %v, want context.Canceled", err)
	}
	if errors.Is(err, learning.ErrAdvisorTemporary) || errors.Is(err, learning.ErrAdvisorUnavailable) {
		t.Errorf("a cancelled request was reported as an advisor failure: %v", err)
	}
}

func TestProposeWithoutCredentialsIsPermanent(t *testing.T) {
	for _, name := range []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_PROFILE"} {
		t.Setenv(name, "")
	}
	// An empty home and config directory hide any stored sign-in.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())

	var calls atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	t.Cleanup(ts.Close)

	client := New("", option.WithBaseURL(ts.URL))
	_, err := client.Propose(context.Background(), request(t))
	if !errors.Is(err, learning.ErrAdvisorUnavailable) {
		t.Errorf("error = %v, want ErrAdvisorUnavailable", err)
	}
	if calls.Load() != 0 {
		t.Errorf("API called %d times without credentials, want 0", calls.Load())
	}
}
