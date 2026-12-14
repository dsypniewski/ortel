# Roadmap

The phases, in order, and the requirements each one delivers. The full build order is in
[design.md](../design.md) section 10.

**Decision (user):** build an Atlas-style tool for one repository first, on the full design's foundations, then
add history, then people's input, and support for multiple repositories last.

| Phase | Scope | Status | Main requirements |
|---|---|---|---|
| A0 Skeleton | Tool repo layout, schemas, CI, `init`, workspace discovery, version pinning | done | AR-1 to AR-5, DR-1, DR-5, FR-WS |
| A1 Facts | Blobless ingest, fact extractors, facts cached by blob and tree | done | FR-IN-1, FR-FA, NF-4, NF-5 |
| A2 Map at HEAD | Map brief, agent-written elements with permanent ids, owned paths and evidence, validator | done | FR-MAP, AG-8 to AG-13, DR-6 to DR-12 |
| A3 Viewer | Static viewer, code inside cards, indexes for calls, descriptions, library anchoring | done | FR-IX, FR-DE, FR-VW, CA, UI-1 to UI-44 |
| A4 Timeline | Commit index, file lineage, mechanical placement of commits and ranges, scalable timeline | next | FR-TL-1 to FR-TL-3, UI-45, DR-15 |
| A5 Refresh and explain | Refreshes that edit the map; `explain` jobs for commits, ranges and PRs | planned | FR-MAP-6, FR-TL-4, FR-TL-5, UI-46, DR-23 |
| B Full history | Pass 1, epochs, deep analysis per epoch, reconciliation, time travel, promote | planned | PR-9, PR-13, FR-HI, UI-47, DR-13, DR-14, DR-19 to DR-22, DR-31 |
| C People | Notes, overrides, deployment view, search, ask | planned | PR-11, FR-PE, DR-24 to DR-26, UI-49 |
| D Multiple repos | Shared timeline, cross-repo contracts and lineage, coordinator, nightly and PR workflows | planned | PR-10, FR-MR, AR-22, UI-48, DR-21 |

## Test repositories

- Phase A: GoogleCloudPlatform/microservices-demo (about 11 services in Go, C#, Java, Python and Node over gRPC,
  with protos, Kubernetes, Helm, kustomize, skaffold and Terraform).
- Phase B: *(open)* a public repository with many thousands of commits and several restructures.
- Phase D: *(open)* a set of related public repositories, ideally one split out of a monorepo.

## Open questions

From design section 11:

1. Which public repositories to use for Phases B and D.
2. Where workspaces live once cloud agents and the nightly run need them (a private workspace repository).
3. Whether the coordinator pushes validated data straight to `main` or as pull requests for review (recommended:
   direct pushes, with an opt-in review mode per job kind).
4. Where the viewer is hosted: a private Claude artifact or internal hosting.
