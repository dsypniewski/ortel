# Ortel

**A stable map of a system's codebases and how they got that way.**

Ortel reads a project's repositories (one or many) and builds a map you can open box by box: the system, its
containers, components, interfaces, datastores and outside services. It keeps that map stable across refreshes and
history. A timeline shows what each commit, range or pull request changed. The deterministic work is done by the
`ortel` CLI; the judgment (naming, grouping, explaining) is done by Claude Code agents, with every claim backed by
evidence in the code.

The name comes from Abraham Ortels (Ortelius), who made the first modern atlas in 1570.

> **Status: Phase A3, the viewer.** Workspaces, ingest, facts, the map (written by an agent, checked by the CLI)
> and a viewer you can browse it in work. The timeline comes next. See [the build order](docs/design.md#10-build-order-and-milestones).

## How it's organised

- **This repository** holds everything needed to run Ortel: the CLI, the schemas, the agent briefs, the Claude Code
  skill and plugin, and the viewer. It holds no project data.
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
ortel ingest          # blobless clones of the project's repositories, into .cache/
ortel facts -v        # facts at the branch head: languages, build units, contracts, deployment
ortel facts --at v1.0 --repo shop-api   # facts at another commit
ortel map prepare     # plan a map job for an agent (in Claude Code, /ortel map does the whole thing)
ortel map check FILE  # check the agent's proposal against the rules and the facts
ortel map apply FILE  # write it as the project's map, data/model/
ortel map show        # the map as a tree
ortel serve           # browse the map at http://127.0.0.1:7878/
ortel build-site -o site/   # the same viewer as static files: open site/index.html or host the folder anywhere
ortel validate        # schemas, ids, versions, map rules; exit code 1 on errors
ortel workspace       # what this folder belongs to
ortel version
```

Commands find the workspace from the current folder upwards, or take `--workspace DIR`.

**Facts** are what the code says without any judgment: imports, entry points, environment variables read and set,
gRPC services served and called, HTTP routes, declared dependencies, proto services and messages, Dockerfiles,
Kubernetes objects, kustomize, skaffold, Helm and Terraform. Go is parsed with the standard library's parser; the
other languages (Python, JS/TS, Java, C#) with line patterns. Facts are cached by file content, and a whole snapshot
by tree, so a re-run on an unchanged tree takes milliseconds and always gives identical bytes. They live under
`.cache/` because they can be rebuilt at any time; the agent-written map built on them (Phase A2) goes in `data/`.

**The map** is written by an agent following [briefs/map.md](briefs/map.md): elements (system, containers,
components, interfaces, datastores, infrastructure, externals, actors) with permanent ids, the files each one owns,
and relations between them. The CLI checks every proposal before it is written: ids are well formed and never
reused or silently dropped, parents fit, every file has exactly one owner, and every claim cites a file that exists
and, where it names one, a fact the facts actually hold. The map lives in `data/model/map.json`, with every id ever
used in `data/model/elements.json`.

**Versions.** A new workspace pins the ortel minor version that created it (for example `^0.1`). Another version can
read and validate it but won't write to it, and a workspace whose data layout is newer than the tool asks you to
upgrade. Change the pin in `ortel-workspace.json` on purpose when you upgrade.

## Develop

```
just check     # gofmt, go vet, go test, go build (what CI runs)
just test
just build     # ./ortel
```

Read [CLAUDE.md](CLAUDE.md) for the rules every change follows, [docs/requirements/](docs/requirements/) for what
Ortel must do, and [docs/design.md](docs/design.md) for the full design.

## Layout

```
cmd/ortel/           the CLI
internal/semver      versions and the ranges a workspace can pin
internal/workspace   find, create and read workspaces and projects
internal/validate    schema and rule checks
internal/jsonout     deterministic JSON writing
internal/gitx        blobless clones, tree listings, batched blob reads (shells out to git)
internal/facts       fact extractors per file type, build units, snapshots and their cache
internal/model       the map: elements, ownership of files, the rules, the id registry
internal/mapjob      map jobs: manifest, facts digest, brief and source checkout for the agent
internal/index       runs each language's SCIP indexer and reads calls and the class hierarchy from the indexes
internal/describe    describe jobs: plan, check and merge what agents write about elements, files and declarations
internal/view        what the viewer reads: the map, facts per element, the code, links between code, descriptions
internal/testrepo    fixture git repositories for tests
schemas/             JSON schemas for every file ortel reads or writes (embedded in the binary)
templates/           what `ortel init` writes
briefs/              agent briefs per job kind (embedded in the binary)
skills/ortel/        the /ortel skill for Claude Code
.claude-plugin/      Claude Code plugin and marketplace manifests
viewer/              the static viewer: plain HTML, CSS and JavaScript plus vendored elkjs, embedded in the binary
docs/design.md       the design
docs/requirements/   the requirements, one file per type
```
