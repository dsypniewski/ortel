// Package workspace finds, reads, creates and checks Ortel workspaces: folders marked by ortel-workspace.json that
// hold projects (project.json, notes/, overrides/, data/). A workspace can be a git repository or a local folder.
package workspace

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"text/template"

	"github.com/dsypniewski/ortel"
	"github.com/dsypniewski/ortel/internal/jsonout"
	"github.com/dsypniewski/ortel/internal/semver"
)

// FileName marks a folder as a workspace.
const FileName = "ortel-workspace.json"

// File is the content of ortel-workspace.json.
type File struct {
	Ortel    string   `json:"ortel"`
	Schema   int      `json:"schema"`
	Projects []string `json:"projects"`
	Remote   string   `json:"remote,omitempty"`
}

// Project is the content of <project>/project.json.
type Project struct {
	Name     string    `json:"name"`
	Title    string    `json:"title,omitempty"`
	Repos    []Repo    `json:"repos"`
	Exclude  []string  `json:"exclude,omitempty"`
	Settings *Settings `json:"settings,omitempty"`
}

// Repo is one repository a project is made of.
type Repo struct {
	ID      string   `json:"id"`
	URL     string   `json:"url"`
	Branch  string   `json:"branch,omitempty"`
	Role    string   `json:"role,omitempty"`
	Exclude []string `json:"exclude,omitempty"`
}

// Settings are per-project knobs.
type Settings struct {
	EpochBudget int `json:"epochBudget,omitempty"`
}

// Meta is the content of <project>/data/meta.json.
type Meta struct {
	Schema    int    `json:"schema"`
	WrittenBy string `json:"writtenBy"`
}

// Workspace is a loaded workspace.
type Workspace struct {
	Dir  string
	File File
}

// ErrNotFound means no ortel-workspace.json was found.
var ErrNotFound = errors.New("no " + FileName + " found here or in any parent folder (create one with `ortel init`)")

// Find returns the folder holding ortel-workspace.json, starting at start and walking up.
func Find(start string) (string, error) {
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}
	for {
		if fi, err := os.Stat(filepath.Join(dir, FileName)); err == nil && !fi.IsDir() {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", ErrNotFound
		}
		dir = parent
	}
}

// Load reads the workspace in dir (which must hold ortel-workspace.json).
func Load(dir string) (*Workspace, error) {
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	var f File
	if err := readJSON(filepath.Join(dir, FileName), &f); err != nil {
		return nil, err
	}
	return &Workspace{Dir: dir, File: f}, nil
}

// Open finds the workspace from start (or uses dir exactly when explicit is true) and loads it.
func Open(path string, explicit bool) (*Workspace, error) {
	dir := path
	if !explicit {
		var err error
		if dir, err = Find(path); err != nil {
			return nil, err
		}
	} else if _, err := os.Stat(filepath.Join(dir, FileName)); err != nil {
		return nil, fmt.Errorf("%s is not a workspace: %w", dir, ErrNotFound)
	}
	return Load(dir)
}

// Save writes ortel-workspace.json (projects sorted).
func (w *Workspace) Save() error {
	slices.Sort(w.File.Projects)
	return jsonout.WriteFile(filepath.Join(w.Dir, FileName), w.File)
}

// ProjectDir is the folder of a project in this workspace.
func (w *Workspace) ProjectDir(name string) string { return filepath.Join(w.Dir, name) }

// CacheDir is where clones, per-blob facts and snapshots live. It is never committed.
func (w *Workspace) CacheDir() string { return filepath.Join(w.Dir, ".cache") }

// CloneDir is where the blobless clone of a project's repository lives.
func (w *Workspace) CloneDir(project, repo string) string {
	return filepath.Join(w.CacheDir(), "repos", project, repo+".git")
}

// CheckCompat reports whether this tool build may use the workspace: the data layout must match ours, and our
// version must be inside the workspace's pinned range. Reading a workspace pinned to another version only needs
// the layout to match; writing needs both.
func (w *Workspace) CheckCompat(tool semver.Version, write bool) error {
	switch {
	case w.File.Schema > ortel.SchemaVersion:
		return fmt.Errorf("workspace data layout is version %d but this ortel (%s) understands up to %d: upgrade ortel",
			w.File.Schema, tool, ortel.SchemaVersion)
	case w.File.Schema < ortel.SchemaVersion:
		return fmt.Errorf("workspace data layout is version %d, older than this ortel's %d: run `ortel migrate`",
			w.File.Schema, ortel.SchemaVersion)
	}
	if !write {
		return nil
	}
	r, err := semver.ParseRange(w.File.Ortel)
	if err != nil {
		return fmt.Errorf("%s: %w", FileName, err)
	}
	if !r.Contains(tool) {
		return fmt.Errorf("this workspace pins ortel %s, but this is ortel %s: use a matching ortel, or change the pin in %s on purpose",
			r, tool, FileName)
	}
	return nil
}

// Init makes dir a workspace if it isn't one yet (writing ortel-workspace.json, .gitignore and a README) and returns
// it. created reports whether it was new.
func Init(dir string, tool semver.Version) (w *Workspace, created bool, err error) {
	if dir, err = filepath.Abs(dir); err != nil {
		return nil, false, err
	}
	if _, err := os.Stat(filepath.Join(dir, FileName)); err == nil {
		w, err := Load(dir)
		return w, false, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, false, err
	}
	remote := "local"
	if insideGit(dir) {
		remote = "git"
	}
	w = &Workspace{Dir: dir, File: File{Ortel: semver.CaretOf(tool), Schema: ortel.SchemaVersion, Projects: []string{}, Remote: remote}}
	if err := w.Save(); err != nil {
		return nil, false, err
	}
	if err := ensureGitignore(dir); err != nil {
		return nil, false, err
	}
	if err := writeTemplateIfMissing("templates/workspace/README.md", filepath.Join(dir, "README.md"), nil); err != nil {
		return nil, false, err
	}
	return w, true, nil
}

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)

// ValidSlug reports whether s can be a project or repository id.
func ValidSlug(s string) bool { return slugRe.MatchString(s) }

// AddProject creates <name>/ with project.json, notes/, overrides/ and data/meta.json, and lists it in the workspace.
func (w *Workspace) AddProject(name, title string, repos []Repo, tool semver.Version) (*Project, error) {
	if !ValidSlug(name) {
		return nil, fmt.Errorf("project name %q must be lowercase letters, digits and dashes (e.g. acme)", name)
	}
	if slices.Contains(w.File.Projects, name) {
		return nil, fmt.Errorf("project %q already exists", name)
	}
	pdir := w.ProjectDir(name)
	if _, err := os.Stat(pdir); err == nil {
		return nil, fmt.Errorf("%s already exists", pdir)
	}
	if title == "" {
		title = name
	}
	seen := map[string]bool{}
	for _, r := range repos {
		if seen[r.ID] {
			return nil, fmt.Errorf("two repositories have the id %q: give one a different id", r.ID)
		}
		seen[r.ID] = true
	}
	if repos == nil {
		repos = []Repo{}
	}
	p := &Project{Name: name, Title: title, Repos: repos}
	for _, d := range []string{"notes", "overrides", "data"} {
		if err := os.MkdirAll(filepath.Join(pdir, d), 0o755); err != nil {
			return nil, err
		}
	}
	for _, d := range []string{"notes", "overrides"} {
		if err := os.WriteFile(filepath.Join(pdir, d, ".gitkeep"), nil, 0o644); err != nil {
			return nil, err
		}
	}
	if err := jsonout.WriteFile(filepath.Join(pdir, "project.json"), p); err != nil {
		return nil, err
	}
	if err := jsonout.WriteFile(filepath.Join(pdir, "data", "meta.json"), Meta{Schema: ortel.SchemaVersion, WrittenBy: tool.String()}); err != nil {
		return nil, err
	}
	if err := writeTemplateIfMissing("templates/project/README.md", filepath.Join(pdir, "README.md"), p); err != nil {
		return nil, err
	}
	w.File.Projects = append(w.File.Projects, name)
	return p, w.Save()
}

// LoadProject reads <name>/project.json.
func (w *Workspace) LoadProject(name string) (*Project, error) {
	var p Project
	if err := readJSON(filepath.Join(w.ProjectDir(name), "project.json"), &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// RepoFromURL builds a repository entry, deriving its id from the URL's last path part ("…/shop-api.git"
// becomes "shop-api").
func RepoFromURL(url, role string) (Repo, error) {
	base := strings.TrimSuffix(strings.TrimRight(url, "/"), ".git")
	if i := strings.LastIndexAny(base, "/:"); i >= 0 {
		base = base[i+1:]
	}
	id := strings.Trim(regexp.MustCompile(`[^a-z0-9-]+`).ReplaceAllString(strings.ToLower(base), "-"), "-")
	if len(id) > 63 {
		id = id[:63]
	}
	if !ValidSlug(id) {
		return Repo{}, fmt.Errorf("can't derive a repository id from %q", url)
	}
	return Repo{ID: id, URL: url, Role: role}, nil
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
}

func insideGit(dir string) bool {
	for {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

// ensureGitignore makes sure .gitignore ignores .cache/, creating it from the template or appending to it.
func ensureGitignore(dir string) error {
	path := filepath.Join(dir, ".gitignore")
	tpl, err := fs.ReadFile(ortel.Templates, "templates/workspace/gitignore")
	if err != nil {
		return err
	}
	cur, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return os.WriteFile(path, tpl, 0o644)
	} else if err != nil {
		return err
	}
	for _, l := range strings.Split(string(cur), "\n") {
		if l = strings.TrimSpace(l); l == ".cache/" || l == ".cache" || l == "/.cache/" || l == "/.cache" {
			return nil
		}
	}
	if len(cur) > 0 && !bytes.HasSuffix(cur, []byte("\n")) {
		cur = append(cur, '\n')
	}
	return os.WriteFile(path, append(append(cur, '\n'), tpl...), 0o644)
}

func writeTemplateIfMissing(name, dest string, data any) error {
	if _, err := os.Stat(dest); err == nil {
		return nil
	}
	src, err := fs.ReadFile(ortel.Templates, name)
	if err != nil {
		return err
	}
	t, err := template.New(name).Parse(string(src))
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return err
	}
	return os.WriteFile(dest, buf.Bytes(), 0o644)
}
