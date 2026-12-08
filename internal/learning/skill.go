// Package learning holds the rules for skills, profiles, plans and progress.
// It performs no I/O itself: the advisor it consults is an interface.
package learning

import (
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ErrNotFound reports a user, skill or plan that does not exist.
var ErrNotFound = errors.New("not found")

// User is a person with a profile.
type User struct {
	ID         int64
	Name       string
	Background string
}

// Origin says how a skill entered the catalog.
type Origin string

const (
	OriginTaxonomy Origin = "taxonomy"
	OriginAI       Origin = "ai"
	OriginUser     Origin = "user"
)

// Skill is one entry in the catalog. ParentID is zero for a root skill.
//
// ParentID is the taxonomy's "filed under" relation. It is used for grouping
// only and never as a learning prerequisite.
type Skill struct {
	ID       int64
	Name     string
	ParentID int64
	Origin   Origin
}

// MaxSkillNameLen is the longest skill name the catalog takes, in runes.
const MaxSkillNameLen = 80

// ValidSkillName reports whether name can be added to the catalog: it has a
// letter or digit, fits MaxSkillNameLen and is a single line of text.
func ValidSkillName(name string) bool {
	if Normalize(name) == "" || utf8.RuneCountInString(name) > MaxSkillNameLen {
		return false
	}
	return !strings.ContainsFunc(name, unicode.IsControl)
}

// Normalize reduces a skill name to the form used to decide whether two names
// mean the same skill: lower case, without spaces or punctuation.
// '+' and '#' are kept so that C, C++ and C# stay distinct.
func Normalize(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '+' || r == '#' {
			b.WriteRune(r)
		}
	}
	return b.String()
}
