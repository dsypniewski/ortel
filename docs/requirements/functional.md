# Functional requirements

What each part of the CLI must do. The command reference is in the [README](../../README.md).

## Workspaces and projects

- **FR-WS-1** *(done)* `ortel init [--workspace DIR] <name>` creates a project (`project.json` with its
  repositories, their roles and branches) and the workspace file when it's new, plus a README and a `.gitignore`
  that ignores `.cache/`.
- **FR-WS-2** *(done)* `ortel workspace` says which workspace and projects the current folder belongs to.
- **FR-WS-3** *(done)* `ortel validate` checks every data file against its schema plus the map rules, ids and
  versions. It exits with code 1 when there are errors.
- **FR-WS-4** *(done)* Until Phase D, a project has exactly one main repository (plus supporting ones). The
  layout already allows several.

## Ingest

- **FR-IN-1** *(done)* `ortel ingest` makes blobless bare clones of the project's repositories under `.cache/`, and
  fetches again on later runs.
- **FR-IN-2** *(planned B)* Ingest reads the first-parent history with full messages, renames and numstat, and the
  trees of first-parent commits, without blobs. Every run after the first is incremental.

## Facts

- **FR-FA-1** *(done)* `ortel facts [--at REV]` lists the tree, fetches only the blobs an extractor reads (in one
  request), and writes a snapshot of every file's facts.
- **FR-FA-2** *(done)* Facts are what the code says without judgment: imports, declarations with their first and last
  lines (including constructors and code that runs when the file loads), entry points, environment variables read
  (with every line) and set, gRPC services served and called (with every line), the functions a Node server binds to
  each rpc, HTTP routes, declared dependencies, proto services and messages, Dockerfiles, Kubernetes, kustomize,
  skaffold, Helm and Terraform. Generated files are marked.
- **FR-FA-3** *(done)* There is one extractor per file type: Go (standard library parser), go.mod, proto,
  Terraform, package.json, JS/TS, Python and requirements files, Java, Gradle, Maven, C#, csproj, Dockerfile, YAML.
- **FR-FA-4** *(done)* An extractor's output depends only on the file's contents. Changing what it emits raises its
  version.
- **FR-FA-5** *(done)* Build units are derived from the facts: Go modules and binaries, Node packages, Python apps,
  Gradle and Maven projects, .NET projects, container images, Terraform modules, Helm charts, kustomizations,
  Kubernetes workloads.
- **FR-FA-6** *(done)* Test files are recognised by each language's conventions (`facts.IsTestFile`).
- **FR-FA-7** *(done)* Facts never establish calls between declarations (see CA-1).

## The map

- **FR-MAP-1** *(done)* `ortel map prepare` writes an agent job: the manifest, the brief, a Markdown digest of the
  facts, the facts snapshot, and a checkout of the source. Preparing twice gives the same job.
- **FR-MAP-2** *(done)* `ortel map check FILE` (or `-` for standard input) checks a proposal against the rules
  ([agents.md](agents.md)) and the facts, and reports every problem.
- **FR-MAP-3** *(done)* `ortel map apply FILE` writes the map and the id registry, only when the proposal passes.
- **FR-MAP-4** *(done)* `ortel map show` prints the map as a tree, with file counts and relations.
- **FR-MAP-5** *(done)* In Claude Code, `/ortel map` runs the whole job.
- **FR-MAP-6** *(planned A5)* Refreshing the map later edits the existing map: it keeps ids and records renames,
  splits, merges and retirements.

## Indexing (calls and class hierarchy)

- **FR-IX-1** *(done, user)* `ortel index [-at REV] [-force] [PROJECT]` finds the units of a repository (Go
  modules, npm packages, Python projects, .NET solutions and projects, Gradle and Maven builds), checks the commit
  out, and runs each language's SCIP indexer: scip-go, scip-typescript, scip-python, scip-dotnet, scip-java.
- **FR-IX-2** *(done, user)* When a language's indexer or runtime isn't installed, that language is skipped with a
  warning that links to its setup instructions in [docs/indexing.md](../indexing.md). The other languages are still
  indexed.
- **FR-IX-3** *(done)* Units already indexed are kept, and only missing ones run. `-force` indexes everything again.
- **FR-IX-4** *(done)* When an indexer fails, the end of its output is printed and the whole log is kept next to
  the manifest.
- **FR-IX-5** *(done, user)* Before indexing, Ortel installs the code's dependencies so the indexers can resolve
  libraries:
  - JavaScript/TypeScript: `npm ci` (or `npm install` without a lockfile) with install scripts off. Ortel writes a
    `tsconfig.json` for packages that have none.
  - Python: a virtual environment per project under `.cache/envs/`, with its requirements (or the project itself)
    installed by pip. The indexer runs inside it.
  - Go, .NET and Java: the indexer downloads dependencies the way the build does.
  - When an install fails, the unit is still indexed, without those libraries. The manifest records the outcome.

## Descriptions

- **FR-DE-1** *(done, user)* `ortel describe prepare [-all] [-max N]` plans description jobs of a bounded size.
  Each job is a skeleton: the output with every text empty, keyed by element id, file path and declaration key.
  Only elements and files that have no description, or whose file changed, are planned, unless `-all` is given.
- **FR-DE-2** *(done)* `ortel describe check FILE` makes sure a job's output covers exactly its skeleton, within
  the length limits.
- **FR-DE-3** *(done)* `ortel describe apply FILE` merges a checked job into `data/model/descriptions.json` and
  drops descriptions of files that no longer exist.
- **FR-DE-4** *(done)* Several jobs can be filled in by agents side by side and applied one after another.

## The viewer's data and the site

- **FR-VW-1** *(done)* The CLI builds the viewer's data: the map; for each element what the facts say about the
  files it owns (file counts, languages, build units, gRPC services served and called, routes, environment
  variables); every file with its owner; web links to GitHub or GitLab; the code inside each element (files and
  declarations); the links between code; the descriptions; and the index status.
- **FR-VW-2** *(done)* `ortel build-site -o DIR` writes `index.html`, `app.js`, `style.css` and `data.js`, plus the
  vendored layout library. The data is a script, so the site works from `file://`.
- **FR-VW-3** *(done)* `ortel serve` serves the same viewer locally and rebuilds the data on every page load.
- **FR-VW-4** *(done)* Each declaration has a role when it has a special one: where the program starts (main),
  what runs when a package loads (Go's init), constructors (Python's `__init__`), and tests.
- **FR-VW-5** *(done)* Texts written for another version of a file are left out of the viewer's data.

## Timeline and changes (Phase A4/A5)

- **FR-TL-1** *(planned A4)* A commit index with file lineage across renames.
- **FR-TL-2** *(planned A4)* Commits and ranges are placed on the map mechanically, through owned paths and file
  lineage: picking one lights up what changed, including renamed files.
- **FR-TL-3** *(planned A4)* Diffs are loaded only when opened.
- **FR-TL-4** *(planned A5)* `ortel explain <sha | range | PR>` plans an agent job that says what a change means
  for the system: the elements it affects and its risk. Results are cached.
- **FR-TL-5** *(planned A5)* When the mechanical step finds structural signals (a new build unit, a contract, a
  Terraform module), it flags a missed key moment and offers to promote it.

## Full history (Phase B)

- **FR-HI-1** *(planned B)* Pass 1 scores every commit from metadata, trees and small manifest files (structural
  changes, contract files, dependency changes, infrastructure, renames, churn spikes, tags, message cues, gaps,
  cross-repository signals). It merges nearby candidates into windows and picks where the structure has settled.
- **FR-HI-2** *(planned B)* One agent per repository reviews its top candidate windows, and a project agent
  merges them into epochs. Target 20 to 40 epochs per project. The first commit and HEAD are always included.
- **FR-HI-3** *(planned B)* Epoch 1 gets a full analysis. Later epochs are analysed incrementally: only changed
  subtrees are summarised again, and a reconciliation step returns operations (keep, update, create, retire,
  rename, split, merge, move_repo, port), each citing evidence.
- **FR-HI-4** *(planned B)* Each era gets a story of at most 100 words about what changed architecturally.
- **FR-HI-5** *(planned B)* HEAD is a live epoch that is updated incrementally. A new epoch is proposed when the
  commits since the last one reach a threshold score.

## People (Phase C)

- **FR-PE-1** *(planned C)* Notes on elements, relations, epochs and commits, from the viewer, the CLI and the
  skill.
- **FR-PE-2** *(planned C)* Overrides, applied last and kept across re-runs.
- **FR-PE-3** *(planned C)* A deployment view: what runs where.
- **FR-PE-4** *(planned C)* Search across elements, contracts, commits and notes.
- **FR-PE-5** *(planned C)* Ask: an agent answers questions grounded in the state and in the source at that commit,
  with citations to `path@sha`.

## Multiple repositories (Phase D)

- **FR-MR-1** *(planned D, user)* Support for multiple repositories comes last, after notes and the other ways
  people interact with the store.
- **FR-MR-2** *(planned D)* Shared-commit detection, a shared timeline across repositories, contract linking
  across repositories (protos, OpenAPI, topics, Terraform), and lineage across repositories (split, extraction,
  port).
- **FR-MR-3** *(planned D)* A coordinator with workers, a nightly scheduled task, and pull request workflows.

## Query API (later)

- **FR-QY-1** *(planned)* `timeline`, `state(at)`, `diff(from, to)`, `change(sha | range | pr)`, `element(id)`,
  `search(text)`, `ask(question, at, focus)`, `annotate` and `override`, through the CLI, an MCP server and the
  viewer's data.
