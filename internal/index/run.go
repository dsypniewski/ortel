package index

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/dsypniewski/ortel/internal/facts"
	"github.com/dsypniewski/ortel/internal/gitx"
	"github.com/dsypniewski/ortel/internal/jsonout"
)

// FormatVersion is the version of the index manifest (schemas/index.schema.json).
const FormatVersion = 1

// ManifestFile is the manifest's name inside an index folder.
const ManifestFile = "index.json"

// DocsURL is where each language's setup is explained; a language's anchor is appended.
const DocsURL = "https://github.com/dsypniewski/ortel/blob/main/docs/indexing.md"

// Tool is the indexer of one language and what it needs to run.
type Tool struct {
	Name    string // the indexer's command
	Runtime string // the command it needs besides itself ("" for none)
	Anchor  string // its section in docs/indexing.md
	args    func(u Unit, out string) []string
}

// Tools maps each unit language to its indexer.
var Tools = map[string]Tool{
	"go": {Name: "scip-go", Runtime: "go", Anchor: "go",
		args: func(u Unit, out string) []string { return []string{"index", "--output", out} }},
	"typescript": {Name: "scip-typescript", Runtime: "node", Anchor: "javascript-and-typescript",
		args: func(u Unit, out string) []string { return []string{"index", "--output", out} }},
	"javascript": {Name: "scip-typescript", Runtime: "node", Anchor: "javascript-and-typescript",
		args: func(u Unit, out string) []string { return []string{"index", "--output", out} }},
	"python": {Name: "scip-python", Runtime: "node", Anchor: "python",
		args: func(u Unit, out string) []string {
			return []string{"index", "--project-name", u.Slug(), "--output", out, "."}
		}},
	"csharp": {Name: "scip-dotnet", Runtime: "dotnet", Anchor: "c-and-net",
		args: func(u Unit, out string) []string { return []string{"index", "--output", out} }},
	"java": {Name: "scip-java", Runtime: "java", Anchor: "java",
		args: func(u Unit, out string) []string { return []string{"index", "--output", out} }},
}

// Manifest records what one indexing run did, for one repository at one commit.
type Manifest struct {
	Format int          `json:"format"`
	Repo   string       `json:"repo"`
	Commit string       `json:"commit"`
	Tree   string       `json:"tree"`
	Units  []UnitResult `json:"units"`
}

// UnitResult is how indexing one unit went.
type UnitResult struct {
	Unit
	Tool        string `json:"tool"`
	ToolVersion string `json:"toolVersion,omitempty"` // as the index records it
	Status      string `json:"status"`                // ok, no-tool, failed
	Index       string `json:"index,omitempty"`       // the index file, in the manifest's folder
	Message     string `json:"message,omitempty"`     // what went wrong, in plain words
	// Deps says whether the unit's dependencies were installed before indexing, so calls into libraries resolve:
	// "installed", or why not. Empty for languages whose indexer fetches them itself.
	Deps string `json:"deps,omitempty"`
}

// Status values.
const (
	StatusOK     = "ok"
	StatusNoTool = "no-tool"
	StatusFailed = "failed"
)

// Options control a Run.
type Options struct {
	Repo     *gitx.Repo
	Snapshot *facts.Snapshot
	Checkout string        // folder to check the commit out in (made or reused)
	Dir      string        // folder for the indexes, logs and manifest
	Timeout  time.Duration // per unit; 0 means 30 minutes
	Force    bool          // index again units that already have an index
	Envs     string        // folder for Python virtual environments, one per unit ("" for none)
	Log      io.Writer     // progress, one line per unit (may be nil)
}

// Dir is the index folder of a repository at a tree, below the workspace cache.
func Dir(cacheDir, project, repo, tree string) string {
	return filepath.Join(cacheDir, "index", project, repo, tree)
}

// Run indexes every unit of the snapshot whose indexer is installed, and writes the manifest. A unit whose
// indexer or runtime is missing is recorded as no-tool (see Warnings); one whose indexer fails is recorded as
// failed with the last lines of its log. Units indexed by an earlier run are kept unless Force is set.
func Run(o Options) (*Manifest, error) {
	if o.Timeout == 0 {
		o.Timeout = 30 * time.Minute
	}
	logf := func(format string, a ...any) {
		if o.Log != nil {
			fmt.Fprintf(o.Log, format+"\n", a...)
		}
	}
	snap := o.Snapshot
	units := Units(snap)
	m := &Manifest{Format: FormatVersion, Repo: snap.Repo, Commit: snap.Commit, Tree: snap.Tree, Units: []UnitResult{}}
	if err := os.MkdirAll(filepath.Join(o.Dir, "logs"), 0o755); err != nil {
		return nil, err
	}
	prev := map[Unit]UnitResult{}
	if old, err := ReadManifest(o.Dir); err == nil && old.Commit == snap.Commit {
		for _, r := range old.Units {
			prev[r.Unit] = r
		}
	}

	checkedOut := false
	for _, u := range units {
		t := Tools[u.Lang]
		r := UnitResult{Unit: u, Tool: t.Name}
		label := u.Lang + " " + displayPath(u.Path)
		if p, ok := prev[u]; ok && p.Status == StatusOK && !o.Force {
			if _, err := os.Stat(filepath.Join(o.Dir, p.Index)); err == nil {
				logf("  %-40s already indexed", label)
				m.Units = append(m.Units, p)
				continue
			}
		}
		if missing := t.Missing(); missing != "" {
			r.Status = StatusNoTool
			r.Message = missing + " is not installed"
			logf("  %-40s skipped: %s", label, r.Message)
			m.Units = append(m.Units, r)
			continue
		}
		if !checkedOut {
			logf("  checking out %s", short(snap.Commit))
			if err := Checkout(o.Repo, o.Checkout, snap.Commit); err != nil {
				return nil, err
			}
			checkedOut = true
		}
		start := time.Now()
		r.Index = u.Slug() + ".scip"
		if err := jsConfig(u, o); err != nil {
			return nil, err
		}
		env, deps := installDeps(u, o)
		r.Deps = deps
		if deps != "" && deps != DepsInstalled {
			logf("  %-40s dependencies not installed: %s; calls into libraries stay unresolved", label, deps)
		}
		if err := runTool(t, u, o, r.Index, env); err != nil {
			r.Status, r.Index, r.Message = StatusFailed, "", err.Error()
			logf("  %-40s failed: %s", label, r.Message)
			if t := tail(filepath.Join(o.Dir, "logs", u.Slug()+".log"), 8); t != "" {
				logf("%s", t)
			}
		} else if meta, err := readMeta(filepath.Join(o.Dir, r.Index)); err != nil {
			r.Status, r.Index, r.Message = StatusFailed, "", "the index it wrote can't be read: "+err.Error()
			logf("  %-40s failed: %s", label, r.Message)
		} else {
			r.Status, r.ToolVersion = StatusOK, meta
			logf("  %-40s indexed in %s", label, time.Since(start).Round(time.Second))
		}
		m.Units = append(m.Units, r)
	}
	if err := jsonout.WriteFile(filepath.Join(o.Dir, ManifestFile), m); err != nil {
		return nil, err
	}
	return m, nil
}

// Missing names the first command the tool needs that isn't on the PATH, or "" when it can run.
func (t Tool) Missing() string {
	for _, c := range []string{t.Name, t.Runtime} {
		if c == "" {
			continue
		}
		if _, err := exec.LookPath(c); err != nil {
			return c
		}
	}
	return ""
}

// Warnings says, once per language, which units were left out because a tool is missing, and where to read
// how to set it up.
func Warnings(m *Manifest) []string {
	type miss struct {
		msg   string
		paths []string
	}
	byLang := map[string]*miss{}
	var order []string
	for _, r := range m.Units {
		if r.Status != StatusNoTool {
			continue
		}
		if byLang[r.Lang] == nil {
			byLang[r.Lang] = &miss{msg: r.Message}
			order = append(order, r.Lang)
		}
		byLang[r.Lang].paths = append(byLang[r.Lang].paths, displayPath(r.Path))
	}
	var out []string
	for _, l := range order {
		ms := byLang[l]
		out = append(out, fmt.Sprintf("%s code in %s wasn't indexed: %s. To set it up, see %s#%s",
			langName(l), strings.Join(ms.paths, ", "), ms.msg, DocsURL, Tools[l].Anchor))
	}
	return out
}

func langName(l string) string {
	switch l {
	case "go":
		return "Go"
	case "typescript":
		return "TypeScript"
	case "javascript":
		return "JavaScript"
	case "python":
		return "Python"
	case "csharp":
		return "C#"
	case "java":
		return "Java"
	}
	return l
}

// runTool runs one indexer in the unit's folder, with its output going to the unit's log.
func runTool(t Tool, u Unit, o Options, index string, env []string) error {
	out, err := filepath.Abs(filepath.Join(o.Dir, index))
	if err != nil {
		return err
	}
	os.Remove(out)
	logName := filepath.Join("logs", u.Slug()+".log")
	logFile, err := os.Create(filepath.Join(o.Dir, logName))
	if err != nil {
		return err
	}
	defer logFile.Close()
	ctx, cancel := context.WithTimeout(context.Background(), o.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, t.Name, t.args(u, out)...)
	cmd.Dir = filepath.Join(o.Checkout, filepath.FromSlash(u.Path))
	cmd.Stdout, cmd.Stderr = logFile, logFile
	cmd.Env = append(append(os.Environ(), "CI=1", "NO_COLOR=1"), env...)
	cmd.WaitDelay = 10 * time.Second
	err = cmd.Run()
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return fmt.Errorf("%s took longer than %s and was stopped; run again with a longer -timeout. Its output is in %s", t.Name, o.Timeout, logName)
	case err != nil:
		return fmt.Errorf("%s failed (%v); its output is in %s", t.Name, err, logName)
	}
	if _, err := os.Stat(out); err != nil {
		return fmt.Errorf("%s finished but wrote no index. Its output is in %s", t.Name, logName)
	}
	return nil
}

// jsTSConfig is the TypeScript project Ortel writes for a JavaScript or TypeScript unit that has none: every
// source file but its dependencies. (scip-typescript can guess one, but once node_modules holds .ts files it
// guesses a TypeScript project with no input files.)
const jsTSConfig = `{"compilerOptions": {"allowJs": true, "checkJs": false, "noEmit": true}, "exclude": ["node_modules"]}` + "\n"

// jsConfig writes jsTSConfig into a JavaScript or TypeScript unit whose repository has no tsconfig.json there.
func jsConfig(u Unit, o Options) error {
	if u.Lang != "javascript" && u.Lang != "typescript" {
		return nil
	}
	rel := path.Join(u.Path, "tsconfig.json")
	for _, f := range o.Snapshot.Files {
		if f.Path == rel {
			return nil
		}
	}
	return os.WriteFile(filepath.Join(o.Checkout, filepath.FromSlash(rel)), []byte(jsTSConfig), 0o644)
}

// DepsInstalled is UnitResult.Deps when a unit's dependencies were installed.
const DepsInstalled = "installed"

// installDeps installs a JavaScript, TypeScript or Python unit's dependencies so its indexer can resolve what the
// code uses from them, and returns the environment the indexer needs and what happened (see UnitResult.Deps).
// npm packages go in the unit's node_modules (install scripts are not run); Python packages go in a virtual
// environment of the unit's own under o.Envs, which the indexer then runs in. A failure is not fatal: the unit is
// still indexed, without the libraries.
func installDeps(u Unit, o Options) ([]string, string) {
	dir := filepath.Join(o.Checkout, filepath.FromSlash(u.Path))
	has := func(name string) bool { _, err := os.Stat(filepath.Join(dir, name)); return err == nil }
	logName := filepath.Join("logs", u.Slug()+".deps.log")
	run := func(env []string, name string, args ...string) error {
		f, err := os.OpenFile(filepath.Join(o.Dir, logName), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
		if err != nil {
			return err
		}
		defer f.Close()
		ctx, cancel := context.WithTimeout(context.Background(), o.Timeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, name, args...)
		cmd.Dir, cmd.Stdout, cmd.Stderr = dir, f, f
		cmd.Env = append(append(os.Environ(), "CI=1", "NO_COLOR=1"), env...)
		cmd.WaitDelay = 10 * time.Second
		if err := cmd.Run(); err != nil {
			return fmt.Errorf("%s failed (%v); its output is in %s", name, err, logName)
		}
		return nil
	}
	switch u.Lang {
	case "javascript", "typescript":
		if !has("package.json") {
			return nil, "no package.json"
		}
		if has("node_modules") && !o.Force {
			return nil, DepsInstalled
		}
		if _, err := exec.LookPath("npm"); err != nil {
			return nil, "npm is not installed"
		}
		args := []string{"install", "--ignore-scripts", "--no-audit", "--no-fund", "--no-package-lock"}
		if has("package-lock.json") || has("npm-shrinkwrap.json") {
			args = []string{"ci", "--ignore-scripts", "--no-audit", "--no-fund"}
		}
		if err := run(nil, "npm", args...); err != nil {
			return nil, err.Error()
		}
		return nil, DepsInstalled
	case "python":
		var install []string
		switch {
		case has("requirements.txt"):
			install = []string{"install", "--quiet", "--prefer-binary", "-r", "requirements.txt"}
		case has("pyproject.toml") || has("setup.py"):
			install = []string{"install", "--quiet", "--prefer-binary", "."}
		default:
			return nil, "no requirements.txt, pyproject.toml or setup.py"
		}
		if o.Envs == "" {
			return nil, "no folder for virtual environments"
		}
		py := ""
		for _, c := range []string{"python3", "python"} {
			if _, err := exec.LookPath(c); err == nil {
				py = c
				break
			}
		}
		if py == "" {
			return nil, "python3 is not installed"
		}
		venv, err := filepath.Abs(filepath.Join(o.Envs, u.Slug()))
		if err != nil {
			return nil, err.Error()
		}
		bin := filepath.Join(venv, "bin")
		if _, err := os.Stat(filepath.Join(bin, "python")); err != nil {
			os.RemoveAll(venv)
			if err := run(nil, py, "-m", "venv", venv); err != nil {
				return nil, err.Error()
			}
		}
		env := []string{"VIRTUAL_ENV=" + venv, "PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH")}
		if err := run(env, filepath.Join(bin, "python"), append([]string{"-m", "pip"}, install...)...); err != nil {
			// Indexing still runs in the environment: whatever did install still resolves.
			return env, err.Error()
		}
		return env, DepsInstalled
	}
	return nil, ""
}

// Checkout makes dir a worktree of the bare clone at commit, or moves an existing one there and removes files
// git doesn't track (ignored files, such as downloaded dependencies, are kept to make the next run faster).
func Checkout(repo *gitx.Repo, dir, commit string) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(abs, ".git")); err == nil {
		if _, err := gitx.Run(abs, nil, "checkout", "--quiet", "--force", "--detach", commit); err != nil {
			return err
		}
		_, err = gitx.Run(abs, nil, "clean", "--quiet", "-fd")
		return err
	}
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return err
	}
	os.RemoveAll(abs)
	if _, err := gitx.Run(repo.Dir, nil, "worktree", "prune"); err != nil {
		return err
	}
	_, err = gitx.Run(repo.Dir, nil, "worktree", "add", "--quiet", "--force", "--detach", abs, commit)
	return err
}

// ReadManifest reads the manifest in an index folder.
func ReadManifest(dir string) (*Manifest, error) {
	var m Manifest
	b, err := os.ReadFile(filepath.Join(dir, ManifestFile))
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("%s: %v", ManifestFile, err)
	}
	if m.Format != FormatVersion {
		return nil, fmt.Errorf("the index in %s was written by another version of ortel; run `ortel index` again", dir)
	}
	return &m, nil
}

func displayPath(p string) string {
	if p == "" {
		return "the repository root"
	}
	return p + "/"
}

func short(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

// tail is the last n non-empty lines of a file.
func tail(file string, n int) string {
	b, err := os.ReadFile(file)
	if err != nil {
		return ""
	}
	var lines []string
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimRight(l, "\r "); l != "" {
			lines = append(lines, "    "+l)
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
