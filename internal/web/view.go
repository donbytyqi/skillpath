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
	User   *learning.User
	Notice string
	Error  string
	// HasDraft is set on a user's pages when a draft is waiting for review.
	HasDraft bool
}

func newBase(r *http.Request, u *learning.User) base {
	q := r.URL.Query()
	return base{User: u, Notice: q.Get("notice"), Error: q.Get("error")}
}

// requirementRow is one requirement as a page shows it.
type requirementRow struct {
	learning.Assessment
	Skill learning.Skill
	First bool
	Last  bool
	Next  bool
}

// CurrentPercent and TargetPercent place levels on the gap chart.
func (r requirementRow) CurrentPercent() int { return percent(r.Current) }
func (r requirementRow) TargetPercent() int  { return percent(r.Target) }

func percent(l learning.Level) int {
	return int(l) * 100 / int(learning.Expert)
}

func originLabel(o learning.Origin) string {
	switch o {
	case learning.OriginAI:
		return "AI suggestion"
	case learning.OriginUser:
		return "User-added"
	default:
		return "Taxonomy"
	}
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
			First:      i == 0,
			Last:       i == len(assessed)-1,
			Next:       hasNext && a.SkillID == next.SkillID,
		}
	}
	return rows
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
	Options []levelOption
}

type levelOption struct {
	Level    learning.Level
	Selected bool
}

func levelPick(name string, selected learning.Level) levelPicker {
	p := levelPicker{Name: name}
	for _, l := range learning.Levels {
		p.Options = append(p.Options, levelOption{Level: l, Selected: l == selected})
	}
	return p
}

var templateFuncs = template.FuncMap{
	"levelPick":   levelPick,
	"originLabel": originLabel,
}
