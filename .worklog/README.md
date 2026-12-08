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
- **Looking back:**

### D2. Treat `parent_id` as taxonomy, not as a prerequisite

- **When:** day 5
- **Area:** data
- **Context:** `skills.json` has only `id`, `name` and `parent_id`. The obvious reading is "learn the parent first", and I doubted it: Azure sits under DevOps, Next.js under Node.js.
- **Options considered:** use `parent_id` as the prerequisite order; hand-curate a separate prerequisite graph; treat it as grouping only and get ordering elsewhere.
- **Choice:** grouping only. `skills.json` stays unmodified and is validated on load (duplicate IDs and names, dangling parents, cycles).
- **Why:** classifying all 60 edges showed about half are category membership (DevOps to Azure) and three are inverted (Android to Kotlin). A single parent also cannot say "Next.js needs React and Node". Building the path on it would be wrong for half the data. Trade-off: the taxonomy gives no ordering at all, so ordering has to come from the LLM or the user.
- **Agent's role:** I raised the doubt and asked for an integrity check. The agent analysed the file and proposed a hand-curated prerequisite overlay seeded from 29 "plausible" edges. I rejected that: those 29 were its own judgment, not verified data.
- **Commits:**
- **Looking back:**

### D3. One shared catalog with normalized name matching, no alias table

- **When:** day 5
- **Area:** data
- **Context:** the taxonomy says "Golang", people and the LLM say "Go", and it lacks Swift, Rust and Elixir entirely. Skills from three sources must not turn into duplicates.
- **Options considered:** a maintained alias table; fuzzy matching; one catalog where names are compared ignoring case, spacing and punctuation, with the LLM required to reference existing skills by ID.
- **Choice:** the shared catalog with normalized matching. Each skill carries one of three origins: taxonomy, AI suggestion, user-added.
- **Why:** no data to maintain and no fuzzy false positives. `+` and `#` survive normalization so C, C++ and C# stay distinct. Trade-off: a user can still insist on adding "Go" next to "Golang"; they are then separate skills.
- **Agent's role:** the agent first proposed finer-grained provenance on every skill and edge. I asked for three labels and nothing more, and for no over-engineering of aliases.
- **Commits:**
- **Looking back:**

## Anything else

