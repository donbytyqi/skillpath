package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/donbytyqi/skillpath/internal/learning"
)

// suggestTimeout bounds how long building a roadmap may keep the user
// waiting, retries included. A typical answer takes about 20 seconds.
const suggestTimeout = 120 * time.Second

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
	// Question is set when the advisor needs the goal clarified first.
	Question *learning.Question
	// Clarification is an answer already given, kept for a retry.
	Clarification string
}

func (s *Server) goalPage(r *http.Request, u learning.User, goal learning.Goal) (goalPage, error) {
	b, err := s.userBase(r, u)
	if err != nil {
		return goalPage{}, err
	}
	plan, err := s.store.ActivePlan(r.Context(), u.ID)
	if err != nil && !errors.Is(err, learning.ErrNotFound) {
		return goalPage{}, err
	}
	page := goalPage{base: b, Goal: goal, HasPlan: err == nil}
	if goal.Text == "" {
		page.Goal = plan.Goal
	}
	return page, nil
}

func (s *Server) showGoal(w http.ResponseWriter, r *http.Request, u learning.User) error {
	page, err := s.goalPage(r, u, learning.Goal{})
	if err != nil {
		return err
	}
	return s.render(w, http.StatusOK, "goal", page)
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
		draft := learning.Draft{Goal: goal, Source: learning.SourceManual}
		if err := s.store.SaveDraft(r.Context(), u.ID, draft, learning.OriginUser); err != nil {
			return err
		}
		return redirect(w, r, userPath(u, "/draft"))
	}

	// An answer in the person's own words wins over a picked option.
	clarification := formText(r, "own", maxTextLen)
	if clarification == "" {
		clarification = formText(r, "option", maxTextLen)
	}
	return s.suggestPlan(w, r, u, goal, clarification)
}

// suggestPlan asks the advisor for a draft. Whatever goes wrong, the active
// plan is left as it was and the user is offered a way forward.
func (s *Server) suggestPlan(w http.ResponseWriter, r *http.Request, u learning.User, goal learning.Goal, clarification string) error {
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
	advice, err := learning.Suggest(adviceCtx, s.advisor, learning.AdviceRequest{
		Goal:          goal,
		Clarification: clarification,
		Background:    u.Background,
		Profile:       profile,
		Catalog:       catalog,
	})
	if err != nil && ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || advice.Question != nil {
		page, pageErr := s.goalPage(r, u, goal)
		if pageErr != nil {
			return pageErr
		}
		page.Clarification = clarification
		if err == nil {
			page.Question = advice.Question
			return s.render(w, http.StatusOK, "goal", page)
		}
		s.log.WarnContext(ctx, "advisor request failed", "user", u.ID, "err", err)
		page.Failure = &adviceFailure{Retryable: !errors.Is(err, learning.ErrAdvisorUnavailable)}
		return s.render(w, http.StatusServiceUnavailable, "goal", page)
	}

	draft := learning.Draft{
		Goal:           goal,
		Interpretation: advice.Interpretation,
		Source:         learning.SourceAI,
		Suggestions:    advice.Suggestions,
	}
	if err := s.store.SaveDraft(ctx, u.ID, draft, learning.OriginAI); err != nil {
		return err
	}
	return redirect(w, r, userPath(u, "/draft"))
}

// draftRow is a draft requirement and how it differs from the active plan.
type draftRow struct {
	requirementRow
	// Change is empty when there is no active plan to compare with.
	Change    learning.ChangeKind
	OldTarget learning.Level
}

type draftPage struct {
	base
	Plan         learning.Plan
	Rows         []draftRow
	Dropped      []learning.Skill
	ReplacesPlan bool
	Milestones   int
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
		base:       newBase(r, &u),
		Plan:       draft,
		Milestones: milestoneCount(draft.Requirements),
		Catalog:    catalog.Skills(),
	}
	for _, row := range requirementRows(draft.Requirements, catalog, levelsOf(profile)) {
		page.Rows = append(page.Rows, draftRow{requirementRow: row})
	}

	active, err := s.store.ActivePlan(ctx, u.ID)
	switch {
	case errors.Is(err, learning.ErrNotFound):
	case err != nil:
		return err
	default:
		page.ReplacesPlan = true
		// Compare lists the draft's requirements in order, then the dropped.
		for i, c := range learning.Compare(active.Requirements, draft.Requirements) {
			if i < len(page.Rows) {
				page.Rows[i].Change, page.Rows[i].OldTarget = c.Kind, c.OldTarget
				continue
			}
			skill, _ := catalog.Skill(c.SkillID)
			page.Dropped = append(page.Dropped, skill)
		}
	}
	return s.render(w, http.StatusOK, "draft", page)
}

// editActivePlan opens the active plan for review as a draft.
func (s *Server) editActivePlan(w http.ResponseWriter, r *http.Request, u learning.User) error {
	ctx := r.Context()
	// A draft that is already waiting is opened, not overwritten.
	if _, err := s.store.DraftPlan(ctx, u.ID); err == nil {
		return redirect(w, r, userPath(u, "/draft"))
	} else if !errors.Is(err, learning.ErrNotFound) {
		return err
	}
	active, err := s.store.ActivePlan(ctx, u.ID)
	if err != nil {
		return err
	}
	draft := learning.Draft{
		Goal:           active.Goal,
		Interpretation: active.Interpretation,
		Source:         active.Source,
		Suggestions:    make([]learning.Suggestion, len(active.Requirements)),
	}
	for i, req := range active.Requirements {
		draft.Suggestions[i] = learning.Suggestion{
			SkillID:      req.SkillID,
			Target:       req.Target,
			Reason:       req.Reason,
			TransferNote: req.TransferNote,
			Milestones:   req.Milestones,
		}
	}
	if err := s.store.SaveDraft(ctx, u.ID, draft, learning.OriginUser); err != nil {
		return err
	}
	return redirect(w, r, userPath(u, "/draft"))
}

// updateDraft handles the review form. The whole draft is one form, so every
// button first saves what the person changed in any row and then does its own
// thing: nothing typed is lost by pressing Accept.
func (s *Server) updateDraft(w http.ResponseWriter, r *http.Request, u learning.User) error {
	ctx := r.Context()
	action := r.FormValue("action")
	if action == "discard" {
		return s.discardDraft(w, r, u)
	}

	draft, err := s.store.DraftPlan(ctx, u.ID)
	if err != nil {
		return err
	}
	reqs, err := editedRequirements(r, draft.Requirements)
	if err != nil {
		return err
	}
	if name := formText(r, "new_name", maxNameLen); name != "" {
		if reqs, err = s.withNewSkill(r, reqs, name); err != nil {
			return err
		}
	}
	if verb, id, ok := strings.Cut(action, "-"); ok {
		skillID, _ := strconv.ParseInt(id, 10, 64)
		switch verb {
		case "remove":
			reqs = learning.Without(reqs, skillID)
		case "up":
			reqs = learning.Moved(reqs, skillID, -1)
		case "down":
			reqs = learning.Moved(reqs, skillID, 1)
		}
	}
	if err := s.store.SetDraftRequirements(ctx, u.ID, reqs); err != nil {
		return err
	}

	if action != "accept" {
		return redirect(w, r, userPath(u, "/draft"))
	}
	if len(reqs) == 0 {
		return errBadInput("Add at least one skill before accepting the roadmap.")
	}
	if err := s.store.AcceptDraft(ctx, u.ID); err != nil {
		return err
	}
	return redirectWithNotice(w, r, userPath(u, "/path"), "Roadmap accepted.")
}

// editedRequirements applies the review form's rows to the draft: their
// order, each target and, for a step the plan does not describe, the optional
// outcome. Requirements the form does not list keep their place at the end.
func editedRequirements(r *http.Request, current []learning.Requirement) ([]learning.Requirement, error) {
	byID := make(map[int64]learning.Requirement, len(current))
	for _, req := range current {
		byID[req.SkillID] = req
	}

	out := make([]learning.Requirement, 0, len(current))
	for _, v := range r.PostForm["skill"] {
		id, _ := strconv.ParseInt(v, 10, 64)
		req, ok := byID[id]
		if !ok {
			continue
		}
		delete(byID, id)

		target, err := formLevel(r, fmt.Sprintf("target_%d", id))
		if err != nil {
			return nil, err
		}
		req.Target = target
		if !req.Described() {
			outcome := req.Outcome()
			if field := fmt.Sprintf("done_%d", id); r.PostForm.Has(field) {
				outcome = formText(r, field, maxTextLen)
			}
			req = req.WithOutcome(outcome)
		}
		out = append(out, req)
	}
	for _, req := range current {
		if _, unlisted := byID[req.SkillID]; unlisted {
			out = append(out, req)
		}
	}
	return out, nil
}

// withNewSkill adds the skill named in the form's "add" row, or retargets it
// if the draft already has it.
func (s *Server) withNewSkill(r *http.Request, reqs []learning.Requirement, name string) ([]learning.Requirement, error) {
	target, err := formLevel(r, "new_target")
	if err != nil {
		return nil, err
	}
	skill, err := s.namedSkill(r.Context(), "", name)
	if err != nil {
		return nil, err
	}
	req := learning.Requirement{SkillID: skill.ID}
	if i := slices.IndexFunc(reqs, func(r learning.Requirement) bool { return r.SkillID == skill.ID }); i >= 0 {
		req = reqs[i]
	}
	req.Target = target
	return learning.With(reqs, req), nil
}

func (s *Server) discardDraft(w http.ResponseWriter, r *http.Request, u learning.User) error {
	ctx := r.Context()
	if err := s.store.DiscardDraft(ctx, u.ID); err != nil {
		return err
	}
	if _, err := s.store.ActivePlan(ctx, u.ID); err == nil {
		return redirectWithNotice(w, r, userPath(u, "/path"), "Draft discarded. Your roadmap is unchanged.")
	}
	return redirect(w, r, userPath(u, "/goal"))
}

type pathPage struct {
	base
	// HasPlan is false until a roadmap has been accepted.
	HasPlan    bool
	Plan       learning.Plan
	Rows       []requirementRow
	Progress   learning.Progress
	Milestones int
	// Reached counts the milestones at or below the person's levels, and
	// Percent is its share of Milestones: the bar moves with every milestone,
	// not only when a whole step is finished.
	Reached int
	Percent int
	// Complete is set when every requirement is met.
	Complete bool
}

func (s *Server) showPath(w http.ResponseWriter, r *http.Request, u learning.User) error {
	ctx := r.Context()
	b, err := s.userBase(r, u)
	if err != nil {
		return err
	}
	plan, err := s.store.ActivePlan(ctx, u.ID)
	if errors.Is(err, learning.ErrNotFound) {
		return s.render(w, http.StatusOK, "path", pathPage{base: b})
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
	page := pathPage{
		base:       b,
		HasPlan:    true,
		Plan:       plan,
		Rows:       requirementRows(plan.Requirements, catalog, levels),
		Progress:   learning.Summarize(learning.Assess(plan.Requirements, levels)),
		Milestones: milestoneCount(plan.Requirements),
	}
	for _, row := range page.Rows {
		page.Reached += int(min(row.Current, row.Target))
	}
	if page.Milestones > 0 {
		page.Percent = page.Reached * 100 / page.Milestones
	}
	page.Complete = page.Progress.Total > 0 && page.Progress.Met == page.Progress.Total
	return s.render(w, http.StatusOK, "path", page)
}

func percentOf(p learning.Progress) int {
	if p.Total == 0 {
		return 0
	}
	return p.Met * 100 / p.Total
}

// reachMilestone records that a milestone was reached. There is no separate
// "done" state: the profile level is raised to the milestone's level, and the
// roadmap follows from the profile.
func (s *Server) reachMilestone(w http.ResponseWriter, r *http.Request, u learning.User) error {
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
	profile, err := s.store.Profile(ctx, u.ID)
	if err != nil {
		return err
	}
	current := levelsOf(profile)[skillID]

	// The form names the level it showed, so sending it twice raises the
	// level once. A level at or below the current one changes nothing.
	level, err := formLevel(r, "level")
	if err != nil {
		return err
	}
	if level <= current || level > plan.Requirements[i].Target {
		return redirect(w, r, userPath(u, "/path"))
	}
	if err := s.store.SetLevel(ctx, u.ID, skillID, level); err != nil {
		return err
	}
	catalog, err := s.store.Catalog(ctx)
	if err != nil {
		return err
	}
	skill, _ := catalog.Skill(skillID)
	return redirectWithNotice(w, r, userPath(u, "/path"), fmt.Sprintf("%s is now at %s.", skill.Name, level))
}
