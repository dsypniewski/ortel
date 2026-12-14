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
	Code      []Code           `json:"code"`      // the code level: folders and files inside each element
	CodeLinks []CodeLink       `json:"codeLinks"` // imports and gRPC calls between files, calls between declarations

	symIDs []symRef // declaration nodes in the order they were added, for callLinks
}

// Code is a folder or file inside an element: the level below the map, worked out from the files it owns. Folder
// chains with nothing else in them are folded into one node ("src/main/java/"). An element that also has map
// children gets one "Code" folder holding its own files, so the map level stays uncluttered.
type Code struct {
	ID      string       `json:"id"`     // "c:<element>" (its code folder), "d:<element>:<dir>/", "f:<path>" or "s:<path>#<name>"
	Parent  string       `json:"parent"` // an element id or another code id
	Element string       `json:"element"`
	Kind    string       `json:"kind"` // folder, file, symbol
	Name    string       `json:"name"`
	Path    string       `json:"path"`            // the folder (with a trailing slash) or file
	Files   int          `json:"files,omitempty"` // files below a folder
	Lang    string       `json:"lang,omitempty"`
	Gen     bool         `json:"generated,omitempty"`
	Symbols []CodeSymbol `json:"symbols,omitempty"` // what a file declares, in line order
	Decl    string       `json:"decl,omitempty"`    // a symbol's kind: type, class, interface, func, method
	Line    int          `json:"line,omitempty"`    // a symbol's first and last line
	End     int          `json:"end,omitempty"`
}

// CodeSymbol is something a file declares: a type, class, function or method, or a contract, resource or object.
type CodeSymbol struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	Line int    `json:"line,omitempty"`
}

// CodeLink is an import or gRPC call from a file to a file or folder, or a call or use from one declaration to
// another.
type CodeLink struct {
	From   string   `json:"from"`
	To     string   `json:"to"`
	Kind   string   `json:"kind"` // grpc, import, call
	Labels []string `json:"labels"`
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
		Elements: []Element{}, Files: []File{}, Code: []Code{}, CodeLinks: []CodeLink{}}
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

	dirNode := v.buildCode(m, paths, owners, byPath)
	v.Derived, v.CodeLinks = derive(snap, owners, byPath, dirNode)
	v.CodeLinks = append(v.CodeLinks, v.callLinks(snap, byPath)...)
	slices.SortFunc(v.CodeLinks, func(a, b CodeLink) int {
		return strings.Compare(a.From+"\x00"+a.To+"\x00"+a.Kind, b.From+"\x00"+b.To+"\x00"+b.Kind)
	})
	return v
}

// maxSymbols caps the declarations listed per file.
const maxSymbols = 60

// buildCode adds the folders and files of every element and returns, for each folder, the code node (or element)
// that stands for it.
func (v *View) buildCode(m *model.Map, paths []string, owners map[string]model.Owner, byPath map[string]*facts.File) map[string]string {
	hasKids := map[string]bool{}
	for _, e := range m.Elements {
		if e.Parent != "" {
			hasKids[e.Parent] = true
		}
	}
	own := map[string][]string{}
	var ids []string
	for _, p := range paths {
		if o := owners[p].Element; o != "" {
			if own[o] == nil {
				ids = append(ids, o)
			}
			own[o] = append(own[o], p)
		}
	}
	sort.Strings(ids)
	dirNode := map[string]string{}
	for _, el := range ids {
		files := own[el]
		root := commonDir(files)
		top := el
		if hasKids[el] {
			top = "c:" + el
			name := "Code"
			if e := m.ElementByID(el); e != nil && e.Kind == model.System {
				name = "Other files" // what no part of the system claims: READMEs, docs, root config
			}
			v.Code = append(v.Code, Code{ID: top, Parent: el, Element: el, Kind: "folder", Name: name, Path: root, Files: len(files)})
		}
		if _, ok := dirNode[root]; !ok {
			dirNode[root] = top
		}
		v.addDir(el, top, root, files, byPath, dirNode)
	}
	return dirNode
}

// addDir adds the entries of folder dir (whose node is parent): its subfolders, folded where they hold only one
// folder, then its files.
func (v *View) addDir(el, parent, dir string, files []string, byPath map[string]*facts.File, dirNode map[string]string) {
	sub := map[string][]string{}
	var here, names []string
	for _, f := range files {
		rest := strings.TrimPrefix(f, dir)
		if i := strings.Index(rest, "/"); i >= 0 {
			n := rest[:i+1]
			if sub[n] == nil {
				names = append(names, n)
			}
			sub[n] = append(sub[n], f)
		} else {
			here = append(here, f)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		fs := sub[n]
		d := dir + n
		chain := []string{d}
		// Fold a folder that holds exactly one folder and no files into it.
		for {
			c := commonDir(fs)
			if c == d || !strings.HasPrefix(c, d) {
				break
			}
			next := d + strings.SplitAfter(strings.TrimPrefix(c, d), "/")[0]
			d = next
			chain = append(chain, d)
		}
		id := "d:" + el + ":" + d
		v.Code = append(v.Code, Code{ID: id, Parent: parent, Element: el, Kind: "folder", Name: strings.TrimPrefix(d, dir), Path: d, Files: len(fs)})
		for _, c := range chain {
			if _, ok := dirNode[c]; !ok {
				dirNode[c] = id
			}
		}
		v.addDir(el, id, d, fs, byPath, dirNode)
	}
	for _, f := range here {
		c := Code{ID: "f:" + f, Parent: parent, Element: el, Kind: "file", Name: path.Base(f), Path: f}
		if fa := byPath[f].Facts; fa != nil {
			c.Lang, c.Gen = fa.Lang, fa.Generated
			for _, s := range fa.Symbols {
				c.Symbols = append(c.Symbols, CodeSymbol{Kind: s.Kind, Name: s.Name, Line: s.Line})
			}
			slices.SortStableFunc(c.Symbols, func(a, b CodeSymbol) int { return a.Line - b.Line })
			if len(c.Symbols) > maxSymbols {
				c.Symbols = c.Symbols[:maxSymbols]
			}
		}
		v.Code = append(v.Code, c)
		v.addSymbols(el, f, byPath[f].Facts)
	}
}

// commonDir is the longest folder ("a/b/", or "") that holds every path.
func commonDir(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	pre := paths[0]
	if i := strings.LastIndex(pre, "/"); i >= 0 {
		pre = pre[:i+1]
	} else {
		return ""
	}
	for _, p := range paths[1:] {
		for !strings.HasPrefix(p, pre) {
			pre = pre[:len(pre)-1]
			i := strings.LastIndex(pre, "/")
			if i < 0 {
				return ""
			}
			pre = pre[:i+1]
		}
	}
	return pre
}

// derive finds arrows from facts: gRPC calls matched to the files that serve the service, and imports that resolve
// to files or packages. It returns them between elements (Derived) and between code nodes (CodeLink).
func derive(snap *facts.Snapshot, owners map[string]model.Owner, byPath map[string]*facts.File, dirNode map[string]string) ([]Derived, []CodeLink) {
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

	type lkey struct{ from, to, kind string }
	links := map[lkey]*CodeLink{}
	link := func(from, to, kind, label string) {
		if from == "" || to == "" || from == to {
			return
		}
		k := lkey{from, to, kind}
		l := links[k]
		if l == nil {
			l = &CodeLink{From: from, To: to, Kind: kind}
			links[k] = l
		}
		if !slices.Contains(l.Labels, label) {
			l.Labels = append(l.Labels, label)
		}
	}

	// gRPC: which files serve each service (non-generated code only).
	servers := map[string][]string{}
	for _, f := range snap.Files {
		if f.Facts == nil || f.Facts.Generated {
			continue
		}
		for _, r := range f.Facts.Refs {
			if r.Kind == "grpc-serves" && owners[f.Path].Element != "" {
				servers[r.Value] = append(servers[r.Value], f.Path)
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
	// Each resolver returns the element and the code node an import lands in.
	resolveGo := func(imp string) (string, string) {
		for mod, dir := range goPkgs {
			if imp == mod || strings.HasPrefix(imp, mod+"/") {
				d := path.Clean(path.Join(dir, strings.TrimPrefix(imp, mod)))
				key := d + "/"
				if d == "." {
					key = ""
				}
				return dirOwner[d], dirNode[key]
			}
		}
		return "", ""
	}
	resolveRel := func(from, imp string, exts []string) (string, string) {
		base := path.Join(path.Dir(from), imp)
		for _, e := range exts {
			if p := base + e; byPath[p] != nil && owners[p].Element != "" {
				return owners[p].Element, "f:" + p
			}
		}
		return "", ""
	}

	for _, f := range snap.Files {
		if f.Facts == nil || f.Facts.Generated {
			continue
		}
		from := owners[f.Path].Element
		if from == "" {
			continue
		}
		self := "f:" + f.Path
		for _, r := range f.Facts.Refs {
			if r.Kind == "grpc-calls" {
				for _, sp := range servers[r.Value] {
					add(from, owners[sp].Element, "grpc", r.Value, Evidence{Path: f.Path, Fact: "grpc-calls:" + r.Value})
					link(self, "f:"+sp, "grpc", r.Value)
				}
			}
		}
		for _, imp := range f.Facts.Imports {
			var to, node string
			switch f.Facts.Lang {
			case "go":
				to, node = resolveGo(imp)
			case "javascript", "typescript":
				if strings.HasPrefix(imp, ".") {
					to, node = resolveRel(f.Path, imp, []string{"", ".js", ".ts", ".tsx", ".jsx", ".mjs", "/index.js", "/index.ts"})
				}
			case "python":
				if !strings.HasPrefix(imp, ".") {
					p := strings.ReplaceAll(imp, ".", "/")
					to, node = resolveRel(f.Path, p, []string{".py", "/__init__.py"})
				}
			}
			add(from, to, "import", imp, Evidence{Path: f.Path, Fact: "import:" + imp})
			link(self, node, "import", imp)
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
	cl := make([]CodeLink, 0, len(links))
	for _, l := range links {
		sort.Strings(l.Labels)
		cl = append(cl, *l)
	}
	slices.SortFunc(cl, func(a, b CodeLink) int {
		return strings.Compare(a.From+"\x00"+a.To+"\x00"+a.Kind, b.From+"\x00"+b.To+"\x00"+b.Kind)
	})
	return out, cl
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
