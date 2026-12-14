# Working on Ortel

Ortel maps a system's codebases and their history. Read `docs/design.md` before any change that isn't a small fix;
section 10 has the build order.
`docs/requirements/` lists what Ortel must do, one file per type: update it in the same change when a requirement
is added, changed, dropped or done. We are in **Phase A** (an Atlas-style tool for one repository, built on the full
design's foundations).

## Commands

- `just check`: gofmt, go vet, go test, go build. Run it before every commit; CI runs the same.
- `go test ./...` for tests only; `go build -o ortel ./cmd/ortel` for a binary.

## Rules

1. **This repository never holds project data.** Projects and their data live in workspaces (any folder with
   `ortel-workspace.json`). Test fixtures are created in temp folders by the tests themselves.
2. **Deterministic output.** The same input gives the same bytes: write JSON through `internal/jsonout`, sort
   lists that have no inherent order, and put no timestamps, random ids or machine paths in data files.
3. **Every data file has a schema** in `schemas/`, and `ortel validate` checks it. A new file means a new schema
   plus tests.
4. **Changing a schema in a breaking way** (renaming or removing a field, tightening a rule existing data might
   break) means raising `SchemaVersion` in `embed.go` and adding a migration in the same change. Adding an
   optional field doesn't.
5. **Element ids are permanent** (design section 9). Code that writes the model must never rename, reuse or drop an
   id; it records `renamed`, `split`, `merged` or `retired` instead.
6. **The CLI stays deterministic and offline**, apart from git fetches and `ortel index`, which runs each
   language's indexer and so downloads the code's dependencies (docs/indexing.md). Calls between declarations come
   only from those indexes, never from matching names. Anything that needs judgment is an agent
   job (a brief in `briefs/` plus a schema for its output), never a model call from Go.
7. **Few dependencies.** Prefer the standard library. A new dependency needs a reason in the PR description.
8. **User-facing text is plain**: short sentences, say what to do next, no jargon in error messages.

## Code layout

- `cmd/ortel`: command parsing and output only; logic lives in `internal/`.
- `internal/<area>`: one package per area (semver, workspace, validate, jsonout, gitx, facts, index, model, mapjob, describe, view;
  later query…).
- `internal/model`: the map and its rules (`Check`). Every rule a brief states that can be checked mechanically
  belongs here too, with a test in `model_test.go` that shows it firing.
- `briefs/`: embedded in the binary. Changing a brief in a way that changes its output means raising its version.
- `internal/facts`: one extractor per file type. An extractor's output must depend only on the file's contents
  (results are cached by blob sha). Changing what an extractor emits means raising its `Version`; changing the
  snapshot shape means raising `FormatVersion` and the schema's `format`.
- `viewer/`: the static viewer, plain JavaScript with no build step, embedded through `embed.go`. It reads only
  `window.ORTEL_DATA` (built by `internal/view`, shape in `schemas/view.schema.json`). Check it with
  `node --check viewer/app.js`; anything it shows that can be worked out in Go is worked out in `internal/view`.
- Tests that need a repository build one with `internal/testrepo` (served over file:// with partial clone on).
- `schemas/`, `templates/`: embedded into the binary through `embed.go` at the module root.

## Git

- For now, commit and push straight to `main` (no pull requests). Run `just check` first.
- Commit messages: a short imperative subject, then why the change was made if it isn't obvious.
- Don't commit binaries, `.cache/` or workspaces.
