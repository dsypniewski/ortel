# Ortel

**A stable map of a system's codebases and how they got that way.**

Ortel reads a project's repositories (one or many) and builds a map you can open box by box: the system, its
containers, components, interfaces, datastores and outside services. It keeps that map stable across refreshes and
history. A timeline shows what each commit, range or pull request changed. The deterministic work is done by the
`ortel` CLI; the judgment (naming, grouping, explaining) is done by Claude Code agents, with every claim backed by
evidence in the code.

The name comes from Abraham Ortels (Ortelius), who made the first modern atlas in 1570.

> **Status: Phase A0, the skeleton.** Workspaces, projects, schemas and validation work. Mapping, the viewer and
> the timeline come next. See [the build order](docs/design.md#10-build-order-and-milestones).

## How it's organised

- **This repository** holds everything needed to run Ortel: the CLI, the schemas, the agent briefs, the Claude Code
  skill and plugin, and (later) the viewer. It holds no project data.
- **Workspaces** hold projects and their data. A workspace is any folder with an `ortel-workspace.json`: a git
  repository (one project or several) or a local folder that is never pushed.

```
my-workspace/
  ortel-workspace.json     which projects are here; which ortel versions may write to them
  .gitignore               ignores .cache/ (source clones and rebuildable caches)
  acme/
    project.json           the repositories this project is made of (edit by hand)
    notes/  overrides/     what people add; ortel never overwrites these
    data/                  written by ortel and its agents
```

## Install

```
go install github.com/dsypniewski/ortel/cmd/ortel@latest
```

While this repository is private, Go needs to be told not to use the public proxy for it:
`GOPRIVATE=github.com/dsypniewski/* go install …`. Or clone it and run `go build ./cmd/ortel` (or `just build`).

## Use

```
mkdir my-workspace && cd my-workspace
ortel init --title "Acme Shop" \
  --repo https://git.example.com/acme/shop-api \
  --supporting https://git.example.com/acme/shop-docs \
  acme
ortel validate        # schemas, ids, versions; exit code 1 on errors
ortel workspace       # what this folder belongs to
ortel version
```

Commands find the workspace from the current folder upwards, or take `--workspace DIR`.

**Versions.** A new workspace pins the ortel minor version that created it (for example `^0.1`). Another version can
read and validate it but won't write to it, and a workspace whose data layout is newer than the tool asks you to
upgrade. Change the pin in `ortel-workspace.json` on purpose when you upgrade.

## Develop

```
just check     # gofmt, go vet, go test, go build (what CI runs)
just test
just build     # ./ortel
```

Read [CLAUDE.md](CLAUDE.md) for the rules every change follows, and [docs/design.md](docs/design.md) for the full
design.

## Layout

```
cmd/ortel/           the CLI
internal/semver      versions and the ranges a workspace can pin
internal/workspace   find, create and read workspaces and projects
internal/validate    schema and rule checks
internal/jsonout     deterministic JSON writing
schemas/             JSON schemas for every file ortel reads or writes (embedded in the binary)
templates/           what `ortel init` writes
briefs/              agent briefs per job kind (from Phase A2)
skills/ortel/        the /ortel skill for Claude Code
.claude-plugin/      Claude Code plugin and marketplace manifests
viewer/              the static viewer (from Phase A3)
docs/design.md       the design
```
