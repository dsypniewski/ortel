# Ortel: design proposal

*Ortel: from Abraham Ortels (Ortelius), who made the first modern atlas. A store of how a system, in one repository or several, is built and how it got that way, plus a viewer on top of it.
Atlas was the inspiration; this design starts fresh.*

---

## 1. Goals and constraints

**For:** the author first, then others. The jobs it should do:
- understand how the system is designed and how its pieces interact;
- explore parts of the system that are still unfamiliar;
- look at a change (a PR, a commit, a range of commits) visually, against the system as it was at that time.

**Constraints:**
| | |
|---|---|
| Product | The **store** is the product. The viewer is a separate client of it. |
| Scale | 1–10 repos per project; hundreds to thousands of commits per repo |
| Repo shapes | Several service repos; a monorepo plus an infrastructure repo; or one repo alone |
| Automation | Fully automatic. People add notes and corrections afterwards. |
| Compute | **No model server and no GPU.** The reasoning is done by **Claude Code cloud agents**, which are short-lived sessions in sandboxed containers. Deterministic work runs as a CLI inside those same containers, or in CI. |
| Cost model | Deep (agent) analysis only at key points. Commits between them are analysed **when someone asks**, or by a scheduled agent, and the results are cached. |

**Not goals (for now):** analysing every branch (main/first-parent only, plus PRs on request), live editing, a
general code search engine.

---

## 2. What real repositories look like

Real systems rarely match a tidy picture. These patterns are common, and each one shapes the design. All of them
can be found from history and file structure alone, which is exactly what pass 1 gets from a blobless clone (full
history and trees, no file contents; cloning several large repos this way takes seconds).

1. **Repos share history.** A monorepo is often split by copying it and deleting different halves, so two repos
   end up with the same root commit and thousands of shared commits. The store must:
   - store each commit once, even when several repos contain it;
   - model **split** and **extraction** events between repos as first-class history events.

   A split is often the most important moment in a system's history, and it can be found from metadata alone.

2. **Contract files cross repo boundaries, and they show porting work.** API definitions (`.proto`, OpenAPI) are
   copied between repos when a public API is published separately, or when a service is reimplemented on a new
   platform. Identical file names and blob hashes turning up in another repo reveal the port.

3. **Infrastructure is a first-class part of the system.** Terraform, CI pipelines, Kubernetes manifests and build
   files often make up a large share of the files. The model needs a **deployment view** (what runs where), not
   just a code view.

4. **Commit message quality varies by era and by repo, so pass 1 can't rely on subjects alone.**
   - Repos that merge pull requests often have subjects like `Merge pull request #123 from org/branch`; the real
     title is in the **body**.
   - Repos using conventional commits (`feat(billing): …`) have scopes that map well onto components.
   - Ticket keys (`PROJ-541`) link commits to issue trackers.

5. **Structure changes mark the eras.** Following when top-level folders appear and disappear already gives a
   rough timeline: a restructure into a build tool's layout, a new language arriving, a new service folder, a
   monorepo split, a rebuild on a new platform. Pass 1 should produce such a table automatically, then refine it
   with more signals (section 5.2).

6. **Activity moves between repos over time.** An old repo fades to a few commits a quarter while its successor
   takes over. The shared timeline has to make "where the work is happening" visible, which is a lane per repo
   with a density display.

---

## 3. Architecture

There are two kinds of place things live, and none of the parts is a long-running server:

- **The tool repo (`dsypniewski/ortel`)** holds everything needed to *run* Ortel: the CLI, the viewer, the agent briefs, the
  skill, the schemas, and reusable workflows. It holds no project data.
- **Workspaces** hold *projects*: their definitions and their data. A workspace is just a folder with a
  `ortel-workspace.json`. It can be:
  - a git repo with one project or several;
  - one of many such repos (for example one per team or customer);
  - a local folder that is never pushed anywhere.

```
 ┌──── tool repo: ortel ──────────────────────┐      ┌──── workspace (repo or local folder) ─────────┐
 │ cmd/ internal/ viewer/ briefs/ skills/     │      │ ortel-workspace.json  (pins ortel version)    │
 │ schemas/ mcp/ .github/workflows (reusable) │      │ <project>/project.json  notes/  overrides/    │
 │ releases: binaries + Claude Code plugin    │      │ <project>/data/ …                             │
 └───────────────────┬────────────────────────┘      └──────▲────────────▲──────────────────▲────────┘
                     │ pinned version                      │ push       │ push             │ read
 ┌─────┴──────┐  ┌─────┴──────────────────┐  ┌────┴─────────────────────┐
 │ ortel CLI │  │ Cloud agents           │  │ Viewer (static site,     │
 │ (determin- │  │ (Claude Code sessions) │  │ built from the store)    │
 │ istic: in- │◄─┤ run the CLI, then do   │  │ "Explain this" ─► starts │
 │ gest, facts│  │ the reasoning jobs     │  │ an agent job ────────────┼──► agents
 │ pass 1,    │  │ (analysis, reconcile,  │  └──────────────────────────┘
 │ validate)  │  │ explain)               │
 └────────────┘  └─────────▲──────────────┘
                           │ started by: a scheduled task, a button in the viewer,
                           │ a GitHub workflow, or a person in Claude Code ("/ortel explain <sha>")
```

- **`ortel` CLI (deterministic, no model):**
  - ingests repos as blobless clones and extracts facts;
  - runs pass 1 scoring and epoch selection;
  - computes structural diffs and the Merkle reuse plan;
  - writes **job manifests** (work orders for agents);
  - **validates** what agents write back.

  It runs anywhere: inside an agent's container, in GitHub Actions, or on a laptop.
- **Cloud agents** do everything that needs judgment. Each job is one agent session with a narrow brief: the
  manifest, the previous state, and the repos checked out at the right commits. The agent reads code itself with
  its own tools (git, grep, reading files). That is better than feeding pre-chunked text to a model, and it removes
  most of the map-reduce machinery the local-model version needed.
- **The store is the workspace:** `<project>/data/` inside a workspace.
  - When the workspace is a git repo, you get versioning, a diff of every analysis, review by pull request when
    wanted, and an audit trail. Cloud agents can reach it.
  - When it is local only, everything still works, but only agents that can see that folder can run jobs (section 6).

  Data is stored as deterministic, sorted, sharded JSON/NDJSON. A SQLite index can be *built* from it whenever fast
  queries are needed (by the viewer build or by agents), but it is never committed. See 4.6 for both layouts.
- **Viewer:** built from the tool repo's `viewer/` and pointed at a workspace in one of three ways:
  - `ortel serve <workspace>`: a local preview, which works for local-only workspaces;
  - `ortel build-site <workspace>`: a static bundle of viewer plus data, published as a private artifact or on
    internal hosting;
  - CI in the workspace repo that does the same on every data change.

  It has no backend of its own. Actions that need reasoning start an agent job (section 5.4).
- **Query layer:** a small library over the store, exposed three ways: CLI subcommands, an MCP server for agents,
  and the JSON files the viewer reads.
- **GitHub metadata:** PR titles, descriptions and review state through `gh`, which is already set up in cloud
  sessions.

**Stack recommendation:**
- `ortel` CLI in **Go**: a single static binary, and fast git and tree-sitter bindings.
- Viewer in plain JavaScript with no build step, embedded in the binary (changed from TypeScript/React in A3; see
  section 10).
- No database server; SQLite only as a derived index.

---

## 4. Data model (the store)

### 4.1 Time

| Entity | Meaning |
|---|---|
| `commit` | One row per sha, shared across repos. Fields: tree, parents, author, author and committer dates, full message, PR number, ticket keys |
| `repo_commit` | Which repo and branch contain the commit, and its first-parent position there |
| `key_point` | A selected moment in one repo: `(repo, sha, score, signals[], title, summary)` |
| `epoch` | A cross-repo moment, a **vector of key points** (one sha per repo, or "absent"), with a date, title and summary. The shared timeline is a list of epochs. |
| `era` | The span between two epochs, with a short story of what changed in it |

Cross-repo alignment rule: for each repo, an epoch picks the last first-parent commit whose **committer date** is
at or before the epoch time. Hard anchors override clocks:
- shared commits (the split);
- identical blobs appearing in another repo (the proto port);
- dependency version bumps that reference another repo's release.

### 4.2 The system model: elements with stable IDs

An **element** is anything a person would name on a diagram. Its identity is permanent; its content varies over
time.

| Element kind | Examples (an online shop) |
|---|---|
| `system` | The shop platform; the warehouse system |
| `container` (deployable/runnable) | `storefront` web app, `api` gateway, `order-service`, `payment-service`, `email-worker`, admin console, CLI |
| `component` | A meaningful group inside a container: cart, pricing rules, permission model, payment provider adapters |
| `interface` | gRPC services from protos, OpenAPI operations, message topics, scheduled events, the public API |
| `datastore` | Postgres, Redis, object storage, a data warehouse |
| `infra_resource` | Groups of Terraform resources: Kubernetes clusters, serverless functions, networks, IAM |
| `external` | Payment provider, email delivery service, shipping carrier API |
| `actor` | Customers, support staff, partner integrations |

Supporting tables:

- `element(id, kind, first_seen_epoch, retired_epoch)`: the id is a **slug that is never reused** (for example
  `shop.order-service`).
- `element_version(element_id, valid_from_epoch, valid_to_epoch, name, summary, details, owned_paths[],
  repo, confidence, analysis_id)`: what the element was during one era.
- `relation_version(from, to, kind, protocol, valid_from, valid_to, evidence[])`. Kinds: `calls`, `publishes`,
  `subscribes`, `reads`, `writes`, `deploys`, `runs_on`, `implements`, `exposes`. Evidence points at facts (an
  import, a proto client call, a Terraform reference), each at a specific commit.
- `lineage_event(kind, from_ids[], to_ids[], epoch, evidence)`. Kinds: `created`, `renamed`, `split`, `merged`,
  `moved_repo`, `ported` (reimplemented elsewhere, such as an order service rewritten for a new platform),
  `retired`.
- `file_lineage(file_id, repo, path, from_sha, to_sha)`: file identity across renames, and across repos when
  blobs match.

### 4.3 Facts (deterministic, cached per blob or tree hash)
| Fact | Source |
|---|---|
| Imports and modules | Tree-sitter for Go, Java, TS/JS, Python; `go.mod`, Gradle, Bazel `BUILD`, `package.json` |
| Build units | Bazel targets, Gradle projects, Go `main` packages, `Dockerfile`s, Lambda handlers: **these become containers** |
| Contracts | `.proto` (services, rpcs, messages), OpenAPI, sqlc/SQL schemas, gorm models |
| Contract usage | Generated stub imports, gRPC client construction, HTTP clients against OpenAPI paths, topic names |
| Deployment | Terraform resources and module graph, Cloud Build / GitHub Actions workflows, k8s manifests, Ansible roles |
| Externals | Hosts, SDK packages, provider driver folders |
| History metrics | Churn per path, co-change pairs, authors per path, PR and ticket references |

All facts are keyed by blob sha (file facts) or tree sha (folder rollups). **A subtree whose hash hasn't changed
between two key points reuses every fact and every agent summary below it.** This Merkle reuse is what keeps deep
analysis at many key points affordable: later epochs only start agent jobs for clusters that changed.

### 4.4 People's input
- `note(element_id | relation_id | epoch_id | commit, time_range, author, text)`: free annotations.
- `override(target, field, value, author)`: corrections such as "rename this", "merge these two", "this isn't a
  key moment", "add this key moment". **Overrides are inputs to later analysis, not edits to its output**, so they
  survive re-runs.

### 4.5 Provenance
Every row an agent produces links to an `analysis` record with:
- the job id and kind;
- the agent session link;
- the model reported by the session;
- the brief or template version;
- the hashes of its inputs;
- the time and a confidence score.

The git commit that added it is a second audit trail. Re-running a job with a better model or brief replaces the
outputs but keeps the ids.

### 4.6 Layout: the tool repo and workspaces

**Tool repo** (`dsypniewski/ortel`; everything needed to run it, and no project data):
```
ortel/
  go.mod  justfile  README.md  CLAUDE.md  docs/design.md
  cmd/ortel/                 CLI: init, ingest, facts, pass1, plan, validate, migrate, index, explain, serve, build-site
  internal/                   git, facts/<lang>, signals, epochs, model, store, jobs, validate, query
  mcp/                        MCP server over the query layer
  schemas/                    JSON schemas for every data file and job output (versioned with the tool)
  briefs/                     agent briefs per job kind (versioned with the tool)
  skills/ortel/SKILL.md      the /ortel skill
  .claude-plugin/             Claude Code plugin: skill + MCP server config, so `/plugin install` sets up a machine
  viewer/                     static site: plain HTML, CSS and JavaScript, embedded in the binary
  .github/workflows/          the tool's own CI and releases, plus reusable workflows (`workflow_call`) for workspaces
  templates/                  what `ortel init` writes: workspace README and .gitignore, project skeleton (later: caller workflows)
  testdata/                   scripted fixture repos for golden tests
```
Releases are tagged (`v0.x.y`) with prebuilt binaries for linux/macOS (amd64/arm64), so agents and CI can download
the CLI instead of building it.

**Workspace** (a git repo, or just a local folder):
```
my-workspace/
  ortel-workspace.json       { "ortel": "^0.4", "projects": ["acme"], "remote": "git" | "local" }
  .gitignore                  .cache/ (source clones, per-blob facts, SQLite index, built site)
  .github/workflows/          thin callers of the tool's reusable workflows (only if it's a GitHub repo)
  acme/
    project.json              repos (URL, branch, role), aliases, path exclusions, epoch budget, settings
    notes/  overrides/        what people add
    data/
      meta.json               schema version, ortel version that last wrote, build date
      timeline/commits/<repo>/<shard>.ndjson   timeline/epochs.json   timeline/eras.json
      facts/<repo>/trees/<sha>.json            per-tree rollups + agent summaries (the Merkle cache)
      model/elements.json  model/versions/<epoch>.json  model/relations/<epoch>.json  model/lineage.json
      changes/<base-tree>..<head-tree>.json    cached explanations of commits, ranges and PRs
      jobs/queue/  jobs/done/                  job manifests and results
```

**How the two connect:**
- **Version pinning:** `ortel-workspace.json` names the tool version range it needs. The CLI refuses to write to a
  workspace whose schema is newer than it understands. It offers `ortel migrate` when the workspace is older. Every
  job result records the exact tool version that produced it.
- **Agents fetch the tool at the pinned version**, as a release binary or by building that tag. A job is therefore
  always checked by the same validator that planned it, even while the tool repo moves on.
- **Finding the workspace:** the CLI and the skill look for `ortel-workspace.json` in the current folder and its
  parents, or take `--workspace <path>`. One machine can have several workspaces, and one workspace can have several
  projects.
- **CI:** a workspace repo's workflows are a few lines each, calling the tool's reusable workflows (`validate`,
  `build-site`, `explain`, `pr-explain`, `nightly`) with the pinned version. Fixing a workflow in the tool repo fixes
  it for every workspace.
- **Not committed in a workspace:** clones of the source repos, per-blob facts (deterministic, quick to recompute,
  and the bulk of the size), the SQLite index and the built site. All of these go under `.cache/`.
- **Size:** for a project of a few repos, tens of MB of data over years, which is fine for git.
- **Visibility:**
  - Workspaces hold analysis and short excerpts of private code, so a workspace for private code must be
    **private**.
  - The tool repo holds no project data, so it can be private now and opened up later with nothing to remove.

**Workspace kinds and what each allows:**
| Workspace | Cloud agents (coordinator, workers, nightly, viewer "Explain") | Local Claude Code | Sharing |
|---|---|---|---|
| GitHub repo | Yes: they clone it and push results | Yes | Through the repo and the published site |
| Other git remote | Yes, if the cloud environment can reach the host | Yes | Through the remote |
| Local folder only | **No direct access.** Cloud agents can't see a local disk. Options: run jobs in a local Claude Code session; connect a cloud session to the folder through Remote Control; or use a scratch branch on a remote for the run and pull the results back | Yes | Export a site bundle |

**Adding a project:** `ortel init [--workspace DIR] <name>` writes a `project.json` skeleton (and the workspace file, if
it's new). Projects never share data, but they share the tool, the briefs and the viewer.

---

## 5. Pipeline

### 5.1 Stage 0: ingest
For each repo: clone blobless (or fetch), read `git log --first-parent --raw -M --numstat` with full messages, and
read the trees of the first-parent commits (`ls-tree -r`, no blobs). Find shared commits by sha and mark them
once. For a handful of repos this takes **seconds to a few minutes**, and every later run is incremental.

### 5.2 Stage 1: pass 1, finding key moments (cheap: the CLI scores, a few agents review)

**Signals for each commit**, all from metadata, trees and a few small files:

| Signal | Weight idea |
|---|---|
| Structural: a top-level or second-level folder appears or disappears; a new build unit; a new Dockerfile, Lambda or `main` | high |
| A new or removed **contract file** (`.proto`, OpenAPI, schema migration folder) | high |
| Changes to dependency manifests (`go.mod`, `package.json`, Gradle, `MODULE.bazel`): new or removed direct dependencies. These are small blobs, fetched on demand. | high |
| Infrastructure: a new Terraform module or environment; a cloud provider appears | high |
| Rename/move volume (the share of files renamed) | medium |
| Churn spike (rolling z-score of lines and files changed) | medium |
| Tags and releases, version bumps | medium |
| Message cues: `migrate`, `remove`, `split`, `deprecate`, `cutover`, conventional `feat!`/`BREAKING`, a new conventional scope appearing | medium |
| Gaps: the first commit after a long quiet period | low |
| **Cross-repo:** shared-commit boundaries, blobs that turn up in another repo, a new repo's first commit, an activity hand-off between repos | very high |

**Agent review of the candidates, not a pass over every commit:** the CLI scores every commit (tens of thousands is fine) with no
model at all. Then **one agent per repo** gets that repo's top ~100 candidate windows:
- the folder and manifest changes in each window;
- the full messages, using PR merge bodies rather than `Merge pull request` subjects;
- the commit volume.

It confirms, merges or drops candidates and gives each a title. A final **project agent** merges the per-repo
results into epochs. That's under 10 agent jobs for the whole of pass 1, instead of a model call per commit.

**Selection:**
1. Score each commit and merge nearby candidates into a **window** (for example 14 days). A restructure is often
   10 commits, not 1.
2. In each window, pick the commit where the structure has settled (the end of the burst).
3. Per repo, keep the top N windows with a minimum spacing. Then merge across repos into **epochs**: windows within
   about 2 weeks of each other across repos become one epoch.
4. Target **20–40 epochs for the whole project**. Always include the first commit of each repo and the current
   HEAD.
5. The output is the `epoch` table plus a short machine-made rationale for each: "folders X and Y appeared, protos
   Z were added, `go.mod` gained `aws-sdk-go-v2`".

### 5.3 Stage 2: deep analysis at each epoch (agent jobs, done once)

Analysis goes **in time order and incrementally**. This is the rule that keeps the representation stable.

1. **Epoch 1, full analysis.** Fan out by build unit, then synthesise:
   - The CLI lists the build units (Go `main` packages, Gradle projects, Bazel targets, frontends, Terraform root
     modules) and the facts for each.
   - It writes **one job per cluster** of about 5–20 build units. Each agent:
     - checks the repo out at the epoch sha (`git worktree`);
     - reads what it needs;
     - returns component summaries and evidence for its units.

     The results are cached by the cluster's tree hashes.
   - A **synthesis** agent gets every cluster result plus the contracts and the deployment facts, and proposes
     elements and relations. It can't add an edge unless a fact backs it, or it marks the edge `inferred` with lower
     confidence.
2. **Epoch N > 1, incremental analysis.**
   - Compute the structural diff from epoch N-1: which subtrees changed, which contracts, build units and
     Terraform modules.
   - Re-summarise only the changed subtrees. Everything else is reused through the Merkle cache.
   - A **reconciliation** step gets the previous element set plus the diff and must return *operations*, not a
     fresh model:
     - `keep(id)`, `update(id, fields)`;
     - `create(new)`, `retire(id)`;
     - `rename(id)`, `split(id → ids)`, `merge(ids → id)`;
     - `move_repo(id)`, `port(id → id)`.
   - Each operation must cite evidence (paths, contracts or facts).
3. **Validation (deterministic):**
   - every owned path exists at that epoch;
   - every relation has evidence;
   - ids are never reused;
   - an element with no files and no infrastructure is retired or flagged;
   - overrides from people are applied last.
4. **Era narrative:** for each era, a ≤100-word story of what changed architecturally, built from the reconciliation
   operations and the pass-1 rationale.

**Cross-repo at each epoch:** analyse each repo only if its sha changed since the previous epoch. Then a
project-level synthesis links elements across repos through contracts (proto services and clients, OpenAPI,
topics, Terraform that deploys a container). It also runs the lineage detectors: split (shared commits), port (same
proto, different repo), extraction (blobs moved).

### 5.4 Stage 3: commits between key points, on demand or in the background

When someone opens a commit, a range or a PR:

| Step | Cost | Result |
|---|---|---|
| **Mechanical (instant):** find the bracketing epochs; place changed files into that era's elements through `owned_paths` and file lineage; diff facts (imports, contracts, Terraform resources) before and after | ms–s, no agent | The changed elements light up; relations added or removed; contracts touched |
| **Explain (agent job):** an agent reads the diff, the code around it, and the bracketing element versions, and writes a summary of what the change means for the system, with the elements it affects and its risk | a few minutes (time to start a session and do the work) | Cached by `(base_tree, head_tree)`, so the same PR viewed twice or a rebased PR with the same trees costs nothing |
| **Escalate:** if the mechanical step finds structural signals (a new build unit, a contract, a Terraform module), flag it as a **missed key moment** and offer to promote it to an epoch, which runs stage 2 incrementally just for it | rare | The timeline improves over time |

**How an on-demand job starts:**

| From | Mechanism |
|---|---|
| Claude Code (local or cloud) | A `/ortel` skill: `/ortel explain <sha / range / PR>`, `/ortel promote <sha>`. It runs the job in that session, or starts cloud sessions for big ones, and pushes the result to the store. |
| The viewer | An "Explain this" button calls a GitHub `workflow_dispatch` (or fires a scheduled task on demand) with the job id. A cloud agent picks it up and pushes the result, and the viewer polls the store for it. |
| An open PR | A GitHub workflow on `pull_request` queues an explain job, so the change view is ready before anyone looks. It can also post a link to the PR. |

**Background work:** a **scheduled task** (for example nightly) starts a cloud agent. In priority order it:
1. ingests new commits;
2. explains open PRs and commits since the last epoch;
3. explains ranges people opened recently;
4. explains hot spots.

It works within a set budget (number of jobs per run).

### 5.5 Keeping it current
The same nightly task:
- runs `ortel ingest` and incremental pass 1 rescoring;
- proposes a new epoch when the commits since the last one reach a threshold score, and runs stage 2 incrementally
  for it.

HEAD is always a "live" epoch that is updated incrementally.

---

## 6. Running on cloud agents

**Job contract.** Every job is a manifest in `jobs/queue/<id>.json` with these fields:
- `kind`: `pass1-review`, `cluster-analysis`, `synthesis`, `reconcile`, `cross-repo-link`, `explain` or `promote`;
- `repos@shas`: what to check out;
- `inputs`: the paths in the store the agent should read;
- `outputs`: the only paths it may write;
- `schema`: the JSON schema its output must match;
- `budget`: a soft limit on files to read;
- `brief_version`.

An agent:
1. clones the workspace, fetches the ortel CLI at the version the workspace pins, and clones the source repos the
   job needs (blobless, with worktrees at the required shas);
2. does the work;
3. writes its outputs;
4. runs `ortel validate --job <id>`;
5. pushes a branch.

The coordinator merges valid branches and re-queues failed jobs once, with the validator's errors attached.

**Coordination.** A **coordinator session**:
1. runs the CLI to plan the jobs;
2. starts **worker sessions** for independent jobs: cluster analyses within an epoch, and per-repo work;
3. waits for them and merges their branches;
4. moves to the next dependent step: synthesis, reconcile, then the next epoch.

Workers can be started three ways: by Claude Code's remote-session tools (`create_session` + `send_message`), by
in-session subagents for small jobs, or by GitHub workflows. Epochs run **in order**, because each reconcile depends
on the previous one. The jobs *within* an epoch run in parallel.

**Things to design around:**
- **Containers are short-lived:** anything not pushed to the workspace is lost. Jobs are small (minutes, not hours) and
  every job is idempotent: it is keyed by its inputs, so re-running it costs nothing if the output already exists.
- **Parallel clones are limited:** in Claude Code cloud sessions, only a few concurrent clones per repo through the git proxy.
  Prefer fewer workers that each do several jobs, over many tiny sessions.
- **Agents vary from run to run more than a pipeline does:** that's why reconciliation only ever edits, every claim
  needs evidence, and the validator rejects anything that breaks the rules in section 9. Run synthesis with a
  fixed brief. Briefs are versioned with the tool, and each result records which version it used.
- **Environment:** the cloud environment needs access to the project's repos and a
  setup script that installs the `ortel` binary. No extra network hosts are needed beyond GitHub.
- **Privacy:** code is read inside the user's own Claude Code sessions and results stay in their workspace. Nothing goes to
  any other service.

**Rough size of the first full build for a project of about 6 repos and 15k commits** (to be measured):
| Stage | Jobs |
|---|---|
| Pass 1 | ~6 per-repo reviews + 1 project merge |
| Epoch 1 (full) | ~10–25 cluster analyses (a monorepo is the big one) + 1 synthesis |
| Each later epoch | Only the changed clusters (often 2–8) + 1 reconcile + 1 cross-repo link |
| 25–35 epochs in total | **Roughly 150–350 agent jobs**, run over a few coordinator sessions |

After that, upkeep is a nightly run with a handful of jobs, plus explanations on demand.

## 7. Query API (what the viewer and agents get)

| Query | Returns |
|---|---|
| `timeline(project)` | Epochs, eras, per-repo lanes with commit density, PRs, tags |
| `state(project, at = epoch / sha / date)` | Elements, relations and contracts as they were (stage 3 runs on demand when `at` falls between epochs) |
| `diff(from, to)` | Structural diff between two states: elements added, retired, renamed, split or merged; relations changed; lineage events |
| `change(sha / range / pr)` | The mechanical placement now, the explanation when ready, and links to diffs |
| `element(id)` | All versions over time, lineage, owned paths per era, relations, notes |
| `search(text)` | Elements, contracts, commits and notes |
| `ask(question, at, focus)` | Answered by an agent (in a Claude Code session through MCP or the skill), grounded in the state plus source fetched at that commit, with citations to `path@sha` |
| `annotate`, `override` | Notes and corrections from people |

The MCP server exposes the same calls.

## 8. Viewer (separate client)

- **System map at time T:** boxes you open in place, as in Atlas, with layout positions keyed by element id, so they
  stay put across time. Views: *logical* (containers, components, interfaces) and *deployment* (where it runs:
  clusters, serverless functions, queues, VMs).
- **Shared timeline:**
  - eras as bands and epochs as markers;
  - a collapsible lane per repo with a density histogram (not one tick per commit);
  - semantic zoom: eras → epochs → weeks → commits;
  - jump to sha, PR or tag.
- **Time travel:** drag across epochs and the map changes. Boxes appear, retire, split and merge, with lineage
  arrows. A rewrite on a new platform shows as "ported" links between the generations.
- **Change view (PRs):**
  - the map at the PR's base, with the touched elements highlighted;
  - contract changes called out;
  - the explanation panel fills in when it's ready;
  - one-click file diffs.
- **Element page:** history, lineage, people's notes, "ask about this".

---

## 9. Stability rules (summary)
1. Element ids are permanent, never reused, and only change through lineage events.
2. Each analysis edits the previous state; it never regenerates it.
3. Every relation and ownership claim cites evidence at a specific commit.
4. Facts and agent outputs are cached by their inputs' hashes; a job whose inputs are unchanged is never re-run.
5. People's overrides are inputs, applied last, and survive re-runs.
6. Layout positions are keyed by element id, never by name or path.

---

## 10. Build order and milestones

**Decision (2026-12-13): build an Atlas-style tool first, then grow the rest of this design on top of it.**
The first deliverable is a working tool for one repo, in the spirit of Atlas:
- an agent maps the repo at HEAD;
- boxes you open in place;
- a commit timeline showing what changed.

It is built on this design's foundations from day one, so nothing is thrown away when history, people's input and
multiple repos arrive. The foundations are:
- the tool repo / workspace split;
- `project.json`;
- facts cached by content hash;
- elements with permanent ids and evidence;
- the job contract and validator;
- schemas and the viewer reading only the query layer.

What the Atlas-style phase deliberately leaves out for now:
- pass 1 and epochs (HEAD is the only analysed state);
- reconciliation across time;
- cross-repo linking;
- the coordinator with workers.

Commits are placed onto the HEAD model mechanically, through file lineage, rather than through analysed past states.

**Phase A: the Atlas-style tool (one repo, HEAD plus recent history)**
| | Scope | Done when |
|---|---|---|
| **A0: Skeleton** | Tool repo layout, Go module, schemas, CI, `init` / workspace discovery / version pinning, a local workspace | `init` + `validate` work on an empty project |
| **A1: Facts** | Ingest (blobless), tree walk, fact extractors (Go, TS/JS, Java, Python, protos, Terraform, build units), facts cached by blob/tree hash | Facts for a mid-sized repo in seconds, identical bytes on a re-run |
| **A2: Map at HEAD** | The skill and its brief: an agent writes elements (containers, components, interfaces, datastores, externals) with permanent ids, owned paths and evidence; the validator enforces the rules in section 9 | A map of one repo that its developers would recognise, with every file placed |
| **A3: Viewer v1** | Static viewer reading the query layer: boxes you open in place, arrows and gateways from facts, element pages; `serve` and `build-site` | You can browse the repo the way Atlas does |
| **A4: Timeline v1** | Commit index, file lineage across renames, mechanical placement of commits and ranges, diffs loaded only when opened, a timeline that scales (histogram plus zoom) | Picking a commit or range lights up what changed, including renamed files |
| **A5: Refresh and explain** | Refreshing the map edits it (keeps ids, records renames, splits, merges, retirements); `explain <sha / range / PR>` agent jobs, cached | A refresh months later keeps the map stable; explanations appear on request |

**What A1 built** (2026-12-14):
- `ortel ingest`: blobless bare clones under `.cache/repos/<project>/<repo>.git`, fetched again on each run.
- `ortel facts [--at REV]`: lists the tree, fetches only the blobs an extractor reads in one request, and writes a
  snapshot (`schemas/facts.schema.json`) under `.cache/snapshots/`. Per-file facts are cached under `.cache/facts/`
  by extractor version and blob sha; a snapshot is cached by tree sha plus the extractor set. microservices-demo
  takes about 0.4 s cold, under 0.1 s from the blob cache and 10 ms for an unchanged tree.
- Extractors: Go (the standard library parser), go.mod, proto, Terraform, package.json, JS/TS, Python and
  requirements files, Java, Gradle, Maven, C#, csproj, Dockerfile, and YAML (Kubernetes, kustomize, skaffold, Helm
  charts and templates, GitHub workflows). Besides imports and dependencies they record what links services: env vars
  read and set, gRPC services served and called, HTTP routes, images, ports. Generated files are marked.
- Build units derived from the facts: Go modules and binaries, Node packages, Python apps, Gradle and Maven
  projects, .NET projects, container images, Terraform modules, Helm charts, kustomizations, Kubernetes workloads.
- Facts stay in `.cache/` rather than `data/`: they are rebuilt in seconds, so committing them would only add noise.
  Per-tree rollups with agent summaries (the Merkle cache of 4.3) arrive with A2, which is the first thing that
  needs them.
- No tree-sitter: it would need cgo. Line patterns cover what the map needs; a language can move to a real parser
  later without changing the facts format.

**What A2 built** (2026-12-14):
- `ortel map prepare` writes a job under `.cache/jobs/<project>/<id>/`: `job.json` (schemas/job.schema.json), the
  brief, a Markdown digest of the facts (layout, units, contracts with identical copies folded, gRPC and env wiring
  per unit, deployment, dependencies), and a checkout of the source as a worktree of the blobless clone. The job id
  hashes the brief version, commit, facts and previous map, so preparing twice gives the same job.
- The agent follows `briefs/map.md` and writes a proposal; `ortel map check` and `ortel map apply` validate it
  (`internal/model`). The rules: ids are dot-separated slugs, never reused, never silently dropped (a missing id must
  be retired with a reason) and keep their kind; parents fit the kind (component in container, container in
  system…); externals and actors own no files; every element but the system and every relation cite evidence,
  every cited file exists at the commit, and every cited fact (`grpc-calls:CartService`, `env-set:…`) is in the facts
  for that file; every file has exactly one owner through folder, glob or file patterns (most specific wins; no
  catch-alls). Warnings flag runnable units not inside a container and elements that own, contain and relate to
  nothing.
- `apply` writes `data/model/map.json` (format 1, schemas/map.schema.json) and the id registry
  `data/model/elements.json`; `ortel validate` checks both, including the facts when the repository is cloned.
  `ortel map show` prints the tree with file counts and relations. In Claude Code, `/ortel map` runs the whole job.
- The map format is the state at one commit. Phase B keeps the same element shape and stores one state per epoch.

**What A3 built** (2026-12-14):
- `internal/view` builds the data the viewer reads (format 3, schemas/view.schema.json): the map, and for each element
  what the facts say about the files it owns (file counts with and without its descendants, languages, build units,
  gRPC services served and called, routes, environment variables read), every file with its owner, web links for
  GitHub and GitLab, the code inside each element, and the links between code nodes (`codeLinks`). It is the first
  form of the query layer of section 7; it is built on demand and never stored.
- **Decision (2026-12-14): one kind of code link, at the lowest level its source knows, never twice.** Links from
  the indexes (calls, gRPC calls, the class hierarchy, between declarations) and links from facts are the same kind
  of thing (`by: index` or `by: facts`). Facts add only what the indexes don't already show between the same two
  files: a gRPC client, starting at the declaration that creates it (facts record the line of each gRPC client and
  server) and ending at the type declared on the server's line, or at the serving file; and an import from a file
  to the files it brings in (Go imports through go.mod, relative JS imports, Python imports). The element-level
  "derived" arrows and their toggle are gone: they repeated what the code links and the map's relations say.
- **Decision (2026-12-14): a relation stands for the code links between its ends.** Each relation lists the code
  links (`links`) that go from inside its from element to inside its to element; a link goes to the relation with
  the most specific ends, and deployment relations take none. The viewer draws such a relation once, between the
  cards on screen that hold the two ends of its code: element to element when both are closed, down to declaration
  to declaration when both are open, labelled with the calls ("calls · gRPC: CartService.GetCart"), and doesn't
  draw those links again. A relation with no code behind it (to an external system, a datastore, over HTTP) ends at its element's
  card, or, once the card is open, at the code its evidence points at (`fromCode`, `toCode`), as low as the
  evidence allows: the declaration holding the cited lines (or every outermost declaration a cited range spans),
  or the declaration a cited fact names (a Terraform resource, a CI job, a gRPC service);
  for a cited gRPC server, the type whose methods serve the service (or the Node handlers bound to it), as the
  index's rpc links found it; for any other cited fact the facts place on lines (gRPC clients, environment
  variables read, HTTP routes), the declarations holding those lines; the declarations that use a library the
  evidence cites as imported (`import:X` facts, matched against the libraries the indexes record each declaration
  using); or else the cited file. An end the evidence cites nothing in (the API a service exposes) gets the gRPC
  service card a cited server or client names, when that card is inside that end.
  Lines outside every declaration land on the file's top-level code (below). Code
  links no relation stands for are drawn on their own at every level; between two containers they show what the
  map is missing. A facts gRPC link is left out when the index already follows that file's calls to the same
  service, wherever the index lands.
- **Descriptions (2026-12-14).** Agents describe what every element, file and declaration does and is responsible
  for (briefs/describe.md). `ortel describe prepare` plans the work as independent jobs of a bounded size, each a
  skeleton (the output with every text empty, keyed by element id, file path and declaration key from
  `facts.Decls`); agents fill them in side by side and `ortel describe check` makes sure they covered exactly the
  skeleton; `ortel describe apply` merges each into `data/model/descriptions.json` (schemas/descriptions.schema.json).
  A file's description records the blob it was written from: a changed file and its element are planned again, an
  unchanged one never is, and the viewer leaves out texts written for another version of a file. The panel shows
  them on every page and in the lists of what is inside, and each card's tooltip is its description.
- The viewer (`viewer/`) draws the map on a canvas you pan and zoom. Cards open in place (the + or − before a card's name), and below the map's own
  levels each card opens into its code, with no folder boxes: its source files (program code and
  infrastructure definitions) sit straight inside it, and the gRPC services it exposes (below), each named by its path below the element's folder, and open
  into the declarations they hold (types, classes, functions, methods, with their lines; methods sit inside their
  type). Every other file (build files, docs, assets, templates) goes in one flat "Other files" section, and
  generated code and test code (test files and folders by each language's conventions, `facts.IsTestFile`, with
  the calls to and from them) are hidden until you turn them on. Import arrows join files; call, gRPC and hierarchy arrows join declarations. The layout is the Eclipse
  Layout Kernel (elkjs, vendored in `viewer/vendor/`): layered along the arrows, nested boxes laid out with their
  contents, arrows routed at right angles with labels ("calls · gRPC", "writes · SQL"). Once a card is open, a map relation's
  arrow starts or ends at the code behind it, or at the files its evidence cites (see the decision below). An arrow to something inside
  a closed card ends at that card and names its real target ("calls · gRPC → Cart store"); arrows that share both
  ends merge with a count. Selecting a card, or pointing at it with Ctrl held, highlights its arrows and neighbours. Map relations are
  solid and coloured by kind; deploy arrows are off by default; infrastructure cards can be
  hidden. Clicking a card opens its page: summary, details, the agent's description, relations both ways with
  evidence linked to the lines on the web host and the code behind them, children, facts, owned patterns and files; a file's page lists its declarations,
  each linked to its line. Clicking an arrow lists what it stands for. Search covers element names, ids, summaries
  and file paths. Declarations with a special role carry an icon: where the program starts (main, and Python's
  `if __name__ == "__main__":` block), what runs when a package loads (Go's init), constructors (Python's __init__,
  Java, C# and JavaScript constructors) and tests (`view.Role`).
- The code extractors (go@8, js@6, ts@6, python@7, java@6, csharp@6) record each declaration with its first and
  last line (JavaScript's end where their braces close, and its class methods are declarations too; Java and C#
  constructors are methods), every line of each gRPC client and server, environment variable read and HTTP route,
  the function a Node server binds to each rpc (`grpc-handler`), and nothing about calls.
- **Decision (2026-12-14): infrastructure blocks are declarations.** The proto@2, terraform@2 and yaml@3 extractors
  record the lines of gRPC services and their rpcs, of every top-level Terraform block, and of each GitHub
  workflow job, and `facts.Decls` makes services, rpcs, Terraform resources, data sources and modules, and CI jobs
  declarations: they get cards (an rpc inside its service), descriptions, and relations that cite them (by fact or
  by lines) start and end at them. Messages, enums, variables, outputs and providers stay facts: relations rarely
  point at them and they would crowd the cards. Kubernetes objects, kustomize patches, skaffold artifacts and
  Dockerfile stages followed (dockerfile@2, yaml@4): an object spans its YAML document, a patch or artifact its entry, a stage
  its instructions, and the images and variables a manifest sets carry their lines. With those lines a deploys
  relation starts at its object, and `view.configLinks` joins each variable the object sets to the code reading it
  in the deployed element (a `config` link the deploys relation stands for, so it shows with the deployments). Every route and rpc
  carries the trace of a request to it, worked out in Go (`view.traces`), so the viewer only lights it; tests
  calling production code mark what they call (`view.testedBy`), and rpcs carry their messages from the .proto.
- **Decision (2026-12-14): a gRPC service lives where it is exposed, not in its file.** API definitions are shared
  (one `protos/demo.proto` for the whole system, plus copies in several services), so nesting services in the file
  put every service in every copy. A service now sits in the element an `exposes` relation citing `grpc-serves:X`
  names (`view.grpcHomes`), from one definition: the `.proto` owned by that element or its nearest ancestor. Its
  card keeps the id, path, lines and description of that definition and names the file ("Defined in"); `.proto`
  files are other files. Services nothing exposes get no card.
- **Decision (2026-12-14): code that runs when a file loads is a declaration.** In Python and JavaScript, the
  statements outside every function and class (after the imports) are one declaration of kind `module` named
  "(top level)", and Python's `if __name__ == "__main__":` block another named "__main__", with the entry icon. A
  library used there (a profiler started, a client built, a password read when the module loads) is kept on it
  (`index.Use.Top`), so relations to external systems start there instead of at the file. Following module-level
  variables into the functions that use them was not done: it would credit work done once at load time to every
  function that later reads the result.
- **Decision (2026-12-14): calls come from compiler-based indexers, never from matching names.** A first version
  matched the names a declaration calls to declarations; checked against SCIP indexers on microservices-demo, every
  link only name matching found was wrong, and it missed real ones. `ortel index` (`internal/index`) now finds the
  units of a repository (Go modules, npm packages, Python projects, .NET solutions and projects, Gradle and Maven
  builds), checks the commit out under `.cache/checkouts/`, and runs each language's SCIP indexer (scip-go,
  scip-typescript, scip-python, scip-dotnet, scip-java), which use the language's own compiler or type checker. The
  indexes and a manifest (`index.json`, schemas/index.schema.json) go under `.cache/index/<project>/<repo>/<tree>/`. A
  language whose indexer or runtime isn't installed is skipped with a warning that links its setup in
  docs/indexing.md; the viewer says which files lack calls and why. Indexing downloads the code's dependencies, the
  one exception to the CLI working offline; it is a separate command so `facts`, `map` and the viewer stay offline.
  When the site is built, the indexes are read (Go bindings `github.com/scip-code/scip/bindings/go/scip`): each
  reference inside a function's body becomes a `call` link to the declaration it resolves to (body ranges come from
  the index, or from the facts' spans for indexers that give none, such as scip-dotnet); a call to an interface method
  also links to each implementation the index records, marked `via: interface`. gRPC client calls are followed across
  services (`rpc` links): the client side is a method of a generated stub type (XClient, XStub, XBlockingStub,
  XFutureStub), the server side a method that implements the generated base's method, or a method of a type that names
  the generated base inside its declaration (Go embeds UnimplementedXServer, Java extends XImplBase) with the rpc's
  name, which is how those languages bind it. Only services the .proto files declare count. When the rpc has a card
  in the element exposing its service, the view splits the link there: `rpc` from the caller to the rpc card and
  `handles` from the rpc card to the handler; the calling relation stands for the first and the `exposes` relation
  for the second, drawn from the rpc to the handler, so the contract sits between the two services. HTTP routes work
  the same way: the facts record each route's methods and the handler it names (`http-handler`), the index resolves
  that name on the registration line (or, for a decorator, the function defined just below it) into
  `index.Route`, each route is a card in the interface its element exposes over HTTP with a `handles` link to its
  handler, and client calls to literal paths (`http-calls`) are linked to the route that takes them. The class hierarchy comes
  from the same indexes: each type's implementation relationships become `extends` or `implements` links when both
  types are drawn, and the type's `supers` list names every supertype, including those in libraries and generated
  code. Services that load their protos at run time (Node's @grpc/proto-loader) are followed through the handlers
  `server.addService(X.service, {rpc: handler})` names: the facts record which name serves which rpc on which line,
  and the index resolves that name to the function. Calls into
  libraries and generated code are left out as links, but each declaration's uses of code from outside the repository
  are kept by library (`index.Use`, the import path for Go, the package for npm, NuGet, Maven and pip, or the module
  for Python's standard library), listed on the declaration's page, and used to place relations to external systems
  and datastores on the declarations that talk to them. So the indexers can resolve libraries, `ortel index` installs
  JavaScript and TypeScript dependencies (`npm ci`, scripts off; Ortel writes a tsconfig.json for packages without
  one) and Python dependencies (a virtual environment per project under `.cache/envs/`, which scip-python runs in);
  each unit's `deps` in the manifest says whether that worked.
- **Decision (2026-12-14): evidence says where in the code.** The map brief (map@4) asks for `lines` whenever a
  relation cites a code file without a fact that has a line or names a declaration, and `ortel map check` warns when one doesn't, since
  such an arrow can only start at the whole file.
- `ortel build-site` writes index.html, app.js, style.css and data.js (the data as a script, so the site also works
  from `file://`). `ortel serve` serves the same files and rebuilds data.js on every load.
- **Stack change:** the viewer is plain JavaScript with no build step instead of TypeScript/React, plus one vendored
  file, elkjs (EPL-2.0), because a layered, nested, orthogonal layout is a research-grade problem not worth
  rewriting. It keeps the tool's no-toolchain build (`go build` is all it takes). Revisit if the timeline and time
  travel (Phase B) outgrow it.
- The layout is deterministic for a given map and set of open cards. Positions keyed by element id across time
  (section 8) come with Phase B.

**Phase B: full history (one repo).** This adds the key-moment design on top of Phase A.
- pass 1 signals, scoring and agent review of candidates;
- epochs, with deep analysis at each one;
- reconciliation across time;
- time travel in the viewer;
- promoting missed key moments.

Phase A's HEAD map becomes the last epoch.

**Decision (2026-12-14): support for multiple repos comes last**, after one-repo projects support notes,
corrections and the other ways people interact with the store.

**Phase C: people and user interactions (one repo).**
- notes on elements, relations, epochs and commits, in the viewer and through the CLI and skill;
- overrides (rename, merge, split, "not a key moment", "add a key moment"), applied last and kept across re-runs;
- the deployment view;
- search;
- ask (an agent answers questions grounded in the state, with citations).

**Phase D: multiple repos.**
- several repos in one project, with shared-commit detection;
- the shared timeline (epochs across repos);
- contract linking across repos (protos, OpenAPI, topics, Terraform);
- lineage across repos (split, extraction, port);
- the coordinator with workers;
- the nightly scheduled task and PR workflows.

Until Phase D, a project has exactly one repo. The data layout already allows several (`project.json` lists repos,
commits are keyed by sha), so Phase D adds behaviour, not a new layout.

Test repos: Phase A uses **GoogleCloudPlatform/microservices-demo** (decided 2026-12-14): an online shop of about
11 services in Go, C#, Java, Python and Node that talk over gRPC, with protos, Dockerfiles, Kubernetes, kustomize,
Helm, skaffold and Terraform; about 2,700 commits and 360 files. It exercises cross-service links and the deployment
view early. Phase B uses one with many thousands of commits and several restructures. Phase D uses a set of related
public repos, ideally including one that was split out of a monorepo.

---

## 11. Open questions
1. **Later test repos:** which public repos to use for Phases B and D (see the end of section 10).
2. **Where workspaces live:** Phase A can start with a local workspace. Cloud agents and the nightly run need a
   private workspace repo.
3. **Data merges:** may the coordinator push validated `data(...)` commits straight to `main`, or should every
   analysis arrive as a PR for review? Recommendation: direct pushes after validation, with an opt-in "review mode"
   per job kind.
4. **Viewer hosting:** a private Claude artifact (simplest, shareable inside an organization later) or internal
   hosting?
