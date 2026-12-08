package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/donbytyqi/skillpath/internal/learning"
)

const (
	maxNameLen = 80
	maxTextLen = 2000
)

func (s *Server) listUsers(w http.ResponseWriter, r *http.Request) error {
	users, err := s.store.Users(r.Context())
	if err != nil {
		return err
	}
	cards := make([]userCard, len(users))
	for i, u := range users {
		if cards[i], err = s.userCard(r.Context(), u); err != nil {
			return err
		}
	}
	return s.render(w, http.StatusOK, "users", struct {
		base
		Users []userCard
	}{newBase(r, nil), cards})
}

// userCard is a profile as the start page shows it.
type userCard struct {
	learning.User
	Goal     string
	Progress learning.Progress
	Percent  int
}

func (s *Server) userCard(ctx context.Context, u learning.User) (userCard, error) {
	card := userCard{User: u}
	plan, err := s.store.ActivePlan(ctx, u.ID)
	if errors.Is(err, learning.ErrNotFound) {
		return card, nil
	}
	if err != nil {
		return userCard{}, err
	}
	profile, err := s.store.Profile(ctx, u.ID)
	if err != nil {
		return userCard{}, err
	}
	card.Goal = plan.Goal.Text
	card.Progress = learning.Summarize(learning.Assess(plan.Requirements, levelsOf(profile)))
	card.Percent = percentOf(card.Progress)
	return card, nil
}

func (s *Server) createUser(w http.ResponseWriter, r *http.Request) error {
	name := formText(r, "name", maxNameLen)
	if name == "" {
		return errBadInput("Enter a name for the profile.")
	}
	u, err := s.store.CreateUser(r.Context(), name)
	if err != nil {
		return err
	}
	return redirect(w, r, userPath(u, ""))
}

func (s *Server) showProfile(w http.ResponseWriter, r *http.Request, u learning.User) error {
	ctx := r.Context()
	profile, err := s.store.Profile(ctx, u.ID)
	if err != nil {
		return err
	}
	catalog, err := s.store.Catalog(ctx)
	if err != nil {
		return err
	}
	b, err := s.userBase(r, u)
	if err != nil {
		return err
	}
	return s.render(w, http.StatusOK, "profile", struct {
		base
		Profile []learning.ProfileSkill
		Catalog []learning.Skill
	}{b, profile, catalog.Skills()})
}

func (s *Server) saveBackground(w http.ResponseWriter, r *http.Request, u learning.User) error {
	if err := s.store.SetBackground(r.Context(), u.ID, formText(r, "background", maxTextLen)); err != nil {
		return err
	}
	return redirectWithNotice(w, r, userPath(u, ""), "Background saved.")
}

// saveProfileSkill adds a skill to the profile or updates one already there.
// A skill is named by ID when the row exists and by name when it is new; a
// name that matches a catalog skill becomes that skill.
func (s *Server) saveProfileSkill(w http.ResponseWriter, r *http.Request, u learning.User) error {
	ctx := r.Context()
	level, err := formLevel(r, "level")
	if err != nil {
		return err
	}
	years := 0.0
	if v := r.FormValue("years"); v != "" {
		years, err = strconv.ParseFloat(v, 64)
		if err != nil || !(years >= 0 && years <= 80) {
			return errBadInput("Years must be a number from 0 to 80.")
		}
	}
	skill, err := s.namedSkill(ctx, r.FormValue("skill_id"), formText(r, "name", maxNameLen))
	if err != nil {
		return err
	}
	if err := s.store.SetProfileSkill(ctx, u.ID, skill.ID, level, years); err != nil {
		return err
	}
	return redirectWithNotice(w, r, userPath(u, ""), fmt.Sprintf("%s saved at %s.", skill.Name, level))
}

func (s *Server) removeProfileSkill(w http.ResponseWriter, r *http.Request, u learning.User) error {
	skillID, err := pathID(r, "skill")
	if err != nil {
		return err
	}
	if err := s.store.RemoveProfileSkill(r.Context(), u.ID, skillID); err != nil {
		return err
	}
	return redirect(w, r, userPath(u, ""))
}

// namedSkill resolves a skill given by ID or, failing that, by name. A name
// that is not in the catalog adds a user-added skill.
func (s *Server) namedSkill(ctx context.Context, id, name string) (learning.Skill, error) {
	if id != "" {
		n, err := strconv.ParseInt(id, 10, 64)
		if err != nil {
			return learning.Skill{}, errBadInput("Unknown skill.")
		}
		catalog, err := s.store.Catalog(ctx)
		if err != nil {
			return learning.Skill{}, err
		}
		skill, ok := catalog.Skill(n)
		if !ok {
			return learning.Skill{}, errBadInput("Unknown skill.")
		}
		return skill, nil
	}
	if !learning.ValidSkillName(name) {
		return learning.Skill{}, errBadInput("Enter a skill name.")
	}
	return s.store.EnsureSkill(ctx, name, learning.OriginUser)
}
