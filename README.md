# Skillpath

Skillpath turns a skill profile and a goal into a learning roadmap. You record what you know, describe where you want to get to, and get an ordered list of skills to reach. Each skill is split into one milestone per level, with a way to tell you got there and concrete things to build, practise and read. An LLM drafts the roadmap; you review and correct it; the application tracks your progress from then on.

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

Everything except "Build my roadmap" works without an API key. To enable the AI planner, set a Claude API key before starting:

```
export ANTHROPIC_API_KEY=...   # never commit this
go run .
```

`SKILLPATH_MODEL` overrides the model (default `claude-opus-5-5`).

Run the tests with `go test ./...`. They need no network and no key.

To start over, stop the server and delete `skillpath.db`.

The demo video follows [DEMO.md](DEMO.md).

## What it does

| Capability | In the app |
|---|---|
| Skill profile | **Skills**: your skills with a level from Novice to Expert, years of experience and a background note. **Goal**: a role, a project or a new stack |
| Gap analysis | The roadmap review shows, skill by skill, your level and the level the goal needs. You can add or remove skills, including ones outside the skill graph, and change targets |
| Learning path | **Roadmap**: ordered steps. The current step is open and shows its milestones, how you will know you reached the next one, and what to build, practise and read to get there |
| Progress check | "I've reached Working" completes a milestone and raises that skill in your profile. The next milestone or step opens, progress is counted, and a finished roadmap gets its own screen. Changing the goal, the roadmap or your profile re-derives everything |
| Agent feature | "Build my roadmap" turns a one-sentence goal into a reviewed draft, asking first when the goal is unclear. The same screen without the AI is a blank list you fill in by hand |

### How progress works

There is no "done" flag. A milestone is reached when your profile level is at or above its level, and a step when it is at or above the target, so the roadmap and the profile can never disagree. Finish Go at Working, then switch to a goal that needs Proficient, and the step is open again with one milestone left.

### Skill labels

- **Taxonomy**: one of the 100 skills in [skills.json](skills.json), which is used as shipped and never modified. These are the norm and carry no label in the UI.
- **AI suggestion**: a skill the AI proposed that the taxonomy lacks.
- **User-added**: a skill you typed in.

Names are matched ignoring case, spacing and punctuation, so typing "golang" or "node js" finds the existing skill instead of creating a duplicate. `parent_id` in the taxonomy is treated as grouping, not as a learning prerequisite.

## The LLM integration

"Build my roadmap" makes one request to Claude through the Anthropic Go SDK ([internal/advisor](internal/advisor)). This is the only time data leaves your machine: the goal, your background and your skills go to the Anthropic API, along with the catalog as `id: name` lines. The catalog is shared by all profiles and includes every skill anyone has typed in. The answer is structured JSON matching a schema, and is one of two things:

- **A question**, when the goal names different destinations ("ML engineer or AI research engineer") or is too vague to plan for. It comes with two to four options; you pick one or answer in your own words, and the request is made again with your answer.
- **A roadmap**: how the goal was read ("Planned for: ..."), then an ordered list of requirements. Each has a catalog skill ID or a new skill name, a target level, a reason, an optional note on experience that carries over directly, and one milestone per level you still have to climb. A milestone has a checkable outcome and two or three activities of kind build, practise or read.

The model proposes; Go decides.

- **Validation** ([internal/learning/proposal.go](internal/learning/proposal.go)). Harmless irregularities are normalized: stray whitespace, a "new" skill that already exists in the catalog, a skill listed twice, milestones out of order. Anything else rejects the whole answer: an unknown skill ID, a level outside 1 to 4, an unnamed skill, a level between yours and the target without a milestone, a milestone without an outcome or activities, an empty list or more than 25 items, a text over 500 characters, or a second question after you already answered one. A proposal is never partially dropped.
- **Review.** A valid proposal becomes a draft. Every step can be opened to read its milestones and activities before you decide. You can accept it as it is, or first remove skills, add skills, change targets and reorder. Your roadmap and profile do not change until you accept; skills the draft introduces are added to the shared skill list straight away, and AI-suggested ones are removed again if nothing ends up using them.
- **No silent changes.** The AI never changes a level in your profile, and a note about your experience is advice only.
- **After acceptance** the roadmap is stored, and progress, the next step and roadmap comparison never call the LLM.

### When the LLM call fails

| Failure | Examples | What happens |
|---|---|---|
| Temporary | Connection error, timeout, rate limit, server error | Retried once automatically, within an overall limit of two minutes. Then a message with **Try again** and **Plan it myself** |
| Permanent | No API key, key rejected, no access to the model, bad request, refusal | Not retried. A message with **Plan it myself** only |
| Unusable answer | Not valid JSON, cut off, fails validation, asks a second question | Asked for once more, then treated as temporary |

In every case your current roadmap is left untouched and no draft is created. "Plan it myself" opens the same review screen empty, where you pick skills, set targets, order the steps and, if you like, write how you will know each one is done.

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
design/skillpath.pen the UI design (Pencil), drawn before the templates were written
.worklog/README.md   decision log
CLAUDE.md            instructions for the coding agent
session-logs/        the coding agent's session transcripts, with paths, emails and account details removed
DEMO.md              what the demo video shows
```

## Limits

- No login: anyone who can reach the server can open any profile. It is meant to run locally, and warns at startup when `-addr` is not a loopback address. On localhost, form posts from other sites and requests addressed to any other host name (DNS rebinding) are refused, and pages cannot be framed.
- No rate limit on AI requests, and the database file is readable by other accounts on the same machine unless you restrict it.
- One active goal per profile.
- AI roadmaps are only as good as the model's judgment, which is why they are shown as a draft with reasons and are fully editable. Activities name books and documentation but never link to them, because the model can invent URLs.
- A step added by hand has milestones but no activities.
- Opening a database from before milestones existed keeps profiles and skills and drops the old plans.
