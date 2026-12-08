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
- **Commits:**
- **Looking back:**

## Anything else

