package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/donbytyqi/skillpath/internal/learning"
)

// suggestTimeout bounds how long "Suggest a plan" may keep the user waiting,
// retries included. A typical answer takes about 15 seconds.
const suggestTimeout = 60 * time.Second

// adviceFailure tells the goal page that asking the advisor did not work.
type adviceFailure struct {
	// Retryable is false when asking again cannot help.
	Retryable bool
}

type goalPage struct {
	base
	Goal    learning.Goal
	HasPlan bool
	Failure *adviceFailure
}

func (s *Server) showGoal(w http.ResponseWriter, r *http.Request, u learning.User) error {
	plan, err := s.store.ActivePlan(r.Context(), u.ID)
	if err != nil && !errors.Is(err, learning.ErrNotFound) {
		return err
	}
	hasPlan := err == nil
	b, err := s.userBase(r, u)
	if err != nil {
		return err
	}
	return s.render(w, http.StatusOK, "goal", goalPage{base: b, Goal: plan.Goal, HasPlan: hasPlan})
}

func (s *Server) submitGoal(w http.ResponseWriter, r *http.Request, u learning.User) error {
	goal := learning.Goal{
		Kind: learning.GoalKind(r.FormValue("kind")),
		Text: formText(r, "text", maxTextLen),
	}
	if !goal.Kind.Valid() {
		return errBadInput("Choose whether the goal is a role, a project or a new stack.")
	}
	if goal.Text == "" {
		return errBadInput("Describe the goal.")
	}

	if r.FormValue("action") == "manual" {
		if err := s.store.SaveDraft(r.Context(), u.ID, goal, learning.SourceManual, nil, learning.OriginUser); err != nil {
			return err
		}
		return redirect(w, r, userPath(u, "/draft"))
	}
	return s.suggestPlan(w, r, u, goal)
}

// suggestPlan asks the advisor for a draft. Whatever goes wrong, the active
// plan is left as it was and the user is offered a way forward.
func (s *Server) suggestPlan(w http.ResponseWriter, r *http.Request, u learning.User, goal learning.Goal) error {
	ctx := r.Context()
	catalog, err := s.store.Catalog(ctx)
	if err != nil {
		return err
	}
	profile, err := s.store.Profile(ctx, u.ID)
	if err != nil {
		return err
	}

	// The advisor gets its own deadline so a slow answer cannot hold the page
	// for minutes. Store calls keep the request's context.
	adviceCtx, cancel := context.WithTimeout(ctx, suggestTimeout)
	defer cancel()
	suggestions, err := learning.Suggest(adviceCtx, s.advisor, learning.AdviceRequest{
		Goal:       goal,
		Background: u.Background,
		Profile:    profile,
		Catalog:    catalog,
	})
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		s.log.WarnContext(ctx, "advisor request failed", "user", u.ID, "err", err)
		b, baseErr := s.userBase(r, u)
		if baseErr != nil {
			return baseErr
		}
		_, planErr := s.store.ActivePlan(ctx, u.ID)
		if planErr != nil && !errors.Is(planErr, learning.ErrNotFound) {
			return planErr
		}
		return s.render(w, http.StatusServiceUnavailable, "goal", goalPage{
			base:    b,
			Goal:    goal,
			HasPlan: planErr == nil,
			Failure: &adviceFailure{Retryable: !errors.Is(err, learning.ErrAdvisorUnavailable)},
		})
	}

	if err := s.store.SaveDraft(ctx, u.ID, goal, learning.SourceAI, suggestions, learning.OriginAI); err != nil {
		return err
	}
	return redirect(w, r, userPath(u, "/draft"))
}

type changeRow struct {
	learning.Change
	Skill learning.Skill
}

type draftPage struct {
	base
	Plan         learning.Plan
	Rows         []requirementRow
	Progress     learning.Progress
	AISuggested  int
	ReplacesPlan bool
	Changes      []changeRow
	Catalog      []learning.Skill
}

func (s *Server) showDraft(w http.ResponseWriter, r *http.Request, u learning.User) error {
	ctx := r.Context()
	draft, err := s.store.DraftPlan(ctx, u.ID)
	if errors.Is(err, learning.ErrNotFound) {
		return redirect(w, r, userPath(u, "/goal"))
	}
	if err != nil {
		return err
	}
	catalog, err := s.store.Catalog(ctx)
	if err != nil {
		return err
	}
	profile, err := s.store.Profile(ctx, u.ID)
	if err != nil {
		return err
	}

	page := draftPage{
		base:    newBase(r, &u),
		Plan:    draft,
		Rows:    requirementRows(draft.Requirements, catalog, levelsOf(profile)),
		Catalog: catalog.Skills(),
	}
	page.Progress = learning.Summarize(learning.Assess(draft.Requirements, levelsOf(profile)))
	for _, row := range page.Rows {
		if row.Skill.Origin == learning.OriginAI {
			page.AISuggested++
		}
	}

	active, err := s.store.ActivePlan(ctx, u.ID)
	switch {
	case errors.Is(err, learning.ErrNotFound):
	case err != nil:
		return err
	default:
		page.ReplacesPlan = true
		for _, c := range learning.Compare(active.Requirements, draft.Requirements) {
			skill, _ := catalog.Skill(c.SkillID)
			page.Changes = append(page.Changes, changeRow{Change: c, Skill: skill})
		}
	}
	return s.render(w, http.StatusOK, "draft", page)
}

// editActivePlan opens the active plan for review as a draft.
func (s *Server) editActivePlan(w http.ResponseWriter, r *http.Request, u learning.User) error {
	ctx := r.Context()
	active, err := s.store.ActivePlan(ctx, u.ID)
	if err != nil {
		return err
	}
	suggestions := make([]learning.Suggestion, len(active.Requirements))
	for i, req := range active.Requirements {
		suggestions[i] = learning.Suggestion{
			SkillID:      req.SkillID,
			Target:       req.Target,
			Reason:       req.Reason,
			DoneWhen:     req.DoneWhen,
			TransferNote: req.TransferNote,
		}
	}
	if err := s.store.SaveDraft(ctx, u.ID, active.Goal, active.Source, suggestions, learning.OriginUser); err != nil {
		return err
	}
	return redirect(w, r, userPath(u, "/draft"))
}

// changeDraft loads the draft's requirements, applies edit and saves them.
func (s *Server) changeDraft(w http.ResponseWriter, r *http.Request, u learning.User, edit func([]learning.Requirement) []learning.Requirement) error {
	ctx := r.Context()
	draft, err := s.store.DraftPlan(ctx, u.ID)
	if err != nil {
		return err
	}
	if err := s.store.SetDraftRequirements(ctx, u.ID, edit(draft.Requirements)); err != nil {
		return err
	}
	return redirect(w, r, userPath(u, "/draft"))
}

func (s *Server) addDraftSkill(w http.ResponseWriter, r *http.Request, u learning.User) error {
	target, err := formLevel(r, "target")
	if err != nil {
		return err
	}
	skill, err := s.formSkill(r)
	if err != nil {
		return err
	}
	return s.changeDraft(w, r, u, func(reqs []learning.Requirement) []learning.Requirement {
		req := learning.Requirement{SkillID: skill.ID}
		if i := slices.IndexFunc(reqs, func(r learning.Requirement) bool { return r.SkillID == skill.ID }); i >= 0 {
			req = reqs[i]
		}
		req.Target = target
		return learning.With(reqs, req)
	})
}

func (s *Server) updateDraftSkill(w http.ResponseWriter, r *http.Request, u learning.User) error {
	skillID, err := pathID(r, "skill")
	if err != nil {
		return err
	}
	target, err := formLevel(r, "target")
	if err != nil {
		return err
	}
	doneWhen := formText(r, "done_when", maxTextLen)
	return s.changeDraft(w, r, u, func(reqs []learning.Requirement) []learning.Requirement {
		i := slices.IndexFunc(reqs, func(r learning.Requirement) bool { return r.SkillID == skillID })
		if i < 0 {
			return reqs
		}
		req := reqs[i]
		req.Target = target
		req.DoneWhen = doneWhen
		return learning.With(reqs, req)
	})
}

func (s *Server) removeDraftSkill(w http.ResponseWriter, r *http.Request, u learning.User) error {
	skillID, err := pathID(r, "skill")
	if err != nil {
		return err
	}
	return s.changeDraft(w, r, u, func(reqs []learning.Requirement) []learning.Requirement {
		return learning.Without(reqs, skillID)
	})
}

func (s *Server) moveDraftSkill(w http.ResponseWriter, r *http.Request, u learning.User) error {
	skillID, err := pathID(r, "skill")
	if err != nil {
		return err
	}
	delta := 1
	if r.FormValue("direction") == "up" {
		delta = -1
	}
	return s.changeDraft(w, r, u, func(reqs []learning.Requirement) []learning.Requirement {
		return learning.Moved(reqs, skillID, delta)
	})
}

func (s *Server) acceptDraft(w http.ResponseWriter, r *http.Request, u learning.User) error {
	ctx := r.Context()
	draft, err := s.store.DraftPlan(ctx, u.ID)
	if err != nil {
		return err
	}
	if len(draft.Requirements) == 0 {
		return redirectWithNotice(w, r, userPath(u, "/draft"), "Add at least one skill before accepting the plan.")
	}
	if err := s.store.AcceptDraft(ctx, u.ID); err != nil {
		return err
	}
	return redirectWithNotice(w, r, userPath(u, "/path"), "Plan accepted.")
}

func (s *Server) discardDraft(w http.ResponseWriter, r *http.Request, u learning.User) error {
	ctx := r.Context()
	if err := s.store.DiscardDraft(ctx, u.ID); err != nil {
		return err
	}
	if _, err := s.store.ActivePlan(ctx, u.ID); err == nil {
		return redirectWithNotice(w, r, userPath(u, "/path"), "Draft discarded. Your plan is unchanged.")
	}
	return redirect(w, r, userPath(u, "/goal"))
}

type pathPage struct {
	base
	Plan            learning.Plan
	Rows            []requirementRow
	Progress        learning.Progress
	ProgressPercent int
}

func (s *Server) showPath(w http.ResponseWriter, r *http.Request, u learning.User) error {
	ctx := r.Context()
	plan, err := s.store.ActivePlan(ctx, u.ID)
	if errors.Is(err, learning.ErrNotFound) {
		return redirect(w, r, userPath(u, "/draft"))
	}
	if err != nil {
		return err
	}
	catalog, err := s.store.Catalog(ctx)
	if err != nil {
		return err
	}
	profile, err := s.store.Profile(ctx, u.ID)
	if err != nil {
		return err
	}

	levels := levelsOf(profile)
	b, err := s.userBase(r, u)
	if err != nil {
		return err
	}
	page := pathPage{
		base:     b,
		Plan:     plan,
		Rows:     requirementRows(plan.Requirements, catalog, levels),
		Progress: learning.Summarize(learning.Assess(plan.Requirements, levels)),
	}
	if page.Progress.Total > 0 {
		page.ProgressPercent = page.Progress.Met * 100 / page.Progress.Total
	}
	return s.render(w, http.StatusOK, "path", page)
}

// reachTarget completes a step. There is no separate "done" state: the step
// is met because the profile level is raised to the requirement's target.
func (s *Server) reachTarget(w http.ResponseWriter, r *http.Request, u learning.User) error {
	ctx := r.Context()
	skillID, err := pathID(r, "skill")
	if err != nil {
		return err
	}
	plan, err := s.store.ActivePlan(ctx, u.ID)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(plan.Requirements, func(r learning.Requirement) bool { return r.SkillID == skillID })
	if i < 0 {
		return fmt.Errorf("skill %d in the plan of user %d: %w", skillID, u.ID, learning.ErrNotFound)
	}
	target := plan.Requirements[i].Target

	profile, err := s.store.Profile(ctx, u.ID)
	if err != nil {
		return err
	}
	if levelsOf(profile)[skillID] >= target {
		return redirect(w, r, userPath(u, "/path"))
	}
	if err := s.store.SetLevel(ctx, u.ID, skillID, target); err != nil {
		return err
	}
	return redirectWithNotice(w, r, userPath(u, "/path"), fmt.Sprintf("Level raised to %s.", target))
}
