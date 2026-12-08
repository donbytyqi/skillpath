# Skillpath

Skillpath turns a skill profile and a goal into a learning path. You record what you know, describe where you want to get to, and get an ordered list of skills to reach, each with a target level. An LLM drafts the plan; you review and correct it; the application tracks your progress from then on.

Built for the Proxify hackathon challenge "Go beyond your stack" (brief in [CHALLENGE.md](CHALLENGE.md)).

**Stack: Go.** Standard library for HTTP, templates and SQL access, plus two dependencies: `modernc.org/sqlite` (pure-Go SQLite driver) and the official Anthropic Go SDK.

## Run it locally

You need Go 1.26 or newer. An older Go downloads the right toolchain by itself.

```
git clone https://github.com/donbytyqi/skillpath
cd skillpath
go run .
```

Open http://localhost:8080. Data is stored in `skillpath.db` in the current directory.

| Flag | Default | Meaning |
|---|---|---|
| `-addr` | `localhost:8080` | Address to listen on |
| `-db` | `skillpath.db` | SQLite database file |

Everything except "Suggest a plan" works without an API key. To enable AI suggestions, set a Claude API key before starting:

```
export ANTHROPIC_API_KEY=...   # never commit this
go run .
```

`SKILLPATH_MODEL` overrides the model (default `claude-opus-5-5`).

Run the tests with `go test ./...`. They need no network and no key.

## What it does

| Capability | In the app |
|---|---|
| Skill profile | Profiles with skills, a level from Novice to Expert, years of experience, a background note and a goal (a role, a project or a new stack) |
| Gap analysis | The plan review and the gap chart compare your level with the level the goal needs, skill by skill. You can add or remove skills, including ones outside the skill graph |
| Learning path | An ordered list of steps, each with the level change, why it is there and how you will know you got there |
| Progress check | "Mark as reached" completes a step, the next step is highlighted, and progress is counted. Changing the goal, the plan or your profile re-derives everything |
| Agent feature | "Suggest a plan" turns a one-sentence goal into a reviewed draft. The same screen without the AI is a blank list you fill in by hand |

### How progress works

There is no "done" flag. A requirement is met when your profile level is at or above its target, so the plan and the profile can never disagree. Finish Go at Working, then switch to a goal that needs Proficient, and the step is open again.

### Skill labels

- **Taxonomy**: one of the 100 skills in [skills.json](skills.json), which is used as shipped and never modified.
- **AI suggestion**: a skill the AI proposed that the taxonomy lacks.
- **User-added**: a skill you typed in.

Names are matched ignoring case, spacing and punctuation, so typing "golang" or "node js" finds the existing skill instead of creating a duplicate. `parent_id` in the taxonomy is treated as grouping, not as a learning prerequisite.

## The LLM integration

"Suggest a plan" makes one request to Claude through the Anthropic Go SDK ([internal/advisor](internal/advisor)). This is the only time data leaves your machine: the goal, your background and your skills go to the Anthropic API. It sends the goal, your background, your skills with levels and the catalog as `id: name` lines, and asks for structured JSON matching a schema: an ordered list of requirements, each with a catalog skill ID or a new skill name, a target level, a reason, a "done when" outcome and an optional note on how your experience may help.

The model proposes; Go decides.

- **Validation** ([internal/learning/proposal.go](internal/learning/proposal.go)). Harmless irregularities are normalized: stray whitespace, a "new" skill that already exists in the catalog, a skill listed twice. Anything else rejects the whole answer: an unknown skill ID, a level outside 1 to 4, an unnamed skill, a missing "done when", an empty list or more than 25 items. A proposal is never partially dropped.
- **Review.** A valid proposal becomes a draft. You can accept it as it is, or first remove skills, add skills, change targets and reorder. Nothing changes until you accept.
- **No silent changes.** The AI can note that your experience may help with a skill. It never changes a level in your profile.
- **After acceptance** the plan is stored, and progress, the next step and plan comparison never call the LLM.

### When the LLM call fails

| Failure | Examples | What happens |
|---|---|---|
| Temporary | Connection error, timeout, rate limit, server error | Retried once automatically, within an overall limit of 60 seconds. Then a message with **Try again** and **Build it myself** |
| Permanent | No API key, key rejected, no access to the model, bad request, refusal | Not retried. A message with **Build it myself** only |
| Unusable answer | Not valid JSON, cut off, fails validation | Asked for once more, then treated as temporary |

In every case your current plan is left untouched and no draft is created. "Build it myself" opens the same review screen empty, where you pick skills, set targets and order the steps by hand.

To see the failures yourself:

```
# Temporary: an unreachable API
ANTHROPIC_API_KEY=placeholder ANTHROPIC_BASE_URL=http://127.0.0.1:1 go run .

# Permanent: no credentials
env -u ANTHROPIC_API_KEY go run .
```

## Code layout

```
main.go              wiring: flags, logging, store, advisor, HTTP server
skills.json          the skill graph, embedded in the binary
internal/learning    domain types and rules, no I/O
internal/sqlite      the store
internal/advisor     the Claude client and its failure classification
internal/web         handlers, templates and static files
.worklog/README.md   decision log
CLAUDE.md            instructions for the coding agent
```

## Limits

- No login: anyone who can reach the server can open any profile. It is meant to run locally. Form posts from other sites are rejected.
- One active goal per profile.
- AI plans are only as good as the model's judgment, which is why they are shown as a draft with reasons and are fully editable.
