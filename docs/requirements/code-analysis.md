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
  to the method that serves that rpc. Only services declared in the repository's `.proto` files count. Services that
  load their protos at run time can't be followed, and that is accepted.
- **CA-6** *(done, user)* The class hierarchy is shown: `extends` and `implements` links between types drawn on the
  map, and each type's page names every supertype, including those in libraries and generated code.
- **CA-7** *(done)* Facts add links only where the indexes don't already show a link between the same two files:
  - a gRPC client, from the declaration that creates it to the type on the server's line, or to the serving file;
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
  1. the declaration holding the cited lines, or every outermost declaration a cited range spans;
  2. the declarations that use a library the evidence cites as imported (`import:X` facts, matched against the
     libraries the indexes record each declaration using);
  3. otherwise the cited file.
- **CA-16** *(partial)* Code that runs at module level (outside any function) anchors a relation at its file for
  now. A lower anchor for it is still wanted (see the known limits).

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

These are accepted for now:

- **CA-22** *(open)* A use inside a C# constructor anchors at the file, because the facts don't record
  constructors as declarations.
- **CA-23** *(open)* A relation whose evidence names no import and no lines anchors at the file.
