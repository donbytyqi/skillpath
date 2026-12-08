# Work log

Decisions that shaped the solution, logged when they were made. Each decision ID appears as a `Decision: Dn` trailer on the commits that carry it out.

## About your build

| | |
|---|---|
| Stack you built in | Go (medium tier, home stack Swift) |
| Interface (API, CLI, UI, other) | Web UI, server-rendered |
| Coding agent(s) and model(s) | Claude Code, Claude Fable 5.2 |
| LLM used in the agent feature | Claude (Anthropic API) |
| Extensions built, if any | None |

## Decisions

### D1. Build in Go

- **When:** day 5
- **Area:** tooling
- **Context:** the medium tier for a Swift home stack offers Go, TypeScript (Node.js) and Python. I had to pick one with less than a day left.
- **Options considered:** Go; Python (fastest to write, best LLM SDKs); TypeScript (toolchain already installed, closest to Swift).
- **Choice:** Go.
- **Why:** idiomatic style is largely checkable with `gofmt` and `go vet`, the standard library covers HTTP, templates, JSON and embedding, and explicit errors with `context` timeouts suit the scored LLM failure path. It is also the most different from Swift, which is the point of the challenge. Trade-off: more verbose than Python, no sum types, and the toolchain had to be installed first.
- **Agent's role:** I asked the agent to check my machine and compare the three stacks for this project. It recommended Go; I had been leaning that way and agreed. I approved installing only the toolchain and `gopls`.
- **Commits:** `c0e565b`
- **Looking back:** it held. The standard library covered everything except SQLite and the Claude client, and explicit errors made the failure classification easy to test. I missed sum types once: the proposal, the validated advice and the draft are three near-identical structs.

### D2. Treat `parent_id` as taxonomy, not as a prerequisite

- **When:** day 5
- **Area:** data
- **Context:** `skills.json` has only `id`, `name` and `parent_id`. The obvious reading is "learn the parent first", and I doubted it: Azure sits under DevOps, Next.js under Node.js.
- **Options considered:** use `parent_id` as the prerequisite order; hand-curate a separate prerequisite graph; treat it as grouping only and get ordering elsewhere.
- **Choice:** grouping only. `skills.json` stays unmodified and is validated on load (duplicate IDs and names, dangling parents, cycles).
- **Why:** classifying all 60 edges showed about half are category membership (DevOps to Azure) and three are inverted (Android to Kotlin). A single parent also cannot say "Next.js needs React and Node". Building the path on it would be wrong for half the data. Trade-off: the taxonomy gives no ordering at all, so ordering has to come from the LLM or the user.
- **Agent's role:** I raised the doubt and asked for an integrity check. The agent analysed the file and proposed a hand-curated prerequisite overlay seeded from 29 "plausible" edges. I rejected that: those 29 were its own judgment, not verified data.
- **Commits:** `f4f104d`
- **Looking back:** right call. Ordering came from the model and from manual reordering, and `parent_id` ended up unused in the UI. Validating the file on load cost little and never fired.

### D3. One shared catalog with normalized name matching, no alias table

- **When:** day 5
- **Area:** data
- **Context:** the taxonomy says "Golang", people and the LLM say "Go", and it lacks Swift, Rust and Elixir entirely. Skills from three sources must not turn into duplicates.
- **Options considered:** a maintained alias table; fuzzy matching; one catalog where names are compared ignoring case, spacing and punctuation, with the LLM required to reference existing skills by ID.
- **Choice:** the shared catalog with normalized matching. Each skill carries one of three origins: taxonomy, AI suggestion, user-added.
- **Why:** no data to maintain and no fuzzy false positives. `+` and `#` survive normalization so C, C++ and C# stay distinct. Trade-off: a user can still insist on adding "Go" next to "Golang"; they are then separate skills.
- **Agent's role:** the agent first proposed finer-grained provenance on every skill and edge. I asked for three labels and nothing more, and for no over-engineering of aliases.
- **Commits:** `f4f104d`, `c077b48`
- **Looking back:** matching worked as intended: typing "golang" finds Golang. Two costs showed up later. The prompt needed a rule that catalog names differ from common usage, and the audit (D13) noted that a shared catalog lets one profile's skill names reach every other profile's prompt. User-added skills are also never pruned.

### D4. The LLM proposes a plan; Go validates it and owns all state

- **When:** day 5
- **Area:** architecture
- **Context:** the dataset has no roles, no role-to-skill mapping and no ordering, yet the product must handle arbitrary roles, projects and stacks, and keep working when the LLM does not.
- **Options considered:** hand-written goal templates with the LLM as garnish; LLM-first, where every operation is a prompt; the LLM proposes a structured plan once per goal and deterministic code validates, stores and runs it.
- **Choice:** propose and validate. A proposal is normalized where that is harmless (whitespace, a "new" skill that already exists, a skill listed twice) and otherwise rejected whole. Invalid output is requested once more.
- **Why:** templates would limit goals to what I wrote in advance; LLM-first makes progress and re-planning depend on a live call and loses consistency between calls. Validation cannot prove a plan is good, so every AI item stays visible, labelled and editable before it is accepted. Trade-off: the most code of the three.
- **Agent's role:** the agent laid out the three approaches and recommended this one. Its first version dropped invalid items from a response; I pointed out that leaves an incomplete plan and asked for the normalize-or-reject split. I also ruled that the LLM may suggest that experience transfers but never changes a level. After a live answer with an empty "done when" passed validation, the agent proposed rejecting that too and I agreed.
- **Commits:** `635aae2`, `22a2ba0`
- **Looking back:** the most valuable decision. Whole-answer rejection caught real problems in live tests: a second question, and answers that spilled text into the wrong fields until the schema keys were sent in order. The extra code was worth it.

### D5. Progress is derived from the profile, with no "done" flag

- **When:** day 5
- **Area:** data
- **Context:** the first spec had a step marked done plus an optional profile update. That allows a step that is "done" while the skill gap still exists, and a Golang step finished at level 2 staying done when a new goal needs level 3.
- **Options considered:** a stored done flag per step; a done flag reconciled against the profile; no flag, with "met" computed as profile level at or above target.
- **Choice:** no flag. A plan stores what the goal requires; the gap, progress and next step are computed from current levels. "Mark as reached" raises the profile level to the target.
- **Why:** one source of truth, so conflicting states cannot exist, and goal changes, profile edits and plan edits all re-derive correctly for free. Trade-off: the path cannot tell "learned through this plan" from "already knew it".
- **Agent's role:** the agent's spec had the done flag. I raised both inconsistencies and proposed deriving the state; the agent reworked the spec around it.
- **Commits:** `635aae2`
- **Looking back:** it survived every later change. Per-level milestones (D11) and goal changes needed nothing new: levels already reached simply still count. The known trade-off never mattered in practice.

### D6. SQLite through `database/sql` with a pure-Go driver

- **When:** day 5
- **Area:** data
- **Context:** the service stores users, profile skills, custom skills and plans, and must run locally for anyone with one command.
- **Options considered:** a JSON file behind a mutex; SQLite with the cgo driver; SQLite with the pure-Go `modernc.org/sqlite` driver; PostgreSQL.
- **Choice:** SQLite with the pure-Go driver, hand-written SQL, schema embedded in the binary.
- **Why:** the data is relational, and transactions matter here: accepting a draft must replace the active plan atomically, and a failed AI request must never leave a half-written plan. Pure Go means `go run .` works with no C toolchain. Trade-off: one dependency and more code than a JSON file.
- **Agent's role:** the agent presented the four options with a recommendation and I chose. I had told it not to trade code quality for speed, which ruled out the JSON file.
- **Commits:** `4e3b047`
- **Looking back:** transactions paid off for accepting and discarding drafts. Two things I did not foresee: milestones ended up as a JSON column, not tables, and the default transaction mode failed under parallel writes, which only the audit found (D13).

### D7. Server-rendered HTML with `html/template`, no JavaScript framework

- **When:** day 5
- **Area:** interface
- **Context:** any interface is allowed. I wanted a web UI because gaps, paths and progress are easier to follow visually and on video, but the entry is scored on idiomatic Go and must be built in one assigned stack.
- **Options considered:** a CLI; Go templates with plain forms; Go templates plus htmx; a JSON API with a React or Vue front end.
- **Choice:** Go templates and plain forms embedded in the binary, post-redirect-get, a CSS gap chart, and a dozen lines of plain JavaScript for the "asking the AI" state.
- **Why:** everything stays in Go and in the standard library, and there is no doubt about the "one stack" rule. Every screen is a function of the database, so the unsaved draft is a row, not client state. Trade-off: full page reloads, and reordering uses up and down buttons instead of drag and drop.
- **Agent's role:** the agent's architecture allowed a CLI or a web UI; I chose the web UI. It then recommended plain templates over htmx or a SPA and I agreed.
- **Commits:** `b0198f1`, `c3af71f`
- **Looking back:** it held through the full redesign (D12) with about 30 lines of JavaScript. The weak spot is notices passed in the query string, which I kept for simplicity.

### D8. Official Anthropic Go SDK, with failures split into temporary and permanent

- **When:** day 5
- **Area:** architecture
- **Context:** the agent feature is scored on how it behaves when an LLM call fails. My first spec retried every failed request, which is wrong for a missing key and wasteful for a bad request.
- **Options considered:** a hand-written `net/http` client; the official SDK; a provider-neutral library; a local model. For failures: retry everything; never retry; classify first.
- **Choice:** the official SDK with structured JSON output against a schema. One retry for connection errors, timeouts, rate limits and server errors (done by the SDK, capped at one). No retry for rejected or missing credentials, bad requests or a refusal. An unreadable or invalid answer is asked for once more. The UI offers "Try again" only when trying again can help, and always offers manual planning.
- **Why:** the SDK gives typed errors, timeouts and bounded retries I would otherwise re-implement. The classification lives in one function and is tested against a fake API server for each status. Trade-off: one more dependency, and a spend-limit 429 is treated as temporary although it is not.
- **Agent's role:** I asked for transient and permanent failures to be told apart. The agent wrote the classifier, then found by running the app that the SDK reports missing credentials before any HTTP call, which its first version wrongly treated as temporary, and fixed it with a test. It skipped server-side refusal fallbacks, which need the SDK's beta endpoint. The first live calls then showed answers with an empty "done when" and its text spilled into another field. The agent traced it to the schema being sent with alphabetically sorted keys, fixed the field order and confirmed three clean live runs.
- **Commits:** `22e8ee5`, `4dd8dff`, `c3af71f`
- **Looking back:** the split behaved correctly in tests and in the demo. The timeouts were too tight at first: once answers grew (D11) one came back at 39 seconds against a 40-second limit, so I raised the limits and lowered the effort. One click can still cost up to four API calls.

### D9. Keep AI plans to the essentials through the prompt, not a "core or optional" flag

- **When:** day 5
- **Area:** agent feature
- **Context:** the first live plan for "Go backend developer building REST services" had 12 skills, including Redis, AWS and microservices at Novice, and no Go testing or concurrency. I asked whether someone learning Go for REST APIs really needs those.
- **Options considered:** leave it and rely on the user removing skills in review; add a core or optional flag to each requirement and show it in the UI; change the prompt.
- **Choice:** prompt only. Ask for the skills without which the goal cannot be reached, drop the "5 to 12" range, prefer a specific new skill over a loosely related taxonomy entry, and set targets at the level needed to start the work.
- **Why:** the padding came from my own prompt: the range anchored the model at its top, and "name a new skill only when nothing matches" pushed it towards entries like JSON and Linux. A flag would add a concept to the data model and the UI to work around a prompt problem. The same goal now returns 7 skills, including Go testing, concurrency and HTTP services. Trade-off: no automated check that plans stay lean; it rests on the prompt and on review.
- **Agent's role:** I raised the question. The agent traced the padding to three lines of its own prompt, recommended against the flag, and verified the change with live calls before and after.
- **Commits:** `33f54ce`
- **Looking back:** plans stayed lean: 7 and 10 skills for the two goals in the demo. It still rests on the prompt alone, with no automated check.

### D10. Ask one question when the goal is unclear, and always say how it was read

- **When:** day 5
- **Area:** agent feature
- **Context:** in manual testing I entered "iOS developer looking into transitioning into Machine Learning or AI Research Engineer". These are two different roles. The AI planned for research engineer and never said so.
- **Options considered:** only state the interpretation on the draft; let the model ask free-form follow-up questions in a chat; one structured question with options, at most once.
- **Choice:** the structured answer is either a roadmap or one question with two to four options. The person picks one or answers in their own words, and the request is repeated with that answer. Go rejects a second question as an invalid answer. Every roadmap carries a one-line "Planned for".
- **Why:** a question costs three seconds and avoids a roadmap for the wrong job. A hard limit of one round keeps it a form, not a chat, and keeps the failure handling unchanged. Trade-off: whether a goal counts as unclear is the model's judgment, steered only by the prompt.
- **Agent's role:** I reported the problem. The agent proposed the one-question design and the "Planned for" line, I approved it, and it verified live that the ambiguous goal is asked about and a clear one is not.
- **Commits:** `8df45cc`
- **Looking back:** it works: "Go backend developer or DevOps engineer" gets a question, a plain goal does not. The prompt needed an explicit note that similar-sounding roles are different destinations. It remains the model's judgment.

### D11. One milestone per level, each with an outcome and ways to learn

- **When:** day 5
- **Area:** agent feature
- **Context:** my testing showed steps like "Python: None to Proficient" as a single item, with what to learn but not how. One line also claimed SwiftUI experience would help with neural network training.
- **Options considered:** have the model split big skills into several skills; free-text learning advice per step; a milestone for every level between the current one and the target, each with a checkable outcome and typed activities.
- **Choice:** per-level milestones. The model must describe every level the person still has to climb, with an outcome and one to four activities of kind build, practise or read, or the whole answer is rejected. "I've reached Working" raises the profile one level, so progress is still derived from the profile (D5). Milestones are stored as JSON on the requirement. A step added by hand may carry one optional outcome. Transfer notes are now left empty unless the overlap is direct.
- **Why:** levels already exist in the model, so milestones need no new concept and no "done" flag. Typed activities render as a consistent list. No links, because the model invents URLs. Trade-off: answers are about three times longer; I lowered the model's effort setting to keep a roadmap near 20 seconds, and the old plan tables are dropped on upgrade instead of migrated.
- **Agent's role:** I listed the problems and asked for milestones, how-to-learn and no forced connections. The agent designed the per-level model and the validation, and flagged the response-time cost before building. I decided that manual steps keep completion criteria optional.
- **Commits:** `8df45cc`
- **Looking back:** the change that made roadmaps useful and not just lists. The price was answer time, 13 to 27 seconds, and dropping stored plans on upgrade, which is only acceptable because nothing was released yet.

### D12. Redesign the UI as a roadmap, designed in Pencil first

- **When:** day 5
- **Area:** frontend
- **Context:** the first UI worked but read like an admin dashboard: tables, long text, every step the same weight. I wanted a visual roadmap where the current step gets the attention.
- **Options considered:** restyle the existing pages; design first in Pencil through MCP and then rewrite the templates; add a JavaScript component library.
- **Choice:** design all screens in Pencil (`design/skillpath.pen`), agree on them, then rewrite the templates and CSS to match. Still server-rendered (D7): expandable steps are `<details>`, and the review screen is one form whose every button saves all rows first.
- **Why:** agreeing on pictures was faster than iterating on code, and it settled product questions early: taxonomy labels hidden, milestones visible before accepting, a proper goal-reached screen. The single form fixes a review finding where edits were lost if Accept was pressed before Update. Trade-off: reordering uses up and down buttons, not drag and drop.
- **Agent's role:** the agent drew the screens in Pencil from my brief and raised the open questions; I decided them. It then implemented the design and compared headless-browser screenshots of every state with it.
- **Commits:** `8df45cc`
- **Looking back:** designing first was faster than iterating in code. It still took one more round after I saw it running: the "Planned for" text needed its own block, and the roadmap moved to goal on the left, steps on the right.

### D13. Harden the local server after a security audit

- **When:** day 5
- **Area:** security
- **Context:** before submitting I asked for a full audit: code, dependencies, git history and session logs. It found one issue that matters for a local app (the server answered requests for any `Host`, so a web page could reach it through DNS rebinding) and several small ones.
- **Options considered:** fix everything, including a rate limit and login; fix what is exploitable or cheap and document the rest; leave it, since the app is local.
- **Choice:** fix six things. Refuse non-loopback `Host` headers when bound to localhost, and warn at startup otherwise. Send a content security policy that forbids framing. Take SQLite's write lock at the start of a transaction. Escape the path of the bad-input redirect. Reject AI texts over 500 characters. Update the one indirect dependency with an advisory.
- **Why:** each fix is a few lines and has a test. A probe had shown 12 of 40 parallel writes failing with `SQLITE_BUSY`, and a foreign `Host` listing profiles. Login, rate limits and per-profile catalogs would be new features for a single-user local tool, so they stay documented limits. Trade-off: notices are still passed in the query string, so a crafted link can show its own text in a notice.
- **Agent's role:** the agent audited and classified the findings, separating what it had confirmed with a probe from what was theoretical. I reviewed the list and approved the recommended subset.
- **Commits:** `ffdecdb`
- **Looking back:** I should have run the audit before recording the demo, not after. Tests would never have found the `Host` issue; it took a probe from outside.

## Anything else

