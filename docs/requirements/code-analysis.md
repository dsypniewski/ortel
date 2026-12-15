# Code analysis requirements

How Ortel finds the connections between pieces of code, and how it draws them without repeating itself. See
[design.md](../design.md) section 10 (A3) and [indexing.md](../indexing.md).

## Where links come from

- **CA-1** *(done, user)* Links between code must be as reliable as possible. They never come from matching names
  as text. Calls between declarations come only from the indexes of long-tested, compiler-based tools.
- **CA-2** *(done)* Ortel uses SCIP indexers built on each language's compiler or type checker (scip-go,
  scip-typescript, scip-python, scip-dotnet, scip-java), read through the SCIP Go bindings. JetBrains tools were
  looked at as an alternative and not chosen.
- **CA-3** *(done)* A `call` link joins a function or method to a function or method of the same repository that it
  calls or refers to. Function bodies come from the index, or from the facts' line spans when the indexer gives
  none (scip-dotnet).
- **CA-4** *(done)* A call to an interface method also links to each implementation the index records, marked as
  going through an interface ("may call").
- **CA-5** *(done)* gRPC calls are followed across services (`rpc` links): from the code calling a generated client
  to the method that serves that rpc. Only services declared in the repository's `.proto` files count. Node servers
  that load their protos at run time are followed through the handler each rpc is bound to in
  `server.addService(X.service, {rpc: handler})`: the facts record the binding, and the index resolves the handler.
- **CA-32** *(done, user)* When the rpc has a card (its service is shown in the element exposing it, CA-31), a gRPC
  call goes through it: an `rpc` link from the calling method to the rpc card, and a `handles` link from the rpc
  card to the method handling it. The calling relation stands for the first, the `exposes` relation for the
  second, drawn from the rpc to the method ("handled by"). A gRPC client found only in the facts ends at the
  service's card. Services with no card keep method-to-method `rpc` links.
- **CA-33** *(done, user)* HTTP routes get the same treatment. The facts record each route with its methods and
  the function named as its handler (`http-handler`: Go's `HandleFunc(path, handler).Methods(…)`, Flask's
  `@app.route(path, methods=[…])`), and the index resolves that name to the function. Each route an element
  registers is a card ("GET, HEAD /cart") in the interface it exposes over HTTP, with a `handles` link to its
  handler (or the declaration holding a nested handler). Calls to a literal path of another element's server
  (`http-calls`, CA-39) become `http` links to the route that takes them,
  matching methods and paths, where `{variable}` takes one segment and a path the code adds to ("/product/" + id)
  takes one more. A relation over HTTP whose end holds a single route ends at it. JavaScript routes get cards by
  path only, without handlers.
- **CA-34** *(done, user)* Configuration is wired: each environment variable a deployment's Kubernetes object (or
  kustomize patch) sets is linked (`config`, labelled with the variable) to the declarations that read it in the
  element that object deploys, as part of that deploys relation. Variables set in Helm templates are not followed,
  since templates aren't parsed.
- **CA-35** *(done, user)* A gRPC rpc carries its request and response: the message types as the .proto names them,
  whether each is a stream, and the messages' fields (from the same file, then its package), read from the .proto
  extractor's message facts.
- **CA-36** *(done, user)* A declaration of non-test code that test code calls (an index call, rpc or HTTP call)
  records the tests making that call: the tests the runner finds that reach the caller through test code, or the
  calling test code itself when no such test does. A test calling an rpc or route also tests the method handling it.
- **CA-37** *(done, user)* Each HTTP route and rpc records where a request to it goes: the calls, gRPC and HTTP
  calls and handler links followed forward through non-test code, the declarations reached, and the relations
  without code links (calls, publishes, subscribes, reads, writes) that start at a reached declaration or its file.
- **CA-38** *(done, user)* The build chain is linked: each skaffold artifact to the Dockerfile it builds from
  (its `docker.dockerfile`, else `Dockerfile`, in its context; `build`), and to the Kubernetes objects and
  kustomize patches whose image is the artifact's image exactly, tag aside, as skaffold matches them (`image`).
- **CA-39** *(done, user)* HTTP client calls are read in Go (`http.Get`, `Post`, `NewRequest`…), Python (requests,
  httpx, sessions, test and Locust clients), JavaScript and TypeScript (`fetch`, axios and other `*.get(…)` clients),
  Java (`HttpRequest`, `RestTemplate`, `WebClient`) and C# (`HttpClient` `…Async`, `HttpRequestMessage`). The URL
  is read as far as the file shows it (literals, `+`, formatting and interpolation, a variable's last assignment),
  with `{}` for what stays unknown: a base URL in a variable gives `{}/cart`, a segment from a variable `/cart/{}`.
  An unknown segment only matches a route's variable segment.
- **CA-40** *(done, user)* Tests are found in more languages: C# methods with an xUnit, NUnit or MSTest attribute
  (`[Fact]`, `[Theory]`, `[Test]`, `[TestCase]`, `[TestMethod]`), Java methods with a JUnit annotation (`@Test`,
  `@ParameterizedTest`, …), and JavaScript and TypeScript `it("…")` and `test("…")` cases, which become declarations
  named by their title spanning their call. The index keeps calls made outside every declaration it knows, with
  their lines, so a test case's callback has its calls; C#'s generated `…Async` client methods count as the rpc.
- **CA-6** *(done, user)* The class hierarchy is shown: `extends` and `implements` links between types drawn on the
  map, and each type's page names every supertype, including those in libraries and generated code.
- **CA-7** *(done)* Facts add links only where the indexes don't already show them:
  - a gRPC client, from the declaration that creates it to what serves the service (the serving type or handlers
    the index found, else the type on the server's line, else the serving file), unless the index already follows
    a call from that file to the same service;
  - an import from a file to the files it brings in (Go imports through go.mod, relative JS imports, Python
    imports).
- **CA-8** *(done)* Calls into libraries and generated code aren't drawn as links.

## One kind of link, never twice

- **CA-9** *(done, user)* Links derived from facts are treated the same as links from the indexes: one kind of code
  link, marked by where it came from (`by: index` or `by: facts`).
- **CA-10** *(done, user)* A derived link never repeats a link the analysis already found.
- **CA-11** *(done, user)* Every link targets the lowest level its source knows: declaration to declaration where
  possible, else file.
- **CA-12** *(done, user)* Element-level and code-level arrows must not repeat each other. A map relation stands
  for the code links that go from inside its from element to inside its to element. Each link belongs to the
  relation with the most specific ends. Deployment relations take none. The separate "derived" element arrows were
  removed.
- **CA-13** *(done)* Code links that no relation stands for are drawn on their own at every level. Between two
  containers, they show what the map is missing.

## Anchoring relations at the lowest level

- **CA-14** *(done, user)* When a card is open, a relation's arrow starts and ends at the code behind it, not at
  the container's edge.
- **CA-15** *(done, user)* A relation with no code links behind it (to an external system, a datastore, over HTTP)
  is anchored as low as its evidence allows:
  1. the declaration holding the cited lines, or every outermost declaration a cited range spans, or the
     declaration a cited fact names (`tf-resource:X`, `workflow-job:X`, `proto-service:X`);
  2. for a cited gRPC server, the type whose methods serve the service, or the handlers bound to it;
  3. for another cited fact the facts place on lines (gRPC clients, environment variables read, HTTP routes), the
     declarations holding those lines;
  4. the declarations that use a library the evidence cites as imported (`import:X` facts, matched against the
     libraries the indexes record each declaration using);
  5. otherwise the cited file;
  6. an end the evidence cites nothing in (such as the API a service `exposes`) gets the gRPC service card a cited
     server or client names, when that card is inside the end (see CA-31).
- **CA-16** *(done, user)* Code that runs when a file loads (outside every function and class) is a declaration
  of its own, so relations anchor there instead of at the file: "(top level)" in Python and JavaScript, and
  "__main__" for Python's `if __name__ == "__main__":` block. Library uses there are kept on it.
- **CA-24** *(done, user)* Constructors are declarations (Java, C#, JavaScript), and so are JavaScript class
  methods, so calls and library uses in them land on them.
- **CA-25** *(done, user)* Facts keep every line a gRPC client or server, environment variable read or HTTP route
  appears on.
- **CA-26** *(done, user)* The map brief asks for lines on every relation's evidence in a code file unless the cited
  fact has one, and `ortel map check` warns when it is missing.

## Library uses

- **CA-17** *(done, user)* For each declaration, Ortel records which libraries from outside the repository it uses,
  and the viewer lists them on the declaration's page.
- **CA-18** *(done)* A library is named the way people name it: the import path for Go, the package for npm, NuGet,
  Maven and pip, and the module for Python's standard library.
- **CA-19** *(done)* The repository's own packages and the languages' built-ins are not counted as libraries.
- **CA-20** *(done)* A use inside a nested function belongs to the declaration that encloses it.
- **CA-21** *(done, user)* Python and JavaScript dependencies are installed before indexing so their libraries
  resolve (FR-IX-5).

## Known limits

- **CA-22** *(done)* A use inside a C# constructor anchored at the file. Fixed by CA-24.
- **CA-23** *(done)* A relation whose evidence names no import and no lines anchored at the file. Fixed by CA-26:
  the map check now flags such evidence.
- **CA-27** *(done)* The blocks of files that aren't code are declarations with their lines: gRPC services
  and their rpcs (an rpc sits inside its service), Terraform resources, data sources and modules, and the jobs of
  GitHub workflows, Kubernetes objects (their whole document), kustomize patches and skaffold artifacts (their
  entry) and named Dockerfile stages. The images and environment variables a YAML file sets carry their lines, so
  a deployment relation citing `image:X` starts at the object that runs it.
- **CA-31** *(done, user)* A gRPC service is shown in the element the map says exposes it (an `exposes` relation
  citing `grpc-serves:X`), with its rpcs inside, not nested in a `.proto` file; the file it comes from is
  information on the card ("Defined in"). When several `.proto` files define it (shared definitions and their
  copies), the one owned by that element or its nearest ancestor is used, the first by path on a tie. A service
  nothing exposes (such as the standard health check every service serves) gets no card and stays in its file's
  list of declarations. `.proto` files themselves are other files.
- **CA-30** *(done)* A GitHub workflow that uses `${{ … }}` expressions is read as a workflow, not mistaken for a
  Helm template.
- **CA-29** *(open)* An import that sits between two top-level statements counts as a use by the file's top-level
  code card, so that card may list a library only its functions use.
- **CA-28** *(open)* A JavaScript top-level card has no entry icon, because a file can't tell whether
  `package.json` starts it. Python's `__main__` block does.
