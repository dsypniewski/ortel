# Product requirements

What Ortel is, who it is for, and the jobs it must do.

## Purpose

- **PR-1** *(done, user)* Ortel builds a stable map of a whole system from its codebases, and of how the system got
  that way. Atlas (papapitufo/atlas) inspired the idea, but Ortel is a new tool, not built on top of Atlas.
- **PR-2** *(done, user)* The store (the map and its data) is the product. The viewer is a separate client of it.
- **PR-3** *(done, user)* Ortel is named after Abraham Ortels (Ortelius), who made the first modern atlas. The tool
  repository is `dsypniewski/ortel`.

## Users and their jobs

- **PR-4** *(user)* The first user is the author, and others may follow later. Ortel must help them:
  - **PR-4.1** *(done)* understand how the system is designed and how its pieces work together and interact;
  - **PR-4.2** *(done)* explore parts of the system they don't know yet;
  - **PR-4.3** *(planned A4/A5)* look at a change (a pull request, a commit, a range of commits) visually, against
    the system as it was at that time.
- **PR-5** *(done, user)* Users see the system at every level: system, containers, components, files, and the
  individual classes, methods and functions, with the connections between them (calls, gRPC calls, class
  hierarchy, imports, data access).
- **PR-6** *(done, user)* Every component has a description written by an agent: what it does and what it is
  responsible for. This covers elements, files, and declarations (classes, types, functions, methods).

## Scale and shapes of systems

- **PR-7** *(user)* A project has 1 to 10 repositories, with hundreds to thousands of commits each.
- **PR-8** *(user)* A project may be several service repositories; a monorepo plus an infrastructure repository;
  or a single repository.
- **PR-9** *(planned B, user)* Ortel must handle a repository with thousands of commits and map its whole history
  from start to finish. Not every commit needs deep analysis at first: key moments (milestones) are enough, as
  long as any commit can still be viewed.
- **PR-10** *(planned D, user)* A project's repositories share one timeline, so a moment in one repository lines up
  with the same moment in the others.

## How analysis runs

- **PR-11** *(user)* Analysis is fully automatic. People add notes and corrections after it has run (Phase C).
- **PR-12** *(user)* No hosted models and no model server or GPU. The reasoning is done by Claude Code cloud
  agents. Deterministic work runs in a CLI.
- **PR-13** *(planned B, user)* History is analysed in two steps:
  1. a cheap first pass over commit messages and file structures, without file contents, finds the key moments
     and builds the shared timeline;
  2. each key moment is analysed in depth, giving a stable representation of the system between key moments.
- **PR-14** *(planned A5/B, user)* Commits between key moments are analysed on demand: when someone asks for a
  commit or a range, the judgment part runs then and the result is cached. Doing it ahead of time is allowed when it
  is cheap. Doing it for every one of thousands of commits up front is not required.

## Scope

- **PR-15** Not goals for now:
  - analysing every branch (main/first parent only, plus pull requests on request);
  - live editing;
  - a general code search engine.
- **PR-16** *(done, user)* Ortel and its repository mention no specific organization's private repositories.
  Examples use a generic online shop or public repositories.
- **PR-17** *(done, user)* The test repository for Phase A is GoogleCloudPlatform/microservices-demo. Later
  phases use larger public repositories (see [roadmap.md](roadmap.md)).
