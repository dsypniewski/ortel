---
name: ortel
description: Set up and check Ortel workspaces, the folders that hold the projects Ortel maps (a system's repositories and the data about them). Use when the user types /ortel, wants to start mapping a codebase or a set of repositories with Ortel, or asks to add a project or repository to an Ortel workspace.
argument-hint: "[init PROJECT --repo URL… | facts | index | map | describe | show | view | validate | status]"
---

# Ortel

Ortel maps a system's codebases and their history. The `ortel` CLI does the deterministic work; you do the parts
that need judgment, through briefs in this plugin's `briefs/` folder.

**Current version: Phase A3.** Workspace setup, checking, ingest, facts, the map and the viewer exist. The
timeline isn't built yet: say so if asked.

## Get the CLI

Check with `ortel version`. If it's missing, build it from this plugin's folder: `go build -o ~/.local/bin/ortel
./cmd/ortel` (needs Go 1.24+), or `go install github.com/dsypniewski/ortel/cmd/ortel@latest` with
`GOPRIVATE=github.com/dsypniewski/*` while the repository is private.

## Steps

**Start a project** (`/ortel init PROJECT …`):
1. Ask where the workspace should live if it isn't clear: a git repository (needed for cloud agents later) or a
   local folder. Never put a workspace inside the Ortel tool repository itself.
2. Run, from the workspace folder:
   `ortel init --title "Display name" --repo URL [--repo URL…] [--supporting URL…] PROJECT`
   `--repo` is for repositories that are part of the system; `--supporting` for ones read for context (docs, shared
   libraries).
3. Run `ortel validate` and fix anything it reports.
4. Tell the person what was created in two or three lines.

**Check** (`/ortel validate`): run `ortel validate` from inside the workspace. Errors exit with code 1. Explain each
error in plain words and offer the fix; for a version pin mismatch, explain that changing the pin is a deliberate
upgrade.

**Status** (`/ortel status`): run `ortel workspace` and summarise it.

**Facts** (`/ortel facts [--at REV]`): run `ortel ingest`, then `ortel facts -v`. Summarise the languages, the
build units and the contracts in a few lines. The full snapshot is the JSON file it names under `.cache/`; read it
when the person asks a specific question (which services call which, what reads an environment variable…). Facts are
mechanical: say so when you draw a conclusion from them that the code doesn't state outright.

**Map** (`/ortel map`): you are the agent of the map job.
1. Run `ortel ingest`, then `ortel map prepare`. It prints the job folder.
2. Read `brief.md` in that folder and follow it to the end, including `ortel map check`, `ortel map apply` and
   `ortel map show`. Its rules are checked by the CLI, so fix what `check` reports rather than arguing with it; if a
   rule really stops you from drawing an accurate map, say so to the person.
3. A large repository can take a while: tell the person what you are doing between steps.

**Describe** (`/ortel describe`): agents write what every element, file and declaration does.
1. Run `ortel describe prepare` (after the map exists; `ortel index` first gives the agents better facts). It
   plans one job per batch of texts and prints each job's output file; only what is missing or changed since it
   was described is planned.
2. Give each job to its own agent (subagents in parallel, when you can start them): it reads `brief.md` in the
   job folder, fills in the output and runs `ortel describe check OUTPUT` until it passes. Do one yourself when you
   can't start agents.
3. When the checks pass, run `ortel describe apply OUTPUT` for each job, one at a time (they write the same file),
   then build the site again.

**Show** (`/ortel show`): run `ortel map show` and explain the map in a few sentences: the containers and how they
talk. Use `--paths` when they ask where something lives.

**View** (`/ortel view`): on the person's own machine, run `ortel serve` in the background and give them the
address. In a cloud session, run `ortel build-site -o DIR` instead; if you can publish artifacts, publish the
folder's four files (index.html, app.js, style.css, data.js) as a private artifact and give them the link.

## Rules

- Edit `project.json`, `notes/` and `overrides/` by hand when asked. Never edit `data/` by hand: the map changes
  only through `ortel map apply`, which keeps ids permanent, and descriptions only through `ortel describe apply`.
- Repository ids in `project.json` are permanent once data exists: don't rename them.
- Never put secrets in any workspace file.
