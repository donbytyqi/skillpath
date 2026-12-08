package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/donbytyqi/skillpath/internal/learning"
)

const (
	statusDraft  = "draft"
	statusActive = "active"
)

// ActivePlan returns the plan a user is working through, or
// learning.ErrNotFound.
func (s *Store) ActivePlan(ctx context.Context, userID int64) (learning.Plan, error) {
	return s.plan(ctx, userID, statusActive)
}

// DraftPlan returns the plan a user is reviewing, or learning.ErrNotFound.
func (s *Store) DraftPlan(ctx context.Context, userID int64) (learning.Plan, error) {
	return s.plan(ctx, userID, statusDraft)
}

func (s *Store) plan(ctx context.Context, userID int64, status string) (learning.Plan, error) {
	var (
		id   int64
		plan learning.Plan
	)
	err := s.db.QueryRowContext(ctx, `
		SELECT id, goal_kind, goal_text, interpretation, source FROM plans WHERE user_id = ? AND status = ?`, userID, status).
		Scan(&id, &plan.Goal.Kind, &plan.Goal.Text, &plan.Interpretation, &plan.Source)
	if errors.Is(err, sql.ErrNoRows) {
		return learning.Plan{}, fmt.Errorf("%s plan for user %d: %w", status, userID, learning.ErrNotFound)
	}
	if err != nil {
		return learning.Plan{}, fmt.Errorf("loading %s plan: %w", status, err)
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT skill_id, target_level, reason, transfer_note, milestones
		FROM requirements WHERE plan_id = ? ORDER BY position`, id)
	if err != nil {
		return learning.Plan{}, fmt.Errorf("querying requirements: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var (
			r          learning.Requirement
			milestones string
		)
		if err := rows.Scan(&r.SkillID, &r.Target, &r.Reason, &r.TransferNote, &milestones); err != nil {
			return learning.Plan{}, fmt.Errorf("scanning requirement: %w", err)
		}
		if r.Milestones, err = decodeMilestones(milestones); err != nil {
			return learning.Plan{}, fmt.Errorf("milestones of skill %d: %w", r.SkillID, err)
		}
		plan.Requirements = append(plan.Requirements, r)
	}
	if err := rows.Err(); err != nil {
		return learning.Plan{}, fmt.Errorf("reading requirements: %w", err)
	}
	return plan, nil
}

// SaveDraft replaces a user's draft with one built from d's suggestions, in
// order. A suggestion that names a new skill adds that skill to the catalog
// with newSkillOrigin. The active plan is not touched.
func (s *Store) SaveDraft(ctx context.Context, userID int64, d learning.Draft, newSkillOrigin learning.Origin) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := deleteDraft(ctx, tx, userID); err != nil {
			return err
		}
		var planID int64
		err := tx.QueryRowContext(ctx, `
			INSERT INTO plans (user_id, status, goal_kind, goal_text, interpretation, source) VALUES (?, ?, ?, ?, ?, ?)
			RETURNING id`, userID, statusDraft, d.Goal.Kind, d.Goal.Text, d.Interpretation, d.Source).Scan(&planID)
		if err != nil {
			return fmt.Errorf("creating draft: %w", err)
		}

		reqs := make([]learning.Requirement, 0, len(d.Suggestions))
		for _, sg := range d.Suggestions {
			if sg.SkillID == 0 {
				sk, err := ensureSkill(ctx, tx, sg.NewSkill, newSkillOrigin)
				if err != nil {
					return err
				}
				sg.SkillID = sk.ID
			}
			reqs = append(reqs, learning.Requirement{
				SkillID:      sg.SkillID,
				Target:       sg.Target,
				Reason:       sg.Reason,
				TransferNote: sg.TransferNote,
				Milestones:   sg.Milestones,
			})
		}
		if err := insertRequirements(ctx, tx, planID, reqs); err != nil {
			return err
		}
		// Pruning comes last: the new draft may refer to a skill that only the
		// replaced draft was keeping in the catalog.
		return pruneSuggestedSkills(ctx, tx)
	})
}

// SetDraftRequirements replaces the requirements of a user's draft, in order.
// It returns learning.ErrNotFound if the user has no draft.
func (s *Store) SetDraftRequirements(ctx context.Context, userID int64, reqs []learning.Requirement) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		draftID, err := planID(ctx, tx, userID, statusDraft)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM requirements WHERE plan_id = ?`, draftID); err != nil {
			return fmt.Errorf("clearing requirements: %w", err)
		}
		return insertRequirements(ctx, tx, draftID, reqs)
	})
}

// AcceptDraft makes a user's draft their active plan, replacing the previous
// one and removing AI-suggested skills that only the previous one used. It
// returns learning.ErrNotFound if the user has no draft.
func (s *Store) AcceptDraft(ctx context.Context, userID int64) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		draftID, err := planID(ctx, tx, userID, statusDraft)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM plans WHERE user_id = ? AND status = ?`, userID, statusActive); err != nil {
			return fmt.Errorf("removing previous plan: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE plans SET status = ? WHERE id = ?`, statusActive, draftID); err != nil {
			return fmt.Errorf("activating draft: %w", err)
		}
		return pruneSuggestedSkills(ctx, tx)
	})
}

// DiscardDraft deletes a user's draft, if any, along with AI-suggested skills
// that nothing refers to any more.
func (s *Store) DiscardDraft(ctx context.Context, userID int64) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := deleteDraft(ctx, tx, userID); err != nil {
			return err
		}
		return pruneSuggestedSkills(ctx, tx)
	})
}

func deleteDraft(ctx context.Context, tx *sql.Tx, userID int64) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM plans WHERE user_id = ? AND status = ?`, userID, statusDraft); err != nil {
		return fmt.Errorf("deleting draft: %w", err)
	}
	return nil
}

func pruneSuggestedSkills(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, `
		DELETE FROM skills
		WHERE origin = ?
		  AND id NOT IN (SELECT skill_id FROM requirements)
		  AND id NOT IN (SELECT skill_id FROM profile_skills)`, learning.OriginAI)
	if err != nil {
		return fmt.Errorf("removing unused suggested skills: %w", err)
	}
	return nil
}

func planID(ctx context.Context, tx *sql.Tx, userID int64, status string) (int64, error) {
	var id int64
	err := tx.QueryRowContext(ctx, `SELECT id FROM plans WHERE user_id = ? AND status = ?`, userID, status).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, fmt.Errorf("%s plan for user %d: %w", status, userID, learning.ErrNotFound)
	}
	if err != nil {
		return 0, fmt.Errorf("finding %s plan: %w", status, err)
	}
	return id, nil
}

func insertRequirements(ctx context.Context, tx *sql.Tx, planID int64, reqs []learning.Requirement) error {
	for i, r := range reqs {
		milestones, err := encodeMilestones(r.Milestones)
		if err != nil {
			return fmt.Errorf("milestones of skill %d: %w", r.SkillID, err)
		}
		_, err = tx.ExecContext(ctx, `
			INSERT INTO requirements (plan_id, skill_id, position, target_level, reason, transfer_note, milestones)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			planID, r.SkillID, i, r.Target, r.Reason, r.TransferNote, milestones)
		if err != nil {
			return fmt.Errorf("saving requirement for skill %d: %w", r.SkillID, err)
		}
	}
	return nil
}

// storedMilestone and storedActivity are the JSON form of a milestone.
type storedMilestone struct {
	Level      learning.Level   `json:"level"`
	DoneWhen   string           `json:"done_when"`
	Activities []storedActivity `json:"activities"`
}

type storedActivity struct {
	Kind learning.ActivityKind `json:"kind"`
	Text string                `json:"text"`
}

func encodeMilestones(ms []learning.Milestone) (string, error) {
	stored := make([]storedMilestone, len(ms))
	for i, m := range ms {
		stored[i] = storedMilestone{Level: m.Level, DoneWhen: m.DoneWhen, Activities: make([]storedActivity, len(m.Activities))}
		for j, a := range m.Activities {
			stored[i].Activities[j] = storedActivity(a)
		}
	}
	b, err := json.Marshal(stored)
	return string(b), err
}

func decodeMilestones(text string) ([]learning.Milestone, error) {
	var stored []storedMilestone
	if err := json.Unmarshal([]byte(text), &stored); err != nil {
		return nil, err
	}
	if len(stored) == 0 {
		return nil, nil
	}
	ms := make([]learning.Milestone, len(stored))
	for i, m := range stored {
		ms[i] = learning.Milestone{Level: m.Level, DoneWhen: m.DoneWhen}
		for _, a := range m.Activities {
			ms[i].Activities = append(ms[i].Activities, learning.Activity(a))
		}
	}
	return ms, nil
}
