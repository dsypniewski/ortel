---
brief: describe@3
---

# Brief: describe what the code does

You are writing the descriptions a developer reads when they open a box in an Ortel map: for each element, what
it does and what it is responsible for; for each file, what it is for; for each declaration (type, class,
interface, function, method, constructor, a file's top-level code, a gRPC service or rpc, a Terraform resource,
data source or module, or a CI job), what it does. People use these to find their way around a system they don't know,
so every text must be accurate, specific to this code, and quick to read.

## Your inputs (paths in `job.json`, relative to the workspace)

- `job.json`: the job. `output` is the file you fill in; `inputs.skeleton` is the same file as Ortel planned it.
- `output`: a JSON file with every text you must write left empty (`""`). Fill in each one; change nothing else.
  - `elements`: element id to text.
  - `files`: path to `{ "blob", "text", "symbols" }`. Keep `blob` as it is. `symbols` maps each declaration's key
    to its text. A key is the declaration's name as the code spells it (`Type.method` for a method, as in
    `checkoutService.PlaceOrder`), with `@line` added when an earlier declaration in the file has the same name.
    A constructor's key is `Type.Type` (Java, C#) or `Class.constructor` (JavaScript). Two keys aren't names in the
    code: `(top level)` is the code that runs when the file loads, outside every function and class, and
    `__main__` is Python's `if __name__ == "__main__":` block. In other files a key is the block's name: a gRPC
    service (`CartService`) and its rpcs (`CartService.AddItem`) in a `.proto` file, a Terraform resource or data
    source (`google_container_cluster.my_cluster`) or module (`redis`), and a job of a GitHub workflow (`deploy`).
    Say what each does in this system: what an rpc takes and returns and what it is for, what a resource
    creates, what a job runs and when.
- `inputs.map`: the project's map. Each element has a `name`, `summary`, `details` and the `paths` it owns, and
  relations to other elements. Use it for context; your element texts go further than its summaries.
- `inputs.source`: the repository checked out at the map's commit. Read the files there. Don't edit them.
- `inputs.snapshot`: every file's facts as JSON (declarations with their lines, imports, gRPC services served and
  called, environment variables). Handy with `jq`, for example
  `jq '.files[] | select(.path=="src/x/main.go") | .facts.symbols' SNAPSHOT`.

## Steps

1. Read the map entries for the elements in your job, and the files listed in `output`.
2. Read each file in full before describing it or anything in it. For a large file, read at least every
   declaration you describe.
3. Write the texts (see below). Work file by file, saving as you go.
4. Run `ortel describe check OUTPUT`. Fix every problem it reports and run it again until it passes.

Don't guess when you can read. If you can't tell what something is for, say what it does.

## What to write

**Elements** (up to 1200 characters, one to three short paragraphs): what this part of the system does and what
it is responsible for: the jobs it owns, the data it keeps, who uses it, what it depends on. Name its main files
or parts when that helps someone find their way. Don't repeat the map's summary word for word, and don't list
every file.

**Files** (up to 600 characters, one to three sentences): what the file is for and what is in it, from the point
of view of its element. For configuration, manifests, templates, docs and build files, say what they set up or
show and what uses them. For tests, say what they test.

**Declarations** (up to 300 characters, usually one sentence): what it does or represents, its inputs and result
when they matter, and any side effect (writes to a store, calls another service, starts a server). For a type, what
it represents or holds. For an obvious one (a getter, a constructor), a short phrase is enough. For `(top level)`
and `__main__`, say what that code sets up or does when the file loads or runs as a script (settings read, logging,
profiling or tracing started, clients and connections built, the server started), in up to 300 characters.

Style:

- Plain, short sentences in the present tense. Start with what it does: "Loads the product catalogue from…",
  not "This function loads…".
- Name things as the code does; put identifiers in backticks only when they help.
- Be specific: say which service, store, environment variable or route. Avoid filler ("helper function",
  "handles logic", "various utilities").
- One paragraph for declarations; no lists, headings or line breaks in them.
- Say what the code does, not what a comment claims, when the two disagree.
