// Package view builds the data the viewer reads (the query layer of design section 7, in its first form): the
// map, plus what the facts say about each element (files, languages, units, wiring) and arrows derived from facts
// alone. It is deterministic: the same map and facts give the same bytes.
package view

import (
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/dsypniewski/ortel/internal/facts"
	"github.com/dsypniewski/ortel/internal/model"
)

// FormatVersion is the version of the view data (schemas/view.schema.json).
const FormatVersion = 1

// View is everything the viewer shows for one project.
type View struct {
	Format    int              `json:"format"`
	Project   Project          `json:"project"`
	Repo      Repo             `json:"repo"`
	Analysis  model.Analysis   `json:"analysis"`
	Elements  []Element        `json:"elements"`
	Relations []model.Relation `json:"relations"`
	Derived   []Derived        `json:"derived"`
	Files     []File           `json:"files"`
}

// Project names the project.
type Project struct {
	Name  string `json:"name"`
	Title string `json:"title,omitempty"`
}

// Repo is the repository the map describes, with a link pattern for files when the host is known.
type Repo struct {
	ID     string `json:"id"`
	URL    string `json:"url"`
	Commit string `json:"commit"`
	Tree   string `json:"tree"`
	// Web is the URL prefix of a file at the commit (append the path), or "" when the host isn't known.
	Web string `json:"web,omitempty"`
	// LineStyle is how the host links to lines: "#L12-L40" ("github") or "#L12-40" ("gitlab").
	LineStyle string `json:"lineStyle,omitempty"`
}

// Element is a map element plus what the facts say about the files it owns.
type Element struct {
	model.Element
	Files      int            `json:"files"`      // files it owns directly
	FilesTotal int            `json:"filesTotal"` // with its descendants
	Langs      map[string]int `json:"langs,omitempty"`
	Units      []Unit         `json:"units,omitempty"`
	Serves     []string       `json:"serves,omitempty"` // gRPC services served by its own files
	Calls      []string       `json:"calls,omitempty"`  // gRPC services its files create clients for
	Env        []string       `json:"env,omitempty"`    // environment variables its code reads
	Routes     []string       `json:"routes,omitempty"` // HTTP routes its code registers
}

// Unit is a build or deploy unit owned by an element.
type Unit struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// Derived is an arrow found from facts alone, with no agent involved: a gRPC client of a service another element
// serves, or an import of code another element owns.
type Derived struct {
	From     string     `json:"from"`
	To       string     `json:"to"`
	Kind     string     `json:"kind"` // grpc, import
	Labels   []string   `json:"labels"`
	Evidence []Evidence `json:"evidence"`
}

// Evidence is a file and the fact in it behind a derived arrow.
type Evidence struct {
	Path string `json:"path"`
	Fact string `json:"fact"`
}

// File is one file and the element that owns it.
type File struct {
	Path  string `json:"path"`
	Owner string `json:"owner,omitempty"`
	Lang  string `json:"lang,omitempty"`
}

// maxDerivedEvidence caps the evidence listed per derived arrow.
const maxDerivedEvidence = 12

// Build makes the view of a map. snap must be the facts of the map's commit.
func Build(m *model.Map, snap *facts.Snapshot, project Project, repoURL string) *View {
	v := &View{Format: FormatVersion, Project: project, Analysis: m.Analysis, Relations: m.Relations,
		Elements: []Element{}, Files: []File{}}
	if len(m.Repos) > 0 {
		r := m.Repos[0]
		v.Repo = Repo{ID: r.ID, URL: repoURL, Commit: r.Commit, Tree: r.Tree}
		v.Repo.Web, v.Repo.LineStyle = webBase(repoURL, r.Commit)
	}
	if v.Relations == nil {
		v.Relations = []model.Relation{}
	}

	paths := make([]string, len(snap.Files))
	byPath := map[string]*facts.File{}
	for i := range snap.Files {
		paths[i] = snap.Files[i].Path
		byPath[paths[i]] = &snap.Files[i]
	}
	owners, _ := model.Owners(m, paths)
	for _, p := range paths {
		f := File{Path: p, Owner: owners[p].Element}
		if fa := byPath[p].Facts; fa != nil {
			f.Lang = fa.Lang
		}
		v.Files = append(v.Files, f)
	}

	idx := map[string]int{}
	for i, e := range m.Elements {
		idx[e.ID] = i
		v.Elements = append(v.Elements, Element{Element: e})
	}
	parent := func(id string) string { return m.Elements[idx[id]].Parent }

	// What each element's own files say.
	type agg struct{ serves, calls, env, routes map[string]bool }
	aggs := map[string]*agg{}
	for _, p := range paths {
		o := owners[p].Element
		if o == "" {
			continue
		}
		el := &v.Elements[idx[o]]
		el.Files++
		for a := o; a != ""; a = parent(a) {
			v.Elements[idx[a]].FilesTotal++
		}
		fa := byPath[p].Facts
		if fa == nil {
			continue
		}
		if el.Langs == nil {
			el.Langs = map[string]int{}
		}
		el.Langs[fa.Lang]++
		if fa.Generated {
			continue
		}
		if aggs[o] == nil {
			aggs[o] = &agg{map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}}
		}
		for _, r := range fa.Refs {
			switch r.Kind {
			case "grpc-serves":
				aggs[o].serves[r.Value] = true
			case "grpc-calls":
				aggs[o].calls[r.Value] = true
			case "env-read":
				aggs[o].env[r.Value] = true
			case "http-route":
				aggs[o].routes[r.Value] = true
			}
		}
	}
	for id, a := range aggs {
		el := &v.Elements[idx[id]]
		el.Serves, el.Calls, el.Env, el.Routes = keys(a.serves), keys(a.calls), keys(a.env), keys(a.routes)
	}
	for _, u := range snap.Units {
		if u.Test || len(u.Evidence) == 0 {
			continue
		}
		if o := owners[u.Evidence[0]].Element; o != "" {
			el := &v.Elements[idx[o]]
			el.Units = append(el.Units, Unit{Kind: u.Kind, Name: u.Name, Path: u.Path})
		}
	}

	v.Derived = derive(snap, owners, byPath)
	return v
}

// derive finds arrows from facts: gRPC calls matched to the elements that serve the service, and imports that
// resolve to files another element owns.
func derive(snap *facts.Snapshot, owners map[string]model.Owner, byPath map[string]*facts.File) []Derived {
	type key struct{ from, to, kind string }
	edges := map[key]*Derived{}
	add := func(from, to, kind, label string, ev Evidence) {
		if from == "" || to == "" || from == to {
			return
		}
		k := key{from, to, kind}
		d := edges[k]
		if d == nil {
			d = &Derived{From: from, To: to, Kind: kind}
			edges[k] = d
		}
		if !slices.Contains(d.Labels, label) {
			d.Labels = append(d.Labels, label)
		}
		if len(d.Evidence) < maxDerivedEvidence && !slices.Contains(d.Evidence, ev) {
			d.Evidence = append(d.Evidence, ev)
		}
	}

	// gRPC: who serves each service (non-generated code only).
	servers := map[string][]string{}
	for _, f := range snap.Files {
		if f.Facts == nil || f.Facts.Generated {
			continue
		}
		for _, r := range f.Facts.Refs {
			if r.Kind == "grpc-serves" {
				if o := owners[f.Path].Element; o != "" && !slices.Contains(servers[r.Value], o) {
					servers[r.Value] = append(servers[r.Value], o)
				}
			}
		}
	}
	// Imports: index Go packages by import path, and every file by path for relative imports.
	goPkgs := map[string]string{} // import path -> folder
	for _, f := range snap.Files {
		if f.Facts != nil && f.Facts.Lang == "go.mod" && f.Facts.Name != "" {
			goPkgs[f.Facts.Name] = path.Dir(f.Path)
		}
	}
	dirOwner := map[string]string{} // folder -> owner of its Go files (first, in path order)
	for _, f := range snap.Files {
		if f.Facts != nil && f.Facts.Lang == "go" {
			d := path.Dir(f.Path)
			if _, ok := dirOwner[d]; !ok {
				dirOwner[d] = owners[f.Path].Element
			}
		}
	}
	resolveGo := func(imp string) string {
		for mod, dir := range goPkgs {
			if imp == mod || strings.HasPrefix(imp, mod+"/") {
				d := path.Join(dir, strings.TrimPrefix(imp, mod))
				return dirOwner[path.Clean(d)]
			}
		}
		return ""
	}
	exists := func(p string) string {
		if byPath[p] != nil {
			return owners[p].Element
		}
		return ""
	}
	resolveRel := func(from, imp string, exts []string) string {
		base := path.Join(path.Dir(from), imp)
		for _, e := range exts {
			if o := exists(base + e); o != "" {
				return o
			}
		}
		return ""
	}

	for _, f := range snap.Files {
		if f.Facts == nil || f.Facts.Generated {
			continue
		}
		from := owners[f.Path].Element
		for _, r := range f.Facts.Refs {
			if r.Kind == "grpc-calls" {
				for _, to := range servers[r.Value] {
					add(from, to, "grpc", r.Value, Evidence{Path: f.Path, Fact: "grpc-calls:" + r.Value})
				}
			}
		}
		for _, imp := range f.Facts.Imports {
			var to string
			switch f.Facts.Lang {
			case "go":
				to = resolveGo(imp)
			case "javascript", "typescript":
				if strings.HasPrefix(imp, ".") {
					to = resolveRel(f.Path, imp, []string{"", ".js", ".ts", ".tsx", ".jsx", ".mjs", "/index.js", "/index.ts"})
				}
			case "python":
				if !strings.HasPrefix(imp, ".") {
					p := strings.ReplaceAll(imp, ".", "/")
					to = resolveRel(f.Path, p, []string{".py", "/__init__.py"})
				}
			}
			add(from, to, "import", imp, Evidence{Path: f.Path, Fact: "import:" + imp})
		}
	}
	out := make([]Derived, 0, len(edges))
	for _, d := range edges {
		sort.Strings(d.Labels)
		slices.SortFunc(d.Evidence, func(a, b Evidence) int { return strings.Compare(a.Path+a.Fact, b.Path+b.Fact) })
		out = append(out, *d)
	}
	slices.SortFunc(out, func(a, b Derived) int {
		return strings.Compare(a.From+"\x00"+a.To+"\x00"+a.Kind, b.From+"\x00"+b.To+"\x00"+b.Kind)
	})
	return out
}

var (
	githubRe = regexp.MustCompile(`^(?:https?://|git@)(github\.com)[/:]([^/]+)/([^/]+?)(?:\.git)?/?$`)
	gitlabRe = regexp.MustCompile(`^(?:https?://|git@)(gitlab\.com)[/:](.+?)(?:\.git)?/?$`)
)

// webBase returns the URL prefix for a file at a commit on a known host.
func webBase(url, commit string) (string, string) {
	if m := githubRe.FindStringSubmatch(url); m != nil {
		return "https://github.com/" + m[2] + "/" + m[3] + "/blob/" + commit + "/", "github"
	}
	if m := gitlabRe.FindStringSubmatch(url); m != nil {
		return "https://gitlab.com/" + m[2] + "/-/blob/" + commit + "/", "gitlab"
	}
	return "", ""
}

func keys(m map[string]bool) []string {
	if len(m) == 0 {
		return nil
	}
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
