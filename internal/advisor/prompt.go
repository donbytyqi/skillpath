package advisor

import (
	"fmt"
	"strings"

	"github.com/donbytyqi/skillpath/internal/learning"
)

const systemPrompt = `You plan what a software professional needs to learn to reach a goal.

You are given the person's goal, their background, the skills they hold with levels, and a catalog of known skills. Return the skills the goal requires, in the order they should be learned.

Levels: 1 Novice (has followed tutorials, needs guidance), 2 Working (completes typical tasks independently), 3 Proficient (designs solutions, handles unusual cases, reviews others), 4 Expert (sets direction, teaches, knows the internals).

Rules:
- Include only the skills without which the goal cannot be reached. Leave out nice-to-haves, adjacent technologies and anything that can be picked up later on the job. A short plan of well-chosen skills is better than a complete one: usually far fewer than the limit of 25.
- Include a required skill even when the person already holds it at a sufficient level. The application works out the gap itself.
- Refer to a catalog skill by its ID. Catalog names may differ from common usage, for example "Golang" for Go, so check the catalog before deciding a skill is missing.
- Use the catalog when it has the skill itself. When the goal needs something more specific than any catalog entry, such as testing or concurrency in a particular language, name it as a new skill instead of substituting a loosely related catalog entry. Give a new skill a short name of a few words, such as "Go testing", with no parentheses or lists.
- Set each target to the level needed to start doing the goal's work competently, not to mastery. Use Proficient or Expert only for a skill the goal is centred on.
- Order the list so that each skill builds on the ones before it.
- You may note where the person's existing experience is likely to help. This is advice only: never assume it raises their level and never leave a skill out because of it.`

func userPrompt(req learning.AdviceRequest) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Goal (%s): %s\n", goalKindLabel(req.Goal.Kind), req.Goal.Text)

	b.WriteString("\nBackground: ")
	if req.Background == "" {
		b.WriteString("not given")
	} else {
		b.WriteString(req.Background)
	}

	b.WriteString("\n\nSkills held:\n")
	if len(req.Profile) == 0 {
		b.WriteString("none recorded\n")
	}
	for _, p := range req.Profile {
		fmt.Fprintf(&b, "- %s (id %d): level %d %s", p.Skill.Name, p.Skill.ID, int(p.Level), p.Level)
		if p.Years > 0 {
			fmt.Fprintf(&b, ", %g years", p.Years)
		}
		b.WriteByte('\n')
	}

	b.WriteString("\nCatalog (id: name):\n")
	for _, s := range req.Catalog.Skills() {
		fmt.Fprintf(&b, "%d: %s\n", s.ID, s.Name)
	}
	return b.String()
}

func goalKindLabel(k learning.GoalKind) string {
	switch k {
	case learning.GoalProject:
		return "a project to build"
	case learning.GoalStack:
		return "a new stack to learn"
	default:
		return "a role to move into"
	}
}
