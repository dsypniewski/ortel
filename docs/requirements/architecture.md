# Architecture and design requirements

How Ortel must be put together. The details and reasons are in [design.md](../design.md) sections 3, 6 and 9.

## Where things live

- **AR-1** *(done, user)* The tool repository (`dsypniewski/ortel`) holds everything needed to run Ortel: the
  CLI, the viewer, agent briefs, the skill and plugin, schemas, templates, and later reusable workflows and an MCP
  server.
- **AR-2** *(done, user)* The tool repository never holds project data. Test fixtures are created in temporary
  folders by the tests.
- **AR-3** *(done, user)* Projects and their data live in workspaces. A workspace is any folder with an
  `ortel-workspace.json`. It may be a git repository with one or more projects, one of many such repositories, or a
  local folder that is never pushed.
- **AR-4** *(done)* Commands find the workspace from the current folder upwards, or take `--workspace DIR`. One
  machine can have several workspaces, and one workspace can have several projects. Projects never share data.
- **AR-5** *(done)* The store is the project's `data/` folder in the workspace. Clones, facts, indexes,
  checkouts, environments, jobs and built sites are rebuildable caches under the workspace's `.cache/`, which is
  never committed.

## Parts

- **AR-6** *(done)* The `ortel` CLI does all deterministic work, with no model: ingest, facts, indexing, planning
  agent jobs, validating agent output, building the viewer's data. It runs anywhere: inside an agent's container,
  in CI, or on a laptop.
- **AR-7** *(done)* Agents do everything that needs judgment (naming, grouping, describing, explaining). Each job
  is one agent session with a narrow brief, and the agent reads the code itself with its own tools.
- **AR-8** *(done)* Go never calls a model. Anything that needs judgment is an agent job: a brief in `briefs/` plus
  a schema for its output.
- **AR-9** *(done)* The viewer is a static client with no backend of its own. It reads only the data the CLI
  builds for it (`window.ORTEL_DATA`, `schemas/view.schema.json`). It can be served locally (`ortel serve`) or
  built as static files (`ortel build-site`), which also work from `file://`.
- **AR-10** *(done)* Anything the viewer shows that can be worked out in Go is worked out in Go
  (`internal/view`), not in the viewer.
- **AR-11** *(partial)* A query layer sits over the store and is exposed as CLI subcommands, an MCP server for
  agents, and the JSON the viewer reads. Today it is only the viewer's data, built on demand and never stored.
- **AR-12** *(planned)* Actions in the viewer that need reasoning ("Explain this") start an agent job through a
  GitHub workflow or a scheduled task. The viewer then picks up the result from the store.

## Stability rules

These hold for every analysis (design section 9):

- **AR-13** *(done)* Element ids are permanent, never reused, and change only through lineage events.
- **AR-14** *(done for the map; planned B for history)* Each analysis edits the previous state and never
  regenerates it.
- **AR-15** *(done)* Every relation and every ownership claim cites evidence at a specific commit.
- **AR-16** *(done)* Facts and agent outputs are cached by the hashes of their inputs. A job whose inputs haven't
  changed is never run again.
- **AR-17** *(planned C)* People's overrides are inputs to later analysis, applied last, and survive re-runs.
- **AR-18** *(planned B)* Layout positions are keyed by element id, never by name or path, so boxes stay put across
  time.

## Running on cloud agents

- **AR-19** *(done, user)* Ortel doesn't run on a server with a GPU. It relies on Claude Code cloud agents:
  short-lived sessions in sandboxed containers.
- **AR-20** *(done)* Jobs are small (minutes, not hours) and idempotent: keyed by their inputs, so running one
  again costs nothing when its output already exists.
- **AR-21** *(done)* Anything an agent doesn't push to the workspace is lost when its container goes away.
- **AR-22** *(planned D)* A coordinator session plans the jobs, starts worker sessions for independent jobs, merges
  their results and moves to the next dependent step. Epochs run in order. Jobs within an epoch run in parallel.
  Fewer workers that each do several jobs are preferred, because concurrent clones are limited.
- **AR-23** *(done)* Several agents can work on independent jobs side by side. When they do, they only check their
  output, and one coordinator applies the results one at a time.
- **AR-24** *(planned)* On-demand jobs can be started from Claude Code (the `/ortel` skill), from the viewer, from a
  pull request workflow, or by a scheduled (for example nightly) task that works within a job budget.

## Stack

- **AR-25** *(done)* The CLI is written in Go, as a single static binary.
- **AR-26** *(done)* The viewer is plain HTML, CSS and JavaScript with no build step, embedded in the binary. It
  uses one vendored library, elkjs, for layout. Revisit this if the timeline and time travel outgrow it.
- **AR-27** *(done)* No database server. A SQLite index may be built from the store when fast queries are needed,
  but it is never committed.
- **AR-28** *(done)* Schemas, templates, briefs and the viewer are embedded in the binary, so `go build` is all it
  takes to build the tool.
