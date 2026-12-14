# Agent requirements

Rules for the jobs agents do and the output they must produce. The briefs themselves are in
[briefs/](../../briefs/).

## The job contract

- **AG-1** *(done)* Every agent job is a manifest (`job.json`, `schemas/job.schema.json`) with its kind, the
  commit, the inputs the agent reads, the only output it may write, and the brief it follows.
- **AG-2** *(done)* A job's id hashes its inputs (brief version, commit, facts, previous state), so preparing the
  same job twice gives the same job.
- **AG-3** *(done)* An agent checks its own output with the CLI (`ortel map check`, `ortel describe check`) and fixes
  every error before it finishes. The CLI applies only output that passes.
- **AG-4** *(done)* Briefs are versioned and embedded in the binary. Changing a brief in a way that changes its
  output raises its version, and every result records the brief version it used.
- **AG-5** *(done)* Agents read the code themselves (git, grep, reading files) from a checkout of the source at the
  job's commit. They don't edit it.
- **AG-6** *(done)* Agents don't guess when they can read, and don't invent elements or relations the repository
  doesn't show.
- **AG-7** *(planned)* Further job kinds: `pass1-review`, `cluster-analysis`, `synthesis`, `reconcile`,
  `cross-repo-link`, `explain`, `promote`. Later jobs also list a budget (a soft limit on files to read), and
  failed jobs are queued again once, with the validator's errors attached.

## The map job (briefs/map.md)

- **AG-8** *(done)* The agent maps one repository at one commit into the boxes a developer would draw. Names and
  summaries must be ones the repository's own developers would recognise.
- **AG-9** *(done)* The agent prefers what the code does over what a README claims, and says so in `details` when
  they disagree.
- **AG-10** *(done)* The output must pass these mechanical rules (`internal/model`, each with a test that shows it
  firing):
  - ids are well formed, never reused, and never silently dropped: a missing id must be retired with a reason;
  - an element keeps its kind, and its parent fits its kind;
  - externals and actors own no files;
  - every element but the system, and every relation, cite evidence;
  - every cited file exists at the commit, and every cited fact is in that file's facts;
  - every file has exactly one owner, and there are no catch-alls.
- **AG-11** *(done)* Warnings flag runnable units that aren't inside a container, and elements that own, contain
  and relate to nothing.
- **AG-23** *(done)* Relation evidence that cites a code file says where in it, with `lines` or a fact that has a
  line (gRPC, environment variable read, HTTP route, import), or a fact that names a declaration (a gRPC service
  or rpc, a Terraform resource, data source or module, a CI job). Otherwise `map check` warns; it warns only for
  program source files, since a manifest cited as configuration is fine at the file. The describe brief
  covers those declarations too.
- **AG-12** *(done)* With a previous map, the agent keeps existing ids and records what changed instead of starting
  over.
- **AG-13** *(done)* Every rule a brief states that can be checked mechanically is checked in `internal/model`.

## The describe job (briefs/describe.md)

- **AG-14** *(done, user)* Agents describe what every element, file and declaration does and is responsible for.
- **AG-15** *(done)* The agent fills in exactly the skeleton it was given and changes nothing else.
- **AG-16** *(done)* The agent reads each file in full before describing it or anything in it.
- **AG-17** *(done)* Texts are plain, short, present tense, specific to this code, and start with what it does.
  There is no filler ("helper function", "handles logic"). Declarations are one paragraph with no lists or line
  breaks.
- **AG-18** *(done)* Element texts say what the part does and owns, who uses it and what it depends on, and go
  further than the map's summary. File texts say what the file is for from its element's point of view.
  Declaration texts say what it does, its inputs and result when they matter, and side effects.
- **AG-19** *(done)* When the code and a comment disagree, the agent describes what the code does.

## Running agents

- **AG-20** *(done)* Independent jobs can run in parallel, in subagents or separate sessions. Each one only checks
  its output, and a single coordinator applies them one at a time.
- **AG-21** *(done)* The `/ortel` skill (`skills/ortel/SKILL.md`) and the Claude Code plugin let a person run the
  map and describe jobs from Claude Code.
- **AG-22** *(planned)* The skill also offers `explain` and `promote`.
