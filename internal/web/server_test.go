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
	"slices"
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
	last     learning.AdviceRequest
}

func (a *fakeAdvisor) Propose(_ context.Context, req learning.AdviceRequest) (learning.Proposal, error) {
	a.calls++
	a.last = req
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

// described returns AI-style milestones for each of the given levels.
func described(levels ...learning.Level) []learning.Milestone {
	out := make([]learning.Milestone, len(levels))
	for i, l := range levels {
		out[i] = learning.Milestone{
			Level:      l,
			DoneWhen:   fmt.Sprintf("outcome for %s", l),
			Activities: []learning.Activity{{Kind: learning.ActivityBuild, Text: fmt.Sprintf("project for %s", l)}},
		}
	}
	return out
}

func addStep(name, target string) url.Values {
	return url.Values{"action": {"save"}, "new_name": {name}, "new_target": {target}}
}

var accept = url.Values{"action": {"accept"}}

func TestSuggestedPlanIsADraftUntilAccepted(t *testing.T) {
	a := newApp(t)
	ctx := context.Background()
	a.advisor.proposal = learning.Proposal{
		Interpretation: "backend services, not tooling",
		Suggestions: []learning.Suggestion{
			{SkillID: golang, Target: learning.Working, Reason: "the core language", Milestones: described(learning.Novice, learning.Working)},
			{NewSkill: "Go concurrency", Target: learning.Novice, Milestones: described(learning.Novice)},
		},
	}

	status, body := a.post("/goal", goalForm("suggest"))
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	// The review shows what will be learned and how, before anything is accepted.
	for _, want := range []string{"Draft roadmap", "Planned for", "backend services, not tooling", "the core language", "Go concurrency", "AI suggestion", "outcome for Working", "project for Novice"} {
		if !strings.Contains(body, want) {
			t.Errorf("draft page does not show %q", want)
		}
	}
	if _, err := a.store.ActivePlan(ctx, a.user.ID); err == nil {
		t.Fatal("a suggested plan became active without being accepted")
	}

	status, body = a.post("/draft", accept)
	if status != http.StatusOK {
		t.Fatalf("accept status = %d, want 200", status)
	}
	plan, err := a.store.ActivePlan(ctx, a.user.ID)
	if err != nil {
		t.Fatalf("ActivePlan: %v", err)
	}
	if len(plan.Requirements) != 2 || plan.Source != learning.SourceAI {
		t.Errorf("active plan = %+v, want 2 requirements from the AI", plan)
	}
	// The roadmap opens on the first milestone, not the whole gap.
	for _, want := range []string{"Current step", "outcome for Novice", "project for Novice", "I've reached Novice"} {
		if !strings.Contains(body, want) {
			t.Errorf("roadmap does not show %q", want)
		}
	}
}

func TestUnclearGoalIsAskedAboutOnce(t *testing.T) {
	a := newApp(t)
	ctx := context.Background()
	question := &learning.Question{Text: "Which role do you mean?", Options: []learning.Option{
		{Title: "ML engineer", Detail: "ships models"},
		{Title: "Research engineer", Detail: "runs experiments"},
	}}
	a.advisor.proposal = learning.Proposal{Question: question}

	status, body := a.post("/goal", goalForm("suggest"))
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200", status)
	}
	for _, want := range []string{"Which role do you mean?", "ML engineer", "runs experiments", "Go backend developer"} {
		if !strings.Contains(body, want) {
			t.Errorf("goal page does not show %q", want)
		}
	}
	if _, err := a.store.DraftPlan(ctx, a.user.ID); err == nil {
		t.Fatal("a question left a draft behind")
	}

	a.advisor.proposal = learning.Proposal{Suggestions: []learning.Suggestion{
		{SkillID: golang, Target: learning.Novice, Milestones: described(learning.Novice)},
	}}
	form := goalForm("suggest")
	form.Set("option", "ML engineer: ships models")
	a.post("/goal", form)
	if got := a.advisor.last.Clarification; got != "ML engineer: ships models" {
		t.Errorf("advisor was given clarification %q, want the picked option", got)
	}
	if _, err := a.store.DraftPlan(ctx, a.user.ID); err != nil {
		t.Errorf("no draft after the question was answered: %v", err)
	}

	// An answer in the person's own words wins over the picked option, and a
	// second question is not accepted as an answer.
	a.advisor.proposal = learning.Proposal{Question: question}
	form.Set("own", "Applied ML on mobile")
	status, body = a.post("/goal", form)
	if got := a.advisor.last.Clarification; got != "Applied ML on mobile" {
		t.Errorf("advisor was given clarification %q, want the person's own words", got)
	}
	if status != http.StatusServiceUnavailable || !strings.Contains(body, "The AI planner didn't answer") {
		t.Errorf("a second question gave status %d; want the failure page", status)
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
			wantText:  "The AI planner didn't answer",
			wantRetry: true,
			wantCalls: 1,
		},
		{
			name:      "permanent failure cannot",
			err:       fmt.Errorf("%w: no key", learning.ErrAdvisorUnavailable),
			wantText:  "AI planning isn't available",
			wantRetry: false,
			wantCalls: 1,
		},
		{
			name:      "rejected output is asked for again, then treated as temporary",
			proposal:  learning.Proposal{Suggestions: []learning.Suggestion{{SkillID: 4242, Target: learning.Working}}},
			wantText:  "The AI planner didn't answer",
			wantRetry: true,
			wantCalls: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newApp(t)
			ctx := context.Background()

			a.post("/goal", goalForm("manual"))
			a.post("/draft", addStep("Docker", "2"))
			a.post("/draft", accept)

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
			for _, want := range []string{"Plan it myself", "current roadmap is untouched", "Something else entirely"} {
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

func TestReviewFormSavesEveryRowWhateverButtonIsPressed(t *testing.T) {
	a := newApp(t)
	ctx := context.Background()
	a.advisor.proposal = learning.Proposal{Suggestions: []learning.Suggestion{
		{SkillID: golang, Target: learning.Proficient, Milestones: described(learning.Novice, learning.Working, learning.Proficient)},
	}}
	a.post("/goal", goalForm("suggest"))
	a.post("/draft", addStep("Docker", "2"))

	// One submit: Docker first with an outcome, Golang lowered, then accept.
	a.post("/draft", url.Values{
		"action":                         {"accept"},
		"skill":                          {fmt.Sprint(docker), fmt.Sprint(golang)},
		fmt.Sprintf("target_%d", docker): {"1"},
		fmt.Sprintf("done_%d", docker):   {" run a container "},
		fmt.Sprintf("target_%d", golang): {"2"},
		"new_name":                       {"Kubernetes"},
		"new_target":                     {"1"},
	})

	plan, err := a.store.ActivePlan(ctx, a.user.ID)
	if err != nil {
		t.Fatalf("ActivePlan: %v", err)
	}
	if len(plan.Requirements) != 3 {
		t.Fatalf("plan has %d requirements, want Docker, Golang and Kubernetes", len(plan.Requirements))
	}
	first, second := plan.Requirements[0], plan.Requirements[1]
	if first.SkillID != docker || first.Target != learning.Novice {
		t.Errorf("first requirement = %+v, want Docker at Novice", first)
	}
	if got := first.Milestone(learning.Novice).DoneWhen; got != "run a container" {
		t.Errorf("Docker outcome = %q, want the one typed in", got)
	}
	if second.SkillID != golang || second.Target != learning.Working || len(second.Path()) != 2 {
		t.Errorf("second requirement = %+v, want Golang at Working with a two-milestone path", second)
	}

	// An empty roadmap cannot be accepted.
	a.post("/goal", goalForm("manual"))
	a.post("/draft", accept)
	if active, _ := a.store.ActivePlan(ctx, a.user.ID); len(active.Requirements) != 3 {
		t.Error("an empty draft replaced the roadmap")
	}
}

func TestReachingAMilestoneRaisesTheProfileLevelOneStep(t *testing.T) {
	a := newApp(t)
	reach := func(skill int64, level string) (int, string) {
		return a.post(fmt.Sprintf("/path/%d/reach", skill), url.Values{"level": {level}})
	}

	a.post("/goal", goalForm("manual"))
	a.post("/draft", addStep("golang", "2"))
	a.post("/draft", addStep("Docker", "1"))
	a.post("/draft", accept)

	_, body := reach(golang, "1")
	if got := a.level(golang); got != learning.Novice {
		t.Fatalf("Golang level = %v, want Novice after the first milestone", got)
	}
	if !strings.Contains(body, "<b>0</b> of 2 steps") || !strings.Contains(body, "I've reached Working") {
		t.Error("the step is not shown as still open with Working next")
	}
	// Sending the same milestone twice changes nothing.
	reach(golang, "1")
	if got := a.level(golang); got != learning.Novice {
		t.Fatalf("Golang level = %v after a repeated submit, want Novice", got)
	}
	// Nor does a level beyond the target.
	reach(golang, "4")
	if got := a.level(golang); got != learning.Novice {
		t.Fatalf("Golang level = %v after asking for more than the target, want Novice", got)
	}
	_, body = reach(golang, "2")
	if !strings.Contains(body, "<b>1</b> of 2 steps") {
		t.Error("roadmap does not show 1 of 2 steps reached")
	}

	// A plan that asks for more reopens the step; nothing stays "done".
	a.post("/draft/edit", nil)
	_, body = a.post("/draft", url.Values{
		"action": {"accept"}, "skill": {fmt.Sprint(golang)}, fmt.Sprintf("target_%d", golang): {"3"},
	})
	if !strings.Contains(body, "<b>0</b> of 2 steps") || !strings.Contains(body, "I've reached Proficient") {
		t.Error("raising the target did not reopen the step")
	}

	// Reaching a milestone never lowers a level that is already higher.
	if err := a.store.SetLevel(context.Background(), a.user.ID, docker, learning.Expert); err != nil {
		t.Fatalf("SetLevel: %v", err)
	}
	reach(docker, "1")
	if got := a.level(docker); got != learning.Expert {
		t.Errorf("Docker level = %v, want Expert kept", got)
	}

	_, body = reach(golang, "3")
	if !strings.Contains(body, "Goal reached") {
		t.Error("the roadmap does not celebrate a reached goal")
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
		{"skill with years that are not a number", "/skills", url.Values{"name": {"Golang"}, "level": {"2"}, "years": {"NaN"}}, http.StatusBadRequest},
		{"skill name spanning lines", "/skills", url.Values{"name": {"Go\nlang"}, "level": {"2"}}, http.StatusBadRequest},
		{"form too large", "/background", url.Values{"background": {strings.Repeat("x", maxFormBytes+1)}}, http.StatusRequestEntityTooLarge},
		{"accept without a draft", "/draft", accept, http.StatusNotFound},
		{"reach without a level", "/path/52/reach", nil, http.StatusNotFound},
		{"reach without a plan", "/path/52/reach", url.Values{"level": {"1"}}, http.StatusNotFound},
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
	if !strings.Contains(string(body), "You have a draft roadmap waiting") {
		t.Error("the profile page does not point to the waiting draft")
	}
}

func TestBadInputNeverRedirectsOffSite(t *testing.T) {
	a := newApp(t)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	for _, referer := range []string{a.url + "//evil.example/x", a.url + `/\evil.example/x`, "mailto:someone"} {
		req, err := http.NewRequest(http.MethodPost, a.url+fmt.Sprintf("/users/%d/skills", a.user.ID), strings.NewReader("name=Golang&level=7"))
		if err != nil {
			t.Fatalf("building request: %v", err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Referer", referer)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatalf("POST: %v", err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("Referer %q: status = %d with Location %q, want 400 and no redirect", referer, resp.StatusCode, resp.Header.Get("Location"))
		}
	}
}

func TestEditRoadmapOpensAWaitingDraftInsteadOfReplacingIt(t *testing.T) {
	a := newApp(t)
	ctx := context.Background()
	a.post("/goal", goalForm("manual"))
	a.post("/draft", addStep("Docker", "2"))
	a.post("/draft", accept)

	a.advisor.proposal = learning.Proposal{Suggestions: []learning.Suggestion{
		{NewSkill: "Go concurrency", Target: learning.Novice, Milestones: described(learning.Novice)},
	}}
	form := goalForm("suggest")
	form.Set("text", "A new goal")
	a.post("/goal", form)

	_, body := a.post("/draft/edit", nil)
	if !strings.Contains(body, "Go concurrency") {
		t.Error("Edit roadmap did not open the waiting draft")
	}
	draft, err := a.store.DraftPlan(ctx, a.user.ID)
	if err != nil || draft.Goal.Text != "A new goal" {
		t.Errorf("draft = %+v, %v; want the AI draft kept", draft, err)
	}
}

func TestReviewRowsCanBeMovedAndRemoved(t *testing.T) {
	a := newApp(t)
	a.post("/goal", goalForm("manual"))
	a.post("/draft", addStep("golang", "2"))
	a.post("/draft", addStep("Docker", "2"))
	rows := url.Values{"skill": {fmt.Sprint(golang), fmt.Sprint(docker)}, fmt.Sprintf("target_%d", golang): {"2"}, fmt.Sprintf("target_%d", docker): {"2"}}

	order := func() []int64 {
		t.Helper()
		draft, err := a.store.DraftPlan(context.Background(), a.user.ID)
		if err != nil {
			t.Fatalf("DraftPlan: %v", err)
		}
		ids := make([]int64, len(draft.Requirements))
		for i, r := range draft.Requirements {
			ids[i] = r.SkillID
		}
		return ids
	}

	rows.Set("action", fmt.Sprintf("up-%d", docker))
	a.post("/draft", rows)
	if got := order(); !slices.Equal(got, []int64{docker, golang}) {
		t.Fatalf("after moving Docker up the order is %v", got)
	}
	rows.Set("action", fmt.Sprintf("remove-%d", golang))
	a.post("/draft", rows)
	if got := order(); !slices.Equal(got, []int64{docker}) {
		t.Fatalf("after removing Golang the draft holds %v", got)
	}
	// A row with a level that does not exist is refused and nothing changes.
	rows.Set(fmt.Sprintf("target_%d", docker), "9")
	rows.Set("action", fmt.Sprintf("remove-%d", docker))
	if status, _ := a.post("/draft", rows); status != http.StatusBadRequest {
		t.Errorf("status = %d for a target of 9, want 400", status)
	}
	if got := order(); !slices.Equal(got, []int64{docker}) {
		t.Errorf("a refused form changed the draft to %v", got)
	}
}

func TestReviewKeepsWhatALoweredTargetHides(t *testing.T) {
	a := newApp(t)
	a.advisor.proposal = learning.Proposal{Suggestions: []learning.Suggestion{
		{SkillID: golang, Target: learning.Proficient, Milestones: described(learning.Novice, learning.Working, learning.Proficient)},
	}}
	a.post("/goal", goalForm("suggest"))

	target := fmt.Sprintf("target_%d", golang)
	a.post("/draft", url.Values{"action": {"save"}, "skill": {fmt.Sprint(golang)}, target: {"2"}})
	_, body := a.post("/draft", url.Values{"action": {"save"}, "skill": {fmt.Sprint(golang)}, target: {"3"}})
	if !strings.Contains(body, "outcome for Proficient") {
		t.Error("lowering a target and raising it again lost the Proficient milestone")
	}
}

func TestManualOutcomeShowsOnTheCurrentStepAndFollowsTheTarget(t *testing.T) {
	a := newApp(t)
	a.post("/goal", goalForm("manual"))
	a.post("/draft", addStep("Docker", "3"))
	row := url.Values{"skill": {fmt.Sprint(docker)}, fmt.Sprintf("target_%d", docker): {"3"}}
	row.Set(fmt.Sprintf("done_%d", docker), "ship a compose stack")
	row.Set("action", "accept")

	_, body := a.post("/draft", row)
	if !strings.Contains(body, "ship a compose stack") || !strings.Contains(body, "I've reached Novice") {
		t.Error("the roadmap does not show the outcome while the first milestone is open")
	}

	// A met step shows no outcome field; raising its target must not drop the text.
	if err := a.store.SetLevel(context.Background(), a.user.ID, docker, learning.Proficient); err != nil {
		t.Fatalf("SetLevel: %v", err)
	}
	a.post("/draft/edit", nil)
	_, body = a.post("/draft", url.Values{"action": {"accept"}, "skill": {fmt.Sprint(docker)}, fmt.Sprintf("target_%d", docker): {"4"}})
	if !strings.Contains(body, "ship a compose stack") || !strings.Contains(body, "I've reached Expert") {
		t.Error("raising the target of a met step lost its outcome")
	}
}

func TestLocalOnlyRefusesAnotherSitesHost(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	tests := []struct {
		host string
		want int
	}{
		{"localhost:8080", http.StatusOK},
		{"127.0.0.1:8080", http.StatusOK},
		{"[::1]:8080", http.StatusOK},
		{"localhost", http.StatusOK},
		{"evil.example:8080", http.StatusForbidden},
		{"localhost.evil.example:8080", http.StatusForbidden},
		{"192.168.1.20:8080", http.StatusForbidden},
		{"", http.StatusForbidden},
	}
	for _, tt := range tests {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.Host = tt.host
		rec := httptest.NewRecorder()
		LocalOnly(ok).ServeHTTP(rec, req)
		if rec.Code != tt.want {
			t.Errorf("Host %q: status = %d, want %d", tt.host, rec.Code, tt.want)
		}
	}
}

func TestPagesCannotBeFramedByOtherSites(t *testing.T) {
	a := newApp(t)
	resp, err := http.Get(a.url + "/")
	if err != nil {
		t.Fatalf("GET: %v", err)
	}
	defer resp.Body.Close()
	if csp := resp.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Errorf("Content-Security-Policy = %q, want it to forbid framing", csp)
	}
	if got := resp.Header.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
}

func TestBadInputRedirectKeepsControlCharactersEscaped(t *testing.T) {
	a := newApp(t)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	req, err := http.NewRequest(http.MethodPost, a.url+fmt.Sprintf("/users/%d/skills", a.user.ID), strings.NewReader("name=Golang&level=7"))
	if err != nil {
		t.Fatalf("building request: %v", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// Browsers drop a raw tab, which would leave "//evil.example".
	req.Header.Set("Referer", a.url+"/%09/evil.example/x")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST: %v", err)
	}
	resp.Body.Close()
	if loc := resp.Header.Get("Location"); strings.ContainsAny(loc, "\t\n\r") || !strings.HasPrefix(loc, "/%09/") {
		t.Errorf("Location = %q, want the tab kept escaped", loc)
	}
}
