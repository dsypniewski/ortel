# Ortel workspace

This folder is an [Ortel](https://github.com/dsypniewski/ortel) workspace: the projects Ortel maps and the data it
keeps about them.

- `ortel-workspace.json`: which projects are here and which Ortel versions may write to them.
- `<project>/project.json`: the repositories a project is made of. Edit this by hand.
- `<project>/notes/` and `<project>/overrides/`: what people add. Ortel never overwrites these.
- `<project>/data/`: written by Ortel and its agents. Don't edit it by hand; use notes or overrides instead.
- `.cache/`: rebuilt when needed and never committed.

Check the workspace with `ortel validate`.
