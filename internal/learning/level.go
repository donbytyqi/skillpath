package learning

import "fmt"

// Level is a proficiency in one skill, from None to Expert.
type Level int

const (
	None Level = iota
	Novice
	Working
	Proficient
	Expert
)

// Levels lists the levels a person can hold or aim for, lowest first.
var Levels = []Level{Novice, Working, Proficient, Expert}

func (l Level) String() string {
	switch l {
	case None:
		return "None"
	case Novice:
		return "Novice"
	case Working:
		return "Working"
	case Proficient:
		return "Proficient"
	case Expert:
		return "Expert"
	default:
		return fmt.Sprintf("Level(%d)", int(l))
	}
}

// Attainable reports whether l is a level that can be held or targeted.
func (l Level) Attainable() bool {
	return l >= Novice && l <= Expert
}
