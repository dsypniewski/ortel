# Development requirements

How Ortel itself is built and changed. [CLAUDE.md](../../CLAUDE.md) is the short form for agents working on the
code.

## Process

- **DV-1** *(done, user)* For now, commit and push straight to `main`. No pull requests.
- **DV-2** *(done)* Run the checks before every commit: `gofmt`, `go vet`, `go test`, `go build`, and
  `node --check viewer/app.js` (`just check` runs the Go ones). CI runs the same checks on every push.
- **DV-3** *(done)* Commit messages have a short imperative subject, then why the change was made when that isn't
  obvious.
- **DV-4** *(done)* Don't commit binaries, `.cache/` or workspaces.
- **DV-5** *(done)* Read `docs/design.md` before any change that isn't a small fix. Record decisions there, with
  their date.
- **DV-6** *(done, user)* The repository mentions no specific organization's private repositories.
- **DV-7** *(done, user)* While the tool is young, versioning and migrations need no care. Make big schema changes
  when needed, and run again whatever depends on them.

## Code layout

- **DV-8** *(done)* `cmd/ortel` holds command parsing and output only. Logic lives in `internal/`, one package per
  area.
- **DV-9** *(done)* Schemas, templates, briefs and the viewer are embedded through `embed.go` at the module root.

## Tests

- **DV-10** *(done)* Tests that need a repository build one with `internal/testrepo`, served over `file://` with
  partial clone on. No test depends on the network.
- **DV-11** *(done)* Every mechanical rule has a test that shows it firing. Every new data file has a schema and
  tests.
- **DV-12** *(done)* Tests that run indexers or package managers use fake commands, so they don't need those tools
  installed.
- **DV-13** *(done)* Changes are also checked on the test repository (microservices-demo): run the pipeline, build
  the site, and check it in a real browser (no script errors, no duplicate arrows, highlights and panning work).

## Demo

- **DV-14** *(done)* A demo of the viewer built from the test repository is published as a private Claude artifact,
  and updated after each change to the viewer or its data. Where viewers are hosted later is an open question
  (design section 11).
