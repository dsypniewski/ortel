# Data requirements

What the store holds and the rules it follows. See [design.md](../design.md) section 4.

## General rules

- **DR-1** *(done)* Every data file has a JSON schema in `schemas/`, and `ortel validate` checks it. A new file
  means a new schema and tests.
- **DR-2** *(done)* Data is deterministic: the same input gives the same bytes. JSON is written through
  `internal/jsonout`, lists with no inherent order are sorted, and data files hold no timestamps, random ids or
  machine paths.
- **DR-3** *(done)* Data is stored as sorted JSON or NDJSON, sharded where it grows large, so it diffs well in git.
- **DR-4** *(done; versioning relaxed for now, user)* Breaking schema changes raise the schema version and come
  with a migration. While the tool is young, the user has said versioning and migrations need no care: if a big
  schema change is needed, just make it and re-run what depends on it.
- **DR-5** *(done)* A workspace pins the range of tool versions that may write to it. Another version can read and
  validate it but won't write to it. A workspace whose data is newer than the tool asks you to upgrade.

## The system model

- **DR-6** *(done)* The map is made of elements. An element is anything a person would name on a diagram, with one
  of these kinds: `system`, `container`, `component`, `interface`, `datastore`, `infra_resource`, `external`,
  `actor`.
- **DR-7** *(done)* An element id is a dot-separated slug that is permanent and never reused. Every id ever used is
  kept in the id registry (`data/model/elements.json`).
- **DR-8** *(done)* An element keeps its kind. Its parent must fit its kind (a component sits in a container, a
  container in a system, and so on).
- **DR-9** *(done)* An element owns files through folder, glob or file patterns. Every file in the repository has
  exactly one owner, and the most specific pattern wins. There are no catch-all patterns. Externals and actors own no
  files.
- **DR-10** *(done)* Relations join two elements with a kind: `calls`, `publishes`, `subscribes`, `reads`,
  `writes`, `deploys`, `runs_on`, `implements`, `exposes`, `uses`. A relation may have a protocol.
- **DR-11** *(done)* Every element except the system, and every relation, cites evidence: a file that exists at
  the commit, optionally lines, and optionally facts that the facts for that file actually hold
  (`grpc-calls:CartService`, `import:redis`).
- **DR-12** *(done)* The map is the state at one commit (`data/model/map.json`). Phase B keeps the same element
  shape and stores one state per epoch.
- **DR-13** *(planned B)* Each element has versions over time (name, summary, details, owned paths, confidence,
  the analysis that wrote it). Relations have versions in the same way.
- **DR-14** *(planned B)* Lineage events record how elements change identity: `created`, `renamed`, `split`,
  `merged`, `moved_repo`, `ported`, `retired`. Code that writes the model never renames, reuses or drops an id. It
  records one of these events instead.
- **DR-15** *(planned A4)* File lineage follows a file across renames, and later across repositories when blobs
  match.

## Descriptions

- **DR-16** *(done)* Descriptions are stored in `data/model/descriptions.json`, keyed by element id, by file path,
  and by declaration key within a file. A declaration key is its name as the code spells it (`Type.method`), with
  `@line` added when an earlier declaration in the file has the same name.
- **DR-17** *(done, user)* Descriptions are anchored by content. A file's description records the blob it was
  written from, and its declarations' descriptions belong to that blob. A changed file is described again, and an
  unchanged one never is. File-level anchoring is enough: per-declaration hashes are not required (user).
- **DR-18** *(done)* Descriptions have length limits: elements up to 1200 characters, files 600, declarations
  300.

## Time and history (Phase B and D)

- **DR-19** *(planned B)* Each commit is stored once, by sha, even when several repositories contain it, with its
  tree, parents, author, dates, full message, pull request number and ticket keys.
- **DR-20** *(planned B)* Key points (a selected moment in one repository) and epochs (a moment across
  repositories: one sha per repository, or "absent") form the shared timeline. Eras are the spans between epochs,
  each with a short story of what changed.
- **DR-21** *(planned D)* Splits and extractions between repositories are first-class history events.
- **DR-22** *(planned B)* Cross-repository alignment uses committer dates. Hard anchors override clocks: shared
  commits, identical blobs, and dependency bumps to another repository's release.
- **DR-23** *(planned A5)* Explanations of commits, ranges and pull requests are cached by
  `(base tree, head tree)`.

## People's input (Phase C)

- **DR-24** *(planned C)* Notes attach to elements, relations, epochs or commits, with an author and a time range.
- **DR-25** *(planned C)* Overrides (rename, merge, split, "not a key moment", "add a key moment") are inputs to
  analysis, not edits to its output, so they survive re-runs.
- **DR-26** *(done)* `notes/` and `overrides/` belong to people. Ortel never overwrites them.

## Provenance

- **DR-27** *(partial)* Every result an agent produces links to an analysis record: the job id and kind, the brief
  version, the hashes of its inputs, and the tool version. Planned: the agent session link, the model the session
  reports, the time, and a confidence score. The git commit that added it is a second audit trail.
- **DR-28** *(done)* Running a job again with a better brief replaces its outputs but keeps the ids.

## Caches

- **DR-29** *(done)* Facts are cached per file by extractor version and blob sha, and a snapshot by tree sha plus
  the extractor set.
- **DR-30** *(done)* Indexes are cached per tree under `.cache/index/<project>/<repo>/<tree>/`, with a manifest
  (`index.json`) that records each unit's outcome and whether its dependencies installed.
- **DR-31** *(planned B)* Per-tree rollups with agent summaries form a Merkle cache: a subtree whose hash hasn't
  changed between two key points reuses every fact and every summary below it.
