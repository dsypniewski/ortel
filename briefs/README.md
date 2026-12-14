# Agent briefs

One brief per agent job kind, versioned with the tool. Every job result records the brief version it used.
See docs/design.md, section 6, for the job contract.

Each brief starts with front matter holding `brief: <id>@<version>`. Raise the version whenever the instructions
change in a way that changes the output.

- `map.md` (A2, done): map a repository at a commit into elements with permanent ids, owned paths and evidence.

Planned for Phase A:
- `refresh.md` (A5): update an existing map by editing it (keep, update, create, retire, rename, split, merge).
- `explain.md` (A5): explain what a commit, range or pull request changes in the system.
