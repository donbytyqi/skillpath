package sqlite

import (
	"context"
	"database/sql"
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
		SELECT id, goal_kind, goal_text, source FROM plans WHERE user_id = ? AND status = ?`, userID, status).
		Scan(&id, &plan.Goal.Kind, &plan.Goal.Text, &plan.Source)
	if errors.Is(err, sql.ErrNoRows) {
		return learning.Plan{}, fmt.Errorf("%s plan for user %d: %w", status, userID, learning.ErrNotFound)
	}
	if err != nil {
		return learning.Plan{}, fmt.Errorf("loading %s plan: %w", status, err)
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT skill_id, target_level, reason, done_when, transfer_note
		FROM requirements WHERE plan_id = ? ORDER BY position`, id)
	if err != nil {
		return learning.Plan{}, fmt.Errorf("querying requirements: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var r learning.Requirement
		if err := rows.Scan(&r.SkillID, &r.Target, &r.Reason, &r.DoneWhen, &r.TransferNote); err != nil {
			return learning.Plan{}, fmt.Errorf("scanning requirement: %w", err)
		}
		plan.Requirements = append(plan.Requirements, r)
	}
	if err := rows.Err(); err != nil {
		return learning.Plan{}, fmt.Errorf("reading requirements: %w", err)
	}
	return plan, nil
}

// SaveDraft replaces a user's draft with one built from suggestions, in order.
// A suggestion that names a new skill adds that skill to the catalog with
// newSkillOrigin. The active plan is not touched.
func (s *Store) SaveDraft(ctx context.Context, userID int64, goal learning.Goal, source learning.Source, suggestions []learning.Suggestion, newSkillOrigin learning.Origin) error {
	return s.inTx(ctx, func(tx *sql.Tx) error {
		if err := deleteDraft(ctx, tx, userID); err != nil {
			return err
		}
		var planID int64
		err := tx.QueryRowContext(ctx, `
			INSERT INTO plans (user_id, status, goal_kind, goal_text, source) VALUES (?, ?, ?, ?, ?)
			RETURNING id`, userID, statusDraft, goal.Kind, goal.Text, source).Scan(&planID)
		if err != nil {
			return fmt.Errorf("creating draft: %w", err)
		}

		reqs := make([]learning.Requirement, 0, len(suggestions))
		for _, sg := range suggestions {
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
				DoneWhen:     sg.DoneWhen,
				TransferNote: sg.TransferNote,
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
		_, err := tx.ExecContext(ctx, `
			INSERT INTO requirements (plan_id, skill_id, position, target_level, reason, done_when, transfer_note)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			planID, r.SkillID, i, r.Target, r.Reason, r.DoneWhen, r.TransferNote)
		if err != nil {
			return fmt.Errorf("saving requirement for skill %d: %w", r.SkillID, err)
		}
	}
	return nil
}
