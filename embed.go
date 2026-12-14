// Package ortel holds what is shared by every part of the tool: its version, the schema version of the data it
// reads and writes, and the files embedded in the binary (JSON schemas and workspace templates).
package ortel

import "embed"

// Version is the tool's version. Release builds override it with -ldflags "-X github.com/dsypniewski/ortel.Version=…".
var Version = "0.1.0-dev"

// SchemaVersion is the version of the workspace data layout this build reads and writes. Raise it only together
// with a migration (see CLAUDE.md).
const SchemaVersion = 1

// Schemas holds the JSON schemas for every file the tool reads or writes.
//
//go:embed schemas/*.schema.json
var Schemas embed.FS

// Templates holds the files `ortel init` writes into a new workspace or project.
//
//go:embed templates
var Templates embed.FS

// Briefs holds the agent briefs, one per job kind (briefs/<kind>.md). Each starts with a "brief: id@version" line.
//
//go:embed briefs/*.md
var Briefs embed.FS

// Viewer holds the static viewer (viewer/index.html, app.js, style.css and vendor/). `ortel build-site` copies it
// next to the data file it reads, and `ortel serve` serves it.
//
//go:embed viewer/*.html viewer/*.js viewer/*.css viewer/vendor
var Viewer embed.FS
