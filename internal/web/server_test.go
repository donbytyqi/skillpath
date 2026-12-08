package web

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"github.com/donbytyqi/skillpath/internal/learning"
	"github.com/donbytyqi/skillpath/internal/sqlite"
)

const (
	golang int64 = 52
	docker int64 = 13
)

type fakeAdvisor struct {
	proposal learning.Proposal
	err      error
	calls    int
}

func (a *fakeAdvisor) Propose(context.Context, learning.AdviceRequest) (learning.Proposal, error) {
	a.calls++
	return a.proposal, a.err
}

type app struct {
	t       *testing.T
	url     string
	store   *sqlite.Store
	advisor *fakeAdvisor
	user    learning.User
}

func newApp(t *testing.T) *app {
	t.Helper()
	ctx := context.Background()

	store, err := sqlite.Open(ctx, filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("opening store: %v", err)
	}
	t.Cleanup(func() { store.Close() })
	err = store.SeedTaxonomy(ctx, []learning.Skill{
		{ID: golang, Name: "Golang", Origin: learning.OriginTaxonomy},
		{ID: docker, Name: "Docker", Origin: learning.OriginTaxonomy},
	})
	if err != nil {
		t.Fatalf("seeding: %v", err)
	}
	user, err := store.CreateUser(ctx, "Maya")
	if err != nil {
		t.Fatalf("creating user: %v", err)
	}

	advisor := &fakeAdvisor{}
	server, err := NewServer(store, advisor, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}
	ts := httptest.NewServer(server.Routes())
	t.Cleanup(ts.Close)
	return &app{t: t, url: ts.URL, store: store, advisor: advisor, user: user}
}

// post submits a form, follows redirects and returns the final status and body.
func (a *app) post(path string, form url.Values) (int, string) {
	a.t.Helper()
	resp, err := http.PostForm(a.url+fmt.Sprintf("/users/%d", a.user.ID)+path, form)
	if err != nil {
		a.t.Fatalf("POST %s: %v", path, err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		a.t.Fatalf("reading response: %v", err)
	}
	return resp.StatusCode, string(body)
}

func (a *app) level(skillID int64) learning.Level {
	a.t.Helper()
	profile, err := a.store.Profile(context.Background(), a.user.ID)
	if err != nil {
		a.t.Fatalf("Profile: %v", err)
	}
	return levelsOf(profile)[skillID]
}

func goalForm(action string) url.Values {
	return url.Values{"kind": {"role"}, "text": {"Go backend developer"}, "action": {action}}
}

func TestSuggestedPlanIsADraftUntilAccepted(t *testing.T) {
	a := newApp(t)
	ctx := context.Background()
	a.advisor.proposal = learning.Proposal{Suggestions: []learning.Suggestion{
		{SkillID: golang, Target: learning.Working, Reason: "the core language", DoneWhen: "ship a service"},
		{NewSkill: "Go concurrency", Target: learning.Novice, DoneWhen: "write a worker pool"},
	}}

	status, body := a.post("/goal", goalForm("suggest"))
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	for _, want := range []string{"Review plan", "the core language", "Go concurrency", "AI suggestion"} {
		if !strings.Contains(body, want) {
			t.Errorf("draft page does not show %q", want)
		}
	}
	if _, err := a.store.ActivePlan(ctx, a.user.ID); err == nil {
		t.Fatal("a suggested plan became active without being accepted")
	}

	if status, _ := a.post("/draft/accept", nil); status != http.StatusOK {
		t.Fatalf("accept status = %d, want 200", status)
	}
	plan, err := a.store.ActivePlan(ctx, a.user.ID)
	if err != nil {
		t.Fatalf("ActivePlan: %v", err)
	}
	if len(plan.Requirements) != 2 || plan.Source != learning.SourceAI {
		t.Errorf("active plan = %+v, want 2 requirements from the AI", plan)
	}
}

func TestAdvisorFailureKeepsThePlanAndOffersAWayForward(t *testing.T) {
	tests := []struct {
		name      string
		err       error
		proposal  learning.Proposal
		wantText  string
		wantRetry bool
		wantCalls int
	}{
		{
			name:      "temporary failure can be retried",
			err:       fmt.Errorf("%w: timeout", learning.ErrAdvisorTemporary),
			wantText:  "The AI didn't respond",
			wantRetry: true,
			wantCalls: 1,
		},
		{
			name:      "permanent failure cannot",
			err:       fmt.Errorf("%w: no key", learning.ErrAdvisorUnavailable),
			wantText:  "AI suggestions are unavailable",
			wantRetry: false,
			wantCalls: 1,
		},
		{
			name:      "rejected output is asked for again, then treated as temporary",
			proposal:  learning.Proposal{Suggestions: []learning.Suggestion{{SkillID: 4242, Target: learning.Working}}},
			wantText:  "The AI didn't respond",
			wantRetry: true,
			wantCalls: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newApp(t)
			ctx := context.Background()

			a.post("/goal", goalForm("manual"))
			a.post("/draft/skills", url.Values{"name": {"Docker"}, "target": {"2"}})
			a.post("/draft/accept", nil)

			a.advisor.err = tt.err
			a.advisor.proposal = tt.proposal
			form := goalForm("suggest")
			form.Set("text", "Something else entirely")
			status, body := a.post("/goal", form)

			if status != http.StatusServiceUnavailable {
				t.Errorf("status = %d, want 503", status)
			}
			if !strings.Contains(body, tt.wantText) {
				t.Errorf("page does not show %q", tt.wantText)
			}
			if got := strings.Contains(body, "Try again"); got != tt.wantRetry {
				t.Errorf("offers Try again = %v, want %v", got, tt.wantRetry)
			}
			for _, want := range []string{"Build it myself", "Your current plan is unchanged", "Something else entirely"} {
				if !strings.Contains(body, want) {
					t.Errorf("page does not show %q", want)
				}
			}
			if a.advisor.calls != tt.wantCalls {
				t.Errorf("advisor called %d times, want %d", a.advisor.calls, tt.wantCalls)
			}

			plan, err := a.store.ActivePlan(ctx, a.user.ID)
			if err != nil {
				t.Fatalf("ActivePlan: %v", err)
			}
			if plan.Goal.Text != "Go backend developer" || len(plan.Requirements) != 1 {
				t.Errorf("active plan changed by a failed request: %+v", plan)
			}
			if _, err := a.store.DraftPlan(ctx, a.user.ID); err == nil {
				t.Error("a failed request left a draft behind")
			}
		})
	}
}

func TestReachingATargetRaisesTheProfileLevel(t *testing.T) {
	a := newApp(t)

	a.post("/goal", goalForm("manual"))
	a.post("/draft/skills", url.Values{"name": {"golang"}, "target": {"2"}})
	a.post("/draft/skills", url.Values{"name": {"Docker"}, "target": {"1"}})
	a.post("/draft/accept", nil)

	_, body := a.post(fmt.Sprintf("/path/%d/reach", golang), nil)
	if got := a.level(golang); got != learning.Working {
		t.Fatalf("Golang level = %v, want Working", got)
	}
	if !strings.Contains(body, "1 of 2") {
		t.Error("path does not show 1 of 2 requirements met")
	}

	// A plan that asks for more reopens the step; nothing stays "done".
	a.post("/draft/edit", nil)
	a.post(fmt.Sprintf("/draft/skills/%d", golang), url.Values{"target": {"3"}})
	_, body = a.post("/draft/accept", nil)
	if !strings.Contains(body, "0 of 2") {
		t.Error("raising the target did not reopen the step")
	}
	if !strings.Contains(body, "Working → Proficient") {
		t.Error("the reopened step does not show Working → Proficient")
	}

	// Reaching a target never lowers a level that is already higher.
	if err := a.store.SetLevel(context.Background(), a.user.ID, docker, learning.Expert); err != nil {
		t.Fatalf("SetLevel: %v", err)
	}
	a.post(fmt.Sprintf("/path/%d/reach", docker), nil)
	if got := a.level(docker); got != learning.Expert {
		t.Errorf("Docker level = %v, want Expert kept", got)
	}
}

func TestBadInput(t *testing.T) {
	a := newApp(t)
	tests := []struct {
		name string
		path string
		form url.Values
		want int
	}{
		{"goal without text", "/goal", url.Values{"kind": {"role"}, "action": {"manual"}}, http.StatusBadRequest},
		{"goal with unknown kind", "/goal", url.Values{"kind": {"hobby"}, "text": {"x"}}, http.StatusBadRequest},
		{"skill with level out of range", "/skills", url.Values{"name": {"Golang"}, "level": {"7"}}, http.StatusBadRequest},
		{"skill with negative years", "/skills", url.Values{"name": {"Golang"}, "level": {"2"}, "years": {"-1"}}, http.StatusBadRequest},
		{"accept without a draft", "/draft/accept", nil, http.StatusNotFound},
		{"reach without a plan", "/path/52/reach", nil, http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if status, _ := a.post(tt.path, tt.form); status != tt.want {
				t.Errorf("status = %d, want %d", status, tt.want)
			}
		})
	}
}

func TestBadInputReturnsToTheFormWithTheMessage(t *testing.T) {
	a := newApp(t)
	page := a.url + fmt.Sprintf("/users/%d", a.user.ID)

	req, err := http.NewRequest(http.MethodPost, page+"/skills", strings.NewReader(url.Values{"name": {"Golang"}, "level": {"7"}}.Encode()))
	if err != nil {
		t.Fatalf("building request: %v", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Referer", page+"?notice=old")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusOK || resp.Request.URL.Path != fmt.Sprintf("/users/%d", a.user.ID) {
		t.Fatalf("landed on %s with status %d, want the profile page", resp.Request.URL, resp.StatusCode)
	}
	if !strings.Contains(string(body), "Choose a level from Novice to Expert.") {
		t.Error("the profile page does not show why the input was rejected")
	}
}

func TestCrossSiteFormPostIsRejected(t *testing.T) {
	a := newApp(t)

	req, err := http.NewRequest(http.MethodPost, a.url+"/users", strings.NewReader(url.Values{"name": {"Mallory"}}.Encode()))
	if err != nil {
		t.Fatalf("building request: %v", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Origin", "https://elsewhere.example")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("status = %d, want 403", resp.StatusCode)
	}
	users, err := a.store.Users(context.Background())
	if err != nil {
		t.Fatalf("Users: %v", err)
	}
	if len(users) != 1 {
		t.Errorf("a cross-site post created a profile: %d users", len(users))
	}
}

func TestPendingDraftIsLinkedFromOtherPages(t *testing.T) {
	a := newApp(t)
	a.post("/goal", goalForm("manual"))

	resp, err := http.Get(a.url + fmt.Sprintf("/users/%d", a.user.ID))
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "You have a draft plan waiting") {
		t.Error("the profile page does not point to the waiting draft")
	}
}
