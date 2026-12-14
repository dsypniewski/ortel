// Package validate checks a workspace: every file against its JSON schema, then the rules schemas can't express
// (names match folders, ids are unique, versions are compatible). Agents run it before pushing anything.
package validate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/dsypniewski/ortel/internal/describe"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"github.com/dsypniewski/ortel"
	"github.com/dsypniewski/ortel/internal/facts"
	"github.com/dsypniewski/ortel/internal/gitx"
	"github.com/dsypniewski/ortel/internal/model"
	"github.com/dsypniewski/ortel/internal/semver"
	"github.com/dsypniewski/ortel/internal/workspace"
)

// Issue is one problem found. Errors make validation fail; warnings don't.
type Issue struct {
	Path    string // relative to the workspace
	Message string
	Warning bool
}

func (i Issue) String() string {
	kind := "error"
	if i.Warning {
		kind = "warning"
	}
	return fmt.Sprintf("%s: %s: %s", kind, i.Path, i.Message)
}

// Report is the result of validating a workspace.
type Report struct{ Issues []Issue }

// OK reports whether there were no errors (warnings are allowed).
func (r *Report) OK() bool {
	for _, i := range r.Issues {
		if !i.Warning {
			return false
		}
	}
	return true
}

func (r *Report) errorf(p, f string, a ...any) {
	r.Issues = append(r.Issues, Issue{Path: p, Message: fmt.Sprintf(f, a...)})
}
func (r *Report) warnf(p, f string, a ...any) {
	r.Issues = append(r.Issues, Issue{Path: p, Message: fmt.Sprintf(f, a...), Warning: true})
}

var printer = message.NewPrinter(language.English)

const schemaBase = "https://github.com/dsypniewski/ortel/schemas/"

var (
	compileOnce sync.Once
	schemas     map[string]*jsonschema.Schema
	compileErr  error
)

// Schema returns the compiled embedded schema with the given file name (e.g. "project.schema.json").
func Schema(name string) (*jsonschema.Schema, error) {
	compileOnce.Do(func() {
		c := jsonschema.NewCompiler()
		names, err := fs.Glob(ortel.Schemas, "schemas/*.schema.json")
		if err != nil {
			compileErr = err
			return
		}
		for _, n := range names {
			b, _ := fs.ReadFile(ortel.Schemas, n)
			doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
			if err != nil {
				compileErr = fmt.Errorf("%s: %w", n, err)
				return
			}
			if err := c.AddResource(schemaBase+path.Base(n), doc); err != nil {
				compileErr = err
				return
			}
		}
		schemas = map[string]*jsonschema.Schema{}
		for _, n := range names {
			s, err := c.Compile(schemaBase + path.Base(n))
			if err != nil {
				compileErr = fmt.Errorf("%s: %w", n, err)
				return
			}
			schemas[path.Base(n)] = s
		}
	})
	if compileErr != nil {
		return nil, compileErr
	}
	s, ok := schemas[name]
	if !ok {
		return nil, fmt.Errorf("no embedded schema %q", name)
	}
	return s, nil
}

// JSONFile validates one JSON file against an embedded schema (for example "facts.schema.json").
func JSONFile(file, schema string) *Report {
	r := &Report{}
	r.checkFile(filepath.Dir(file), file, schema)
	return r
}

// checkFile validates one JSON file against a schema, adding one issue per failing location. It reports whether
// the file was valid.
func (r *Report) checkFile(ws, file, schema string) bool {
	rel, _ := filepath.Rel(ws, file)
	b, err := os.ReadFile(file)
	if err != nil {
		r.errorf(rel, "can't read: %v", err)
		return false
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err != nil {
		r.errorf(rel, "not valid JSON: %v", err)
		return false
	}
	s, err := Schema(schema)
	if err != nil {
		r.errorf(rel, "internal: %v", err)
		return false
	}
	err = s.Validate(inst)
	if err == nil {
		return true
	}
	ve, ok := err.(*jsonschema.ValidationError)
	if !ok {
		r.errorf(rel, "%v", err)
		return false
	}
	// Report the leaves of the error tree: they say what is actually wrong ("does not match pattern …"), where the
	// inner nodes only say that a $ref or a group failed.
	var msgs []string
	var walk func(e *jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if len(e.Causes) > 0 {
			for _, c := range e.Causes {
				walk(c)
			}
			return
		}
		loc := "/" + strings.Join(e.InstanceLocation, "/")
		if loc == "/" {
			loc = "(top level)"
		}
		msgs = append(msgs, fmt.Sprintf("%s: %s", loc, e.ErrorKind.LocalizedString(printer)))
	}
	walk(ve)
	sort.Strings(msgs)
	for _, m := range slices.Compact(msgs) {
		r.errorf(rel, "%s", m)
	}
	return false
}

// Workspace validates the workspace in dir, as seen by this tool version.
func Workspace(dir string, tool semver.Version) (*Report, error) {
	r := &Report{}
	if !r.checkFile(dir, filepath.Join(dir, workspace.FileName), "workspace.schema.json") {
		return r, nil
	}
	w, err := workspace.Load(dir)
	if err != nil {
		return nil, err
	}
	if err := w.CheckCompat(tool, false); err != nil {
		r.errorf(workspace.FileName, "%v", err)
		return r, nil
	}
	if rng, err := semver.ParseRange(w.File.Ortel); err != nil {
		r.errorf(workspace.FileName, "%v", err)
	} else if !rng.Contains(tool) {
		r.warnf(workspace.FileName, "pins ortel %s, but this is ortel %s: it can check this workspace but won't write to it", rng, tool)
	}
	if !slices.IsSorted(w.File.Projects) {
		r.warnf(workspace.FileName, "projects aren't sorted (ortel keeps them sorted so the file stays stable)")
	}
	if b, err := os.ReadFile(filepath.Join(dir, ".gitignore")); err != nil || !strings.Contains(string(b), ".cache") {
		r.warnf(".gitignore", "should ignore .cache/ (source clones and rebuildable caches must not be committed)")
	}

	listed := map[string]bool{}
	for _, name := range w.File.Projects {
		listed[name] = true
		r.project(w, name)
	}
	// project folders on disk that the workspace file doesn't list
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() && !listed[e.Name()] {
			if _, err := os.Stat(filepath.Join(dir, e.Name(), "project.json")); err == nil {
				r.warnf(e.Name(), "has a project.json but isn't listed in %s", workspace.FileName)
			}
		}
	}
	return r, nil
}

func (r *Report) project(w *workspace.Workspace, name string) {
	pdir := w.ProjectDir(name)
	if fi, err := os.Stat(pdir); err != nil || !fi.IsDir() {
		r.errorf(name, "listed in %s but the folder is missing", workspace.FileName)
		return
	}
	if r.checkFile(w.Dir, filepath.Join(pdir, "project.json"), "project.schema.json") {
		p, err := w.LoadProject(name)
		if err != nil {
			r.errorf(name+"/project.json", "%v", err)
		} else {
			if p.Name != name {
				r.errorf(name+"/project.json", "name is %q but the folder is %q: they must match", p.Name, name)
			}
			ids, urls := map[string]bool{}, map[string]bool{}
			for i, repo := range p.Repos {
				if ids[repo.ID] {
					r.errorf(name+"/project.json", "repos[%d]: id %q is used twice", i, repo.ID)
				}
				ids[repo.ID] = true
				u := strings.TrimSuffix(strings.TrimRight(repo.URL, "/"), ".git")
				if urls[u] {
					r.warnf(name+"/project.json", "repos[%d]: %s is listed twice", i, repo.URL)
				}
				urls[u] = true
			}
			if len(p.Repos) == 0 {
				r.warnf(name+"/project.json", "has no repositories yet")
			}
		}
	}
	meta := filepath.Join(pdir, "data", "meta.json")
	if _, err := os.Stat(meta); err != nil {
		r.errorf(name+"/data/meta.json", "missing")
	} else if r.checkFile(w.Dir, meta, "meta.schema.json") {
		var m workspace.Meta
		b, _ := os.ReadFile(meta)
		if err := json.Unmarshal(b, &m); err == nil && m.Schema != w.File.Schema {
			r.errorf(name+"/data/meta.json", "data layout version %d differs from the workspace's %d", m.Schema, w.File.Schema)
		}
	}
	for _, d := range []string{"notes", "overrides"} {
		if fi, err := os.Stat(filepath.Join(pdir, d)); err != nil || !fi.IsDir() {
			r.warnf(name+"/"+d, "folder is missing")
		}
	}
	r.mapFiles(w, name)
}

// mapFiles checks a project's map (data/model/) when it has one: the schemas, the rules every map follows, the
// id registry, and, when the repository is cloned, the cited files and facts and that every file has an owner.
func (r *Report) mapFiles(w *workspace.Workspace, name string) {
	dir := model.Dir(w.ProjectDir(name))
	mapRel := name + "/data/model/" + model.MapFile
	regRel := name + "/data/model/" + model.RegistryFile
	if _, err := os.Stat(filepath.Join(dir, model.MapFile)); err != nil {
		return
	}
	ok := r.checkFile(w.Dir, filepath.Join(dir, model.MapFile), "map.schema.json")
	if _, err := os.Stat(filepath.Join(dir, describe.File)); err == nil {
		r.checkFile(w.Dir, filepath.Join(dir, describe.File), "descriptions.schema.json")
	}
	if _, err := os.Stat(filepath.Join(dir, model.RegistryFile)); err != nil {
		r.errorf(regRel, "missing: the map needs its id registry (written by `ortel map apply`)")
		return
	}
	if !r.checkFile(w.Dir, filepath.Join(dir, model.RegistryFile), "elements.schema.json") || !ok {
		return
	}
	m, reg, err := model.Load(w.ProjectDir(name))
	if err != nil {
		r.errorf(mapRel, "%v", err)
		return
	}
	registered := map[string]bool{}
	for _, e := range reg.Elements {
		registered[e.ID] = true
	}
	for _, e := range m.Elements {
		if !registered[e.ID] {
			r.errorf(mapRel, "%s: not in %s; maps are written by `ortel map apply`, not by hand", e.ID, model.RegistryFile)
		}
	}
	p, err := w.LoadProject(name)
	if err != nil {
		return
	}
	var snap *facts.Snapshot
	var exclude []string
	if len(p.Repos) == 1 && len(m.Repos) == 1 {
		repo := p.Repos[0]
		exclude = append(slices.Clone(p.Exclude), repo.Exclude...)
		if g, err := gitx.Open(w.CloneDir(name, repo.ID)); err != nil {
			r.warnf(mapRel, "files and facts not checked: %s isn't cloned here (run `ortel ingest`)", repo.ID)
		} else if snap, _, err = facts.Build(g, repo.ID, m.Repos[0].Commit, facts.Options{CacheDir: w.CacheDir(), Project: name, Exclude: exclude}); err != nil {
			r.warnf(mapRel, "files and facts not checked: %v (run `ortel ingest`)", err)
			snap = nil
		}
	}
	for _, i := range model.Check(&model.Proposal{Map: *m}, reg, snap, exclude) {
		where := mapRel
		if i.Where != "" {
			where += ": " + i.Where
		}
		if i.Warning {
			r.warnf(where, "%s", i.Msg)
		} else {
			r.errorf(where, "%s", i.Msg)
		}
	}
}
