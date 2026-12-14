# Ortel requirements

This folder lists Ortel's requirements, as agreed while designing and building it. It says *what* Ortel must do.
[docs/design.md](../design.md) says *how*, and keeps the reasons and the dated decisions.

| File | What it covers |
|---|---|
| [product.md](product.md) | Who Ortel is for, the jobs it does, scale, scope, and what it doesn't try to do |
| [architecture.md](architecture.md) | Design requirements: the tool repo and workspaces, the store, agents, the CLI, the viewer as a client |
| [data.md](data.md) | The store's data: the system model, ids, evidence, history, people's input, provenance, layout, schemas |
| [functional.md](functional.md) | What each part of the CLI must do: workspaces, ingest, facts, the map, indexing, descriptions, the site |
| [code-analysis.md](code-analysis.md) | How links between code are found, deduplicated and anchored, and how libraries are resolved |
| [agents.md](agents.md) | Agent jobs: the job contract, the briefs, and the rules every agent's output must pass |
| [ui.md](ui.md) | The viewer: canvas, cards, arrows, interaction, the panel, search, toggles, visual design |
| [non-functional.md](non-functional.md) | Determinism, performance, offline use, privacy, security, dependencies, portability, wording |
| [development.md](development.md) | How the tool itself is built, tested, committed and released |
| [roadmap.md](roadmap.md) | The phases, and which requirements each one delivers |

## How to read a requirement

Each requirement has an id, a status and the requirement itself:

- **FR-MAP-3** *(done)*: the text.

- **Ids** have a prefix for the file (PR product, AR architecture, DR data, FR functional, CA code analysis, AG
  agents, UI viewer, NF non-functional, DV development) and a number. Ids are never renumbered or reused; a
  requirement that is dropped stays listed as *(dropped)* with the reason.
- **Status** is one of:
  - *done*: built and checked against the test repository;
  - *partial*: some of it is built, and the text says what is missing;
  - *planned (B/C/D)*: planned for that phase (see [roadmap.md](roadmap.md));
  - *open*: not decided yet.
- "Must" is a requirement. "Should" is a strong preference that may give way when it conflicts with a must.
- *(user)* marks a requirement the user stated directly. Write these down as asked, and don't reinterpret them
  without asking.

## Keeping this up to date

When a change adds, changes or drops a requirement, update the file it belongs to in the same commit. When a
requirement is done, change its status. Don't copy implementation detail here. Link to the design or the code
instead.
