# Indexing: what calls what

`ortel index` finds which functions and methods call which. It doesn't guess from names. It runs each language's
own indexer, built on that language's compiler or type checker, and reads the result. The indexers write
[SCIP](https://github.com/scip-code/scip), the code-intelligence format Sourcegraph and GitHub use.

```
ortel index [PROJECT]     index the commit the map describes (or -at REV)
ortel build-site          the viewer now shows calls between declarations
```

What it does:

1. Finds the projects in the repository: Go modules (`go.mod`), npm packages (`package.json`), Python projects
   (`pyproject.toml`, `setup.py`, `requirements.txt`…), .NET solutions and projects (`.sln`, `.csproj`), and Gradle
   or Maven builds. Code with no such file above it gets a project at the top-most folder that holds it.
2. Checks the commit out under `.cache/checkouts/` in the workspace.
3. Runs the indexer of each project's language in that project's folder. Indexers download the project's
   dependencies the way its build does (Go modules, NuGet, Maven Central…). This is the one Ortel command that
   needs more network access than `git fetch`.
4. Writes the indexes, one log per project and `index.json` under `.cache/index/<project>/<repo>/<tree>/`.

If a language's indexer, or the runtime it needs, isn't installed, that language is skipped with a warning that
links to its section below. The other languages are still indexed. The viewer marks the files whose calls are
missing and says why. Install the tool and run `ortel index` again. Projects that are already indexed are kept,
so only the missing ones run (`-force` indexes everything again).

If an indexer fails, the end of its output is printed and the whole log is kept in the `logs/` folder next to
`index.json`. The usual cause is a dependency that can't be downloaded, or a runtime older than the one the
project targets.

Each indexer must be on your `PATH` under the name given below.

## Go

- Indexer: `scip-go` ([scip-code/scip-go](https://github.com/scip-code/scip-go))
- Needs: Go (`go`), at least the version the module's `go.mod` asks for.

```
go install github.com/scip-code/scip-go/cmd/scip-go@latest
```

`go install` puts it in `$(go env GOPATH)/bin` (usually `~/go/bin`); add that folder to your `PATH`. Modules are
downloaded through your usual `GOPROXY` and `GOPRIVATE` settings.

## JavaScript and TypeScript

- Indexer: `scip-typescript` ([sourcegraph/scip-typescript](https://github.com/sourcegraph/scip-typescript))
- Needs: Node.js (`node`) 18 or later.

```
npm install -g @sourcegraph/scip-typescript
```

It reads `tsconfig.json` when the package has one; otherwise Ortel writes one into the checkout that takes every
JavaScript and TypeScript file but `node_modules`. Plain JavaScript is indexed too, with types inferred where they
can be.

Before indexing, Ortel installs the package's dependencies with `npm ci` (or `npm install` when there is no
lockfile), with install scripts turned off, so what the code uses from its libraries resolves. They stay in the
checkout's `node_modules` for the next run. If npm is missing or the install fails, the package is still indexed,
without the libraries.

## Python

- Indexer: `scip-python` ([sourcegraph/scip-python](https://github.com/sourcegraph/scip-python), built on Pyright)
- Needs: Node.js (`node`) 18 or later, and Python 3 with `venv` to install the project's dependencies.

Before indexing, Ortel makes a virtual environment for each Python project under `.cache/envs/`, installs its
`requirements.txt` (or the project itself, from `pyproject.toml` or `setup.py`) with pip, and runs scip-python in
it, so what the code uses from its libraries resolves. pip prefers ready-built wheels, but a package that only
ships as source runs its build script. If Python is missing or the install fails, the project is still indexed,
with whatever did install.

```
npm install -g @sourcegraph/scip-python
```

## C# and .NET

- Indexer: `scip-dotnet` ([sourcegraph/scip-dotnet](https://github.com/sourcegraph/scip-dotnet))
- Needs: the .NET SDK (`dotnet`) with the target framework each project uses (a project that targets `net10.0`
  needs the .NET 10 SDK). See [dotnet.microsoft.com/download](https://dotnet.microsoft.com/download).

```
dotnet tool install --global scip-dotnet
```

Global .NET tools go in `~/.dotnet/tools`; add that folder to your `PATH`. Indexing restores NuGet packages first.

## Java

- Indexer: `scip-java` ([sourcegraph/scip-java](https://github.com/sourcegraph/scip-java))
- Needs: a JDK (`java`), and Gradle or Maven as the project uses (a Gradle or Maven wrapper in the repository
  is used when there is one).

The simplest way to get a `scip-java` command is [Coursier](https://get-coursier.io/docs/cli-installation):

```
cs bootstrap --standalone -o scip-java com.sourcegraph:scip-java_2.13:0.12.3 --main com.sourcegraph.scip_java.ScipJava
```

Move the resulting `scip-java` file to a folder on your `PATH`. Dependencies are downloaded from Maven Central or
the repositories the build names. If Maven Central answers "429 Too Many Requests", wait a minute and run
`ortel index` again.

## What the calls and the class hierarchy cover

- A `call` link joins a function or method to a function or method it calls or refers to, in the same repository.
  Calls into libraries and generated code aren't drawn. Calls from tests are, but the viewer hides test code
  until you tick "Tests".
- Each declaration's uses of libraries from outside the repository are listed on its page ("Uses from outside the
  repository"). A map relation to an external system or datastore whose evidence cites an import starts at the
  declarations that use that library. This needs the indexer to resolve the library, which is why `ortel index`
  installs JavaScript and Python dependencies first. Uses in code that runs when a file loads (outside every
  function and class) go to that file's "top-level code" declaration, or its `__main__` block in Python.
- When code calls an interface method, a link marked "through an interface" goes to each implementation the
  indexer knows. Any one of them may run.
- `rpc` links follow gRPC calls between services: from the code calling a generated client to the method that
  serves that rpc. This works for Go, Java, C# and Python servers, for services declared in the repository's
  `.proto` files. Node servers that load their `.proto` files at run time (`@grpc/proto-loader`) are followed
  through the handlers they name in `server.addService(X.service, {rpc: handler})`.
- `extends` and `implements` links draw the class hierarchy: a class, struct or type and the class or interface it
  builds on, as the indexer records it (for Go, a type and the interfaces it satisfies). A type's page also names
  the supertypes declared outside the repository's own code, such as library interfaces and generated gRPC bases.
