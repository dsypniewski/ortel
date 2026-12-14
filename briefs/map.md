---
brief: map@4
---

# Brief: map a repository

You are mapping one repository at one commit into an Ortel map: the boxes a developer would draw to explain the
system, the files each box owns, and the arrows between boxes, every claim backed by evidence. People will open
this map box by box to understand a system they don't know, so names and summaries must be ones the repository's
own developers would recognise. Other tools build on it, so it must also pass `ortel map check`.

## Your inputs (paths in `job.json`, relative to the workspace)

- `job.json`: the job. Copy `id` into `analysis.job` and `brief` into `analysis.brief`.
- `inputs.digest` (facts.md): a summary of the deterministic facts: layout, build units, gRPC contracts, which code
  serves and calls which service, environment variables read and set, deployment files, dependencies. Read it first.
- `inputs.snapshot`: every file with every fact, as JSON. Use `jq` on it for detail, for example
  `jq -r '.files[] | select(.facts.refs[]?.kind=="grpc-calls") | .path' SNAPSHOT`.
- `inputs.source`: the repository checked out at the job's commit. Read code, READMEs and docs there to understand
  what things do. Don't edit it.
- `inputs.previousMap` (only when the project already has a map): see "Keeping ids" below.

## Steps

1. Read the digest, then the top-level README and any architecture docs in the source.
2. Decide the elements (see "What to draw"), then read enough code to write an accurate one- or two-sentence
   summary of each. Prefer what the code does over what a README claims; when they disagree, trust the code and say so
   in `details`.
3. Place every file: give each element the folders and files it owns (see "Owning files").
4. Add relations, each with evidence.
5. Write the output file (`output` in job.json) and run `ortel map check OUTPUT` (`ortel map check -` reads a
   proposal from standard input, handy for trying a variant without overwriting the file). Fix every error and rerun until it
   passes. Read the warnings and fix those that point at a real mistake.
6. Run `ortel map apply OUTPUT`, then `ortel map show` and look at the result as a newcomer would. If something is
   confusing, fix the proposal and apply again (ids stay the same, so this is safe).

Don't guess when you can read. Don't invent elements or relations the repository doesn't show.

## What to draw

| Kind | What it is | Parent |
|---|---|---|
| `system` | The whole thing the repository builds. Usually one. | none |
| `container` | Something that runs or deploys on its own: a service, a web app, a worker, a CLI, a job. One per build unit that runs (Go binary, Python app, Node package with a start script, .NET or Gradle project), unless two units are clearly one thing. | system |
| `component` | A meaningful part inside a container that a reader would want to open separately: a storage layer with several backends, an adapter set, a domain area. Only when it helps: a 5-file service needs none. | container, component |
| `interface` | A contract others use: a gRPC service from a .proto, an HTTP API, a topic. Put it under the element that implements it. An interface may also group other interfaces (a public API made of several services). | container, component, system, interface |
| `datastore` | A database, cache or bucket the system uses: Redis, Postgres, Spanner, AlloyDB… Under the system when it is shared or deployed with it, under a container when only that container has it. | system, container |
| `infra_resource` | Deployment and infrastructure: Kubernetes manifests, Helm charts, kustomize overlays, Terraform, CI pipelines. Group them the way an operator would think of them (for example "Kubernetes manifests", "Helm chart", "Terraform for GKE"). | system, infra_resource |
| `external` | Something outside the repository that the system talks to: a cloud API, a SaaS, an LLM provider. It owns no files. | none |
| `actor` | A person or outside system that uses this one: shoppers, operators, a load generator run by a tester. It owns no files. | none |

Size: aim for what fits on one screen per level. A service-per-folder repository maps naturally to one container
per service. Don't make a component per file.

## Ids

- Lowercase slugs joined by dots: `shop`, `shop.cart`, `shop.cart.redis-store`, `shop.k8s`. Start with a short
  system slug, then nest by parent. Use the name developers use (often the folder or service name).
- Ids are permanent: other data and people's notes point at them. Choose carefully; once applied, an id is never
  renamed or reused. You can change an element's `name` freely later, never its id or kind.

## Owning files

Every file in the repository must belong to exactly one element. `paths` lists what an element owns:

- `"src/cart/"`: a folder (trailing slash), every file under it;
- `"src/cart/Dockerfile"`: one file;
- `"kubernetes/cart*.yaml"` or `"*"`: a glob; `*` stays within one folder, so `"*"` means the files at the top of
  the repository.

A file goes to the most specific match: a file beats a glob, a glob beats a folder, a longer pattern beats a shorter
one of the same kind. So a container can own `"src/cart/"` while its component owns `"src/cart/store/"`. Catch-alls
(`"/"`, `"**"`) aren't allowed.

Typical placement: each service folder to its container; generated code with the code it serves; a proto file that
defines one service to that service's interface element; a shared contract file or folder that defines many
services (one `demo.proto` for the whole system) to the system element, or to a system-level interface that groups
the per-service interfaces; a copy of a proto inside a service folder stays with that service; deployment files to
infra elements; docs, top-level files and repository tooling (`.github/`, editor config, licence) to the
system element, unless a better owner exists. Files of tests go with what they test.

## Evidence

Every element except the system, and every relation, needs evidence: `{"path": "...", "fact": "...", "lines":
"12-40", "note": "..."}`. Only `path` is required.

- `path` must exist at the job's commit.
- `fact`, when given, must be a fact the snapshot holds for that file, written `kind:value`: `grpc-serves:CartService`,
  `grpc-calls:CartService`, `env-read:REDIS_ADDR`, `env-set:CART_SERVICE_ADDR=cartservice:7070`, `image:frontend`,
  `http-route:/cart`, `import:github.com/redis/go-redis/v9`, `dep:Npgsql`, `k8s-object:Deployment/frontend`,
  `tf-resource:google_container_cluster.my_cluster`, `base-image:golang:1.22`, `main:true`. `ortel map check`
  verifies these, so cite a fact whenever one exists: it makes the claim checkable.
- When code shows something no fact captures, cite the file with `lines` and a short `note`.
- For a relation, say where in the code it happens. When you cite a code file, give the `lines` of the code that
  does it (the call, the query, the client it builds), unless the fact you cite already has a line: gRPC servers
  and clients, environment variables read, HTTP routes, imports, and the blocks of API definitions and
  infrastructure files (`proto-service:CartService`, `proto-rpc:CartService.AddItem`,
  `tf-resource:null_resource.apply`, `tf-data:…`, `tf-module:…`, `workflow-job:deploy`). The viewer starts the arrow at the
  declaration holding those lines, so a file with no lines leaves it at the whole file, and `ortel map check`
  warns about it.
- A relation nothing shows directly (you concluded it from reading) gets `"inferred": true` and a note saying why.

## Relations

`from` → `to` with a `kind`: `calls`, `publishes`, `subscribes`, `reads`, `writes`, `deploys`, `runs_on`,
`implements`, `exposes`, `uses`; plus a `protocol` (`grpc`, `http`, `redis`, `sql`…) and a short `summary` when
useful.

- Service calls: draw them between containers (`calls`), not to the interface. The best evidence is a
  `grpc-calls` fact in the caller plus, for the address, the `env-set` in the deployment manifest.
- A container `exposes` the interfaces it serves (evidence: `grpc-serves`).
- Datastores: `reads`/`writes` (or `calls` with the datastore's protocol) from the container that uses it, or from
  the component inside it that does, when you drew one.
- Deployment: draw `deploys` from the **primary** deployment path only, the one the README's quick start uses (often
  plain Kubernetes manifests or a release bundle), to each container it deploys (evidence: the manifest's `image:` or
  `k8s-object:` facts). For alternative paths (Helm chart, kustomize variants, Terraform), say in their `details`
  what they deploy and how they differ, and draw a relation only for what they add that the primary path doesn't
  (an extra datastore, a managed service). Twelve containers times four deployment paths is clutter, not insight.
- The digest marks callers that look like test or manual clients (`client.py`, `AdServiceClient.java`). Read them
  before drawing an arrow: a tool for trying a service out is not a caller in the running system.
- Externals and actors: `calls` to an external, `uses` from an actor.

## Output

One JSON file at `output`:

```json
{
  "format": 1,
  "repos": [{ "id": "REPO", "commit": "COMMIT", "tree": "TREE" }],
  "analysis": { "job": "JOB ID", "brief": "map@4", "tool": "TOOL", "facts": "FACTS", "model": "the model you are", "session": "a link to this session, if you have one" },
  "elements": [
    { "id": "shop", "kind": "system", "name": "Online Shop", "summary": "…", "paths": ["*", "docs/", ".github/"] },
    { "id": "shop.cart", "kind": "container", "parent": "shop", "name": "Cart service", "tech": ["C#", "gRPC"],
      "summary": "Keeps each shopper's cart in Redis and serves it over gRPC.",
      "paths": ["src/cartservice/"],
      "evidence": [{ "path": "src/cartservice/src/cartservice.csproj", "fact": "main:true" }] }
  ],
  "relations": [
    { "from": "shop.frontend", "to": "shop.cart", "kind": "calls", "protocol": "grpc",
      "evidence": [{ "path": "src/frontend/rpc.go", "fact": "grpc-calls:CartService" },
                   { "path": "kubernetes-manifests/frontend.yaml", "fact": "env-set:CART_SERVICE_ADDR=cartservice:7070" }] }
  ],
  "retire": []
}
```

Take `repos`, `job`, `brief`, `tool` and `facts` from `job.json` (`repo.id`, `repo.commit`, `repo.tree`, `id`,
`brief`, `tool`, `facts`). `summary` is plain text under 400 characters: what it does and why it exists. Longer
explanations go in `details` (Markdown). `tech` lists languages and key frameworks.

## Keeping ids (only when job.json has `inputs.previousMap`)

If `inputs.previousMap` is present, the project already has a map. Start from it: keep every id that still describes the same thing, update names,
summaries, paths and relations, and add new elements for new things. An id missing from your output must be listed
under `retire` with a reason (`{"id": "shop.old-worker", "reason": "removed in this commit range"}`). Never give an
old id to a different thing.

## Finish

Reply with: the number of elements by kind, the containers with one line each, anything you were unsure about, and
anything in the repository that looked inconsistent (for example a README describing a service that no longer
exists).
