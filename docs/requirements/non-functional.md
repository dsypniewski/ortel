# Non-functional requirements

## Determinism and stability

- **NF-1** *(done)* The same input gives the same bytes, for facts, maps, descriptions, indexes' manifests and the
  viewer's data. A re-run on an unchanged tree changes nothing.
- **NF-2** *(done)* The map stays stable across refreshes. Ids never change for the same thing, and agents edit the
  previous state instead of starting over.
- **NF-3** *(done)* The viewer's layout is the same for the same map and the same open cards.

## Performance and cost

- **NF-4** *(done)* Facts for a mid-sized repository take seconds cold. microservices-demo takes about 0.4 s
  cold, under 0.1 s from the blob cache, and 10 ms for an unchanged tree.
- **NF-5** *(done)* Ingest uses blobless clones and fetches only the blobs an extractor reads, in one request.
- **NF-6** *(done)* Agent work is spent only where something changed. Description jobs cover only new or changed
  files. Later, epochs analyse only changed subtrees.
- **NF-7** *(planned B)* Pass 1 scores tens of thousands of commits with no model, and uses fewer than 10 agent
  jobs.
- **NF-8** *(planned B)* A first full build of a project with about 6 repositories and 15k commits takes roughly 150
  to 350 agent jobs. After that, upkeep is a handful of jobs a night plus explanations on demand.
- **NF-9** *(done)* The viewer stays responsive with the whole test repository open (about 300 arrows).

## Offline use and network

- **NF-10** *(done)* The CLI is offline except for git fetches and `ortel index`, which downloads the code's
  dependencies. Indexing is a separate command, so `facts`, `map` and the viewer stay offline.
- **NF-11** *(done)* The built site works from `file://` with no server and no network.
- **NF-12** *(done)* Cloud environments need no network hosts beyond GitHub and the package registries indexing
  uses.

## Privacy and security

- **NF-13** *(done)* Code is read only inside the user's own Claude Code sessions, and results stay in their
  workspace. Nothing is sent to any other service.
- **NF-14** *(done)* A workspace for private code holds analysis and short excerpts of that code, so it must be
  private. The tool repository holds no project data, so it can be public.
- **NF-15** *(done)* Dependency installs run npm with install scripts turned off. pip may run a package's build
  script when the package ships only as source, so only index repositories you trust. The documentation must say
  so.
- **NF-16** *(done)* Data files hold no machine paths, user names or secrets.

## Dependencies and portability

- **NF-17** *(done)* Few dependencies: prefer the standard library. A new dependency needs a stated reason. Today
  the Go code uses the SCIP bindings (with protobuf), a JSON schema validator and a YAML parser, and the viewer
  uses only elkjs.
- **NF-18** *(done)* No cgo, so the binary builds anywhere with `go build`. For this reason, tree-sitter isn't
  used.
- **NF-19** *(planned)* Tagged releases with prebuilt binaries for Linux and macOS (amd64 and arm64), so agents
  and CI can download the CLI instead of building it.
- **NF-20** *(done)* Language indexers are optional. Without one, Ortel still works and says what is missing.

## Wording and accessibility

- **NF-21** *(done)* User-facing text, including error messages, is plain: short sentences, no jargon, and it says
  what to do next.
- **NF-22** *(done)* The viewer is usable with the keyboard and labels its controls for screen readers.
- **NF-23** *(done)* Documentation is written in the same plain style.
