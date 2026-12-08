package web

import (
	"html/template"
	"net/http"
	"strconv"
	"strings"

	"github.com/donbytyqi/skillpath/internal/learning"
)

// base is the data every page shares.
type base struct {
	User *learning.User
	// Tab is the section the page belongs to: "roadmap", "skills" or "goal".
	Tab    string
	Notice string
	Error  string
	// HasDraft is set on a user's pages when a draft is waiting for review.
	HasDraft bool
}

func newBase(r *http.Request, u *learning.User) base {
	q := r.URL.Query()
	b := base{User: u, Notice: q.Get("notice"), Error: q.Get("error")}
	if u != nil {
		switch path := r.URL.Path; {
		case strings.Contains(path, "/path"):
			b.Tab = "roadmap"
		case strings.HasSuffix(path, "/goal"), strings.Contains(path, "/draft"):
			b.Tab = "goal"
		default:
			b.Tab = "skills"
		}
	}
	return b
}

// requirementRow is one requirement as a page shows it.
type requirementRow struct {
	learning.Assessment
	Skill  learning.Skill
	Number int
	First  bool
	Last   bool
	// IsCurrent marks the first requirement that is not yet met.
	IsCurrent bool
}

// State is "done", "current" or "next", as the roadmap draws the step.
func (r requirementRow) State() string {
	switch {
	case r.Met():
		return "done"
	case r.IsCurrent:
		return "current"
	default:
		return "next"
	}
}

// milestoneView is a milestone with its place relative to the person's level.
type milestoneView struct {
	learning.Milestone
	// State is "reached", "now" or "next".
	State string
}

// Steps returns the requirement's milestones from Novice to its target.
func (r requirementRow) Steps() []milestoneView {
	path := r.Path()
	out := make([]milestoneView, len(path))
	for i, m := range path {
		state := "next"
		switch {
		case m.Level <= r.Current:
			state = "reached"
		case m.Level == r.NextLevel():
			state = "now"
		}
		out[i] = milestoneView{Milestone: m, State: state}
	}
	return out
}

// Focus is the milestone the person is working on. A step added by hand has
// at most one outcome, at its target, so that is what it shows at any level.
func (r requirementRow) Focus() learning.Milestone {
	if !r.Described() {
		return r.Milestone(r.Target)
	}
	return r.Milestone(r.NextLevel())
}

// originLabel names where a skill came from when that is worth saying:
// taxonomy skills are the norm and carry no label.
func originLabel(o learning.Origin) string {
	switch o {
	case learning.OriginAI:
		return "AI suggestion"
	case learning.OriginUser:
		return "User-added"
	default:
		return ""
	}
}

func activityLabel(k learning.ActivityKind) string {
	switch k {
	case learning.ActivityBuild:
		return "Build"
	case learning.ActivityPractise:
		return "Practise"
	default:
		return "Read"
	}
}

func initial(name string) string {
	for _, r := range name {
		return strings.ToUpper(string(r))
	}
	return "?"
}

func requirementRows(reqs []learning.Requirement, c *learning.Catalog, levels map[int64]learning.Level) []requirementRow {
	assessed := learning.Assess(reqs, levels)
	next, hasNext := learning.Next(assessed)

	rows := make([]requirementRow, len(assessed))
	for i, a := range assessed {
		skill, _ := c.Skill(a.SkillID)
		rows[i] = requirementRow{
			Assessment: a,
			Skill:      skill,
			Number:     i + 1,
			First:      i == 0,
			Last:       i == len(assessed)-1,
			IsCurrent:  hasNext && a.SkillID == next.SkillID,
		}
	}
	return rows
}

// milestoneCount is the number of level steps a plan asks for in total.
func milestoneCount(reqs []learning.Requirement) int {
	n := 0
	for _, r := range reqs {
		n += int(r.Target)
	}
	return n
}

func levelsOf(profile []learning.ProfileSkill) map[int64]learning.Level {
	levels := make(map[int64]learning.Level, len(profile))
	for _, p := range profile {
		levels[p.Skill.ID] = p.Level
	}
	return levels
}

func formLevel(r *http.Request, field string) (learning.Level, error) {
	n, err := strconv.Atoi(r.FormValue(field))
	if l := learning.Level(n); err == nil && l.Attainable() {
		return l, nil
	}
	return learning.None, errBadInput("Choose a level from Novice to Expert.")
}

func formText(r *http.Request, field string, maxLen int) string {
	text := strings.TrimSpace(r.FormValue(field))
	if runes := []rune(text); len(runes) > maxLen {
		text = string(runes[:maxLen])
	}
	return text
}

// levelPicker is the data for a level drop-down.
type levelPicker struct {
	Name    string
	Label   string
	Options []levelOption
}

type levelOption struct {
	Level    learning.Level
	Selected bool
}

func levelPick(name, label string, selected learning.Level) levelPicker {
	p := levelPicker{Name: name, Label: label}
	for _, l := range learning.Levels {
		p.Options = append(p.Options, levelOption{Level: l, Selected: l == selected})
	}
	return p
}

var templateFuncs = template.FuncMap{
	"levelPick":     levelPick,
	"originLabel":   originLabel,
	"activityLabel": activityLabel,
	"initial":       initial,
}
