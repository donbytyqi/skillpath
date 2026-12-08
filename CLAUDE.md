# Skillpath

A Go web service that builds learning paths from a skill profile and a goal. Hackathon entry for "Go beyond your stack"; the brief is in `CHALLENGE.md` and the work log is `.worklog/README.md`.

## Layout

- `main.go`: wiring only.
- `internal/learning`: domain types and rules. No I/O, no SQL, no HTTP.
- `internal/sqlite`: the store.
- `internal/advisor`: the Claude client and its error classification.
- `internal/web`: handlers, templates, static files.
- `design/skillpath.pen`: the UI design. Templates and CSS follow it.

## Go conventions

- Standard library first. Dependencies are limited to `modernc.org/sqlite` and `github.com/anthropics/anthropic-sdk-go/v2`. Ask before adding another.
- Errors are values: wrap with `%w`, compare with `errors.Is` and `errors.As`, never `panic` for expected failures.
- `context.Context` is the first parameter of anything that does I/O.
- Interfaces are small and declared by the package that consumes them.
- Table-driven tests with the standard `testing` package. No assertion library.
- No comments that restate code. Doc comments on exported identifiers only.
- `gofmt`, `go vet ./...` and `go test ./...` must pass before every commit.

## Product rules that code must not break

- `skills.json` is never modified. `parent_id` is a taxonomy relation, not a prerequisite.
- A requirement is met when the profile level is at or above its target, and a milestone when it is at or above the milestone's level. There is no stored "done" state.
- The LLM may ask one question about an unclear goal. A second question is an invalid answer.
- The LLM proposes; Go validates and owns all state. An AI proposal is normalised safely or rejected whole, never partially dropped.
- The LLM never changes a profile level.
- A failed AI request leaves the active plan untouched.

## Commits and the work log

- A decision is logged in `.worklog/README.md` in the same commit as the first code that carries it out.
- Every commit that carries out a decision ends with `Decision: Dn` on the last line, one line per decision. `Co-Authored-By` goes before those lines.
- Never squash, rebase or force-push.
- No secrets, keys, personal names, emails or account IDs in code, logs, the work log or stored data.
