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
	"github.com/dsypniewski/ortel/internal/index"
	"github.com/dsypniewski/ortel/internal/model"
)

// FormatVersion is the version of the view data (schemas/view.schema.json).
const FormatVersion = 2

// View is everything the viewer shows for one project.
type View struct {
	Format    int            `json:"format"`
	Project   Project        `json:"project"`
	Repo      Repo           `json:"repo"`
	Analysis  model.Analysis `json:"analysis"`
	Elements  []Element      `json:"elements"`
	Relations []Relation     `json:"relations"`
	Derived   []Derived      `json:"derived"`
	Files     []File         `json:"files"`
	Code      []Code         `json:"code"`      // the code level: folders and files inside each element
	CodeLinks []CodeLink     `json:"codeLinks"` // imports and gRPC calls between files, calls between declarations

	Index *IndexStatus `json:"index,omitempty"` // how the calls were found; absent when the commit has no index

	symIDs []symRef // declaration nodes in the order they were added, for indexLinks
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
	Test    bool         `json:"test,omitempty"`    // test code or test data, and the declarations in it
	Symbols []CodeSymbol `json:"symbols,omitempty"` // what a file declares, in line order
	Decl    string       `json:"decl,omitempty"`    // a symbol's kind: type, class, interface, func, method
	Line    int          `json:"line,omitempty"`    // a symbol's first and last line
	End     int          `json:"end,omitempty"`
	NoIndex *NoIndex     `json:"noIndex,omitempty"` // a source file whose calls the index lacks, and why
	Supers  []string     `json:"supers,omitempty"`  // the types a type extends or implements, by name
	Role    string       `json:"role,omitempty"`    // a declaration's special role (see Role)
}

// NoIndex says why a source file's calls aren't known.
type NoIndex struct {
	Reason string `json:"reason"`
	Docs   string `json:"docs,omitempty"` // how to set up what is missing
}

// CodeSymbol is something a file declares: a type, class, function or method, or a contract, resource or object.
type CodeSymbol struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	Line int    `json:"line,omitempty"`
	Role string `json:"role,omitempty"`
}

// CodeLink is an import or gRPC call from a file to a file or folder, or a call or use from one declaration to
// another.
type CodeLink struct {
	From   string   `json:"from"`
	To     string   `json:"to"`
	Kind   string   `json:"kind"` // grpc, import (files); call, rpc, extends, implements (declarations)
	Labels []string `json:"labels"`
	Via    string   `json:"via,omitempty"` // "interface": a call to an interface method, drawn to an implementation
}

// Relation is a map relation, with the files its evidence cites inside each end.
type Relation struct {
	model.Relation
	FromFiles []string `json:"fromFiles,omitempty"` // cited files owned by the from element or its descendants
	ToFiles   []string `json:"toFiles,omitempty"`
}

// IndexStatus says which parts of the code the indexers covered, so the viewer can say where calls are missing.
type IndexStatus struct {
	Units []IndexUnit `json:"units"`
}

// IndexUnit is one indexed unit (see internal/index).
type IndexUnit struct {
	Lang    string `json:"lang"`
	Path    string `json:"path"`
	Tool    string `json:"tool"`
	Status  string `json:"status"` // ok, no-tool, failed
	Message string `json:"message,omitempty"`
	Docs    string `json:"docs,omitempty"` // how to set the tool up, when it is missing or failed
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

// Build makes the view of a map. snap must be the facts of the map's commit, and calls what its indexes say
// (nil when the commit hasn't been indexed).
func Build(m *model.Map, snap *facts.Snapshot, project Project, repoURL string, calls *index.Graph) *View {
	v := &View{Format: FormatVersion, Project: project, Analysis: m.Analysis, Relations: []Relation{},
		Elements: []Element{}, Files: []File{}, Code: []Code{}, CodeLinks: []CodeLink{}}
	if len(m.Repos) > 0 {
		r := m.Repos[0]
		v.Repo = Repo{ID: r.ID, URL: repoURL, Commit: r.Commit, Tree: r.Tree}
		v.Repo.Web, v.Repo.LineStyle = webBase(repoURL, r.Commit)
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

	// Each relation's cited files inside each of its ends: where the arrow starts and ends once the card is open.
	for _, r := range m.Relations {
		vr := Relation{Relation: r}
		for _, ev := range r.Evidence {
			o := owners[ev.Path].Element
			if byPath[ev.Path] == nil || o == "" {
				continue
			}
			for a := o; a != ""; a = parent(a) {
				if a == r.From && !slices.Contains(vr.FromFiles, ev.Path) {
					vr.FromFiles = append(vr.FromFiles, ev.Path)
				}
				if a == r.To && !slices.Contains(vr.ToFiles, ev.Path) {
					vr.ToFiles = append(vr.ToFiles, ev.Path)
				}
			}
		}
		slices.Sort(vr.FromFiles)
		slices.Sort(vr.ToFiles)
		v.Relations = append(v.Relations, vr)
	}

	inDir := v.buildCode(m, paths, owners, byPath)
	v.Derived, v.CodeLinks = derive(snap, owners, byPath, inDir)
	if calls != nil {
		v.CodeLinks = append(v.CodeLinks, v.indexLinks(calls)...)
		v.Index = &IndexStatus{Units: []IndexUnit{}}
		for _, u := range calls.Manifest.Units {
			iu := IndexUnit{Lang: u.Lang, Path: u.Path, Tool: u.Tool, Status: u.Status, Message: u.Message}
			if u.Status != index.StatusOK {
				iu.Docs = index.DocsURL + "#" + index.Tools[u.Lang].Anchor
			}
			v.Index.Units = append(v.Index.Units, iu)
		}
		v.markUnindexed(calls.Manifest)
	}
	slices.SortFunc(v.CodeLinks, func(a, b CodeLink) int {
		return strings.Compare(a.From+"\x00"+a.To+"\x00"+a.Kind, b.From+"\x00"+b.To+"\x00"+b.Kind)
	})
	return v
}

// indexedLangs are the file languages each unit language's indexer reads.
var indexedLangs = map[string][]string{
	"go": {"go"}, "typescript": {"typescript", "javascript"}, "javascript": {"javascript"}, "python": {"python"},
	"csharp": {"csharp"}, "java": {"java"},
}

// markUnindexed notes on each hand-written source file that no indexed unit covers why its calls are missing:
// its unit's tool is missing or failed, or it belongs to no unit.
func (v *View) markUnindexed(m *index.Manifest) {
	for i := range v.Code {
		c := &v.Code[i]
		if c.Kind != "file" || c.Gen {
			continue
		}
		var best *index.UnitResult
		known := false
		for _, ls := range indexedLangs {
			known = known || slices.Contains(ls, c.Lang)
		}
		for j, u := range m.Units {
			if !slices.Contains(indexedLangs[u.Lang], c.Lang) {
				continue
			}
			if (u.Path == "" || strings.HasPrefix(c.Path, u.Path+"/")) && (best == nil || len(u.Path) > len(best.Path)) {
				best = &m.Units[j]
			}
		}
		switch {
		case best == nil && known:
			c.NoIndex = &NoIndex{Reason: "it is in no project an indexer could run on (no build file such as go.mod, package.json or pyproject.toml above it)"}
		case best == nil || best.Status == index.StatusOK:
		case best.Status == index.StatusNoTool:
			c.NoIndex = &NoIndex{Reason: best.Message, Docs: index.DocsURL + "#" + index.Tools[best.Lang].Anchor}
		default:
			c.NoIndex = &NoIndex{Reason: best.Tool + " failed on " + displayDir(best.Path), Docs: index.DocsURL + "#" + index.Tools[best.Lang].Anchor}
		}
	}
}

func displayDir(p string) string {
	if p == "" {
		return "the repository root"
	}
	return p + "/"
}

// maxSymbols caps the declarations listed per file.
const maxSymbols = 60

// sourceLangs are the file types that make up what an element is: program source, API definitions and the
// files that define infrastructure. Their files sit straight inside the element; every other file (build files,
// docs, assets, templates) goes in the element's "Other files" section.
var sourceLangs = map[string]bool{
	"go": true, "javascript": true, "typescript": true, "python": true, "java": true, "csharp": true, "proto": true,
	"kubernetes": true, "kustomize": true, "yaml-template": true, "helm-chart": true, "terraform": true,
	"github-workflow": true, "skaffold": true,
}

// buildCode adds the code level: each element's source files as direct children (named by their path below the
// element's own folder, so the folder still shows), with their declarations inside them, and the rest of its
// files in one flat "Other files" section. An element with no source files holds its files directly. It
// returns, for each folder, the source files in it, which Go imports resolve to.
func (v *View) buildCode(m *model.Map, paths []string, owners map[string]model.Owner, byPath map[string]*facts.File) map[string][]string {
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
	inDir := map[string][]string{}
	for _, el := range ids {
		files := own[el]
		root := commonDir(files)
		var src, other []string
		for _, f := range files {
			if fa := byPath[f].Facts; fa != nil && sourceLangs[fa.Lang] {
				src = append(src, f)
			} else {
				other = append(other, f)
			}
		}
		otherParent := el
		if len(src) > 0 && len(other) > 0 {
			otherParent = "o:" + el
			v.Code = append(v.Code, Code{ID: otherParent, Parent: el, Element: el, Kind: "folder", Name: "Other files", Path: root, Files: len(other)})
		}
		for _, f := range src {
			v.addFile(el, el, root, f, byPath)
			if fa := byPath[f].Facts; fa.Lang == "go" && !strings.HasSuffix(f, "_test.go") {
				d := path.Dir(f)
				inDir[d] = append(inDir[d], "f:"+f)
			}
		}
		for _, f := range other {
			v.addFile(el, otherParent, root, f, byPath)
		}
	}
	return inDir
}

// addFile adds file f, under parent, with its declarations.
func (v *View) addFile(el, parent, root, f string, byPath map[string]*facts.File) {
	c := Code{ID: "f:" + f, Parent: parent, Element: el, Kind: "file", Name: strings.TrimPrefix(f, root), Path: f, Test: facts.IsTestFile(f)}
	if fa := byPath[f].Facts; fa != nil {
		c.Lang, c.Gen = fa.Lang, fa.Generated
		for _, s := range fa.Symbols {
			c.Symbols = append(c.Symbols, CodeSymbol{Kind: s.Kind, Name: s.Name, Line: s.Line, Role: Role(s, fa, c.Test)})
		}
		slices.SortStableFunc(c.Symbols, func(a, b CodeSymbol) int { return a.Line - b.Line })
		if len(c.Symbols) > maxSymbols {
			c.Symbols = c.Symbols[:maxSymbols]
		}
	}
	v.Code = append(v.Code, c)
	v.addSymbols(el, f, byPath[f].Facts, c.Test)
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
func derive(snap *facts.Snapshot, owners map[string]model.Owner, byPath map[string]*facts.File, inDir map[string][]string) ([]Derived, []CodeLink) {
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
	// Each resolver returns the element and the files an import lands in (for Go, every file of the package).
	resolveGo := func(imp string) (string, []string) {
		for mod, dir := range goPkgs {
			if imp == mod || strings.HasPrefix(imp, mod+"/") {
				d := path.Clean(path.Join(dir, strings.TrimPrefix(imp, mod)))
				return dirOwner[d], inDir[d]
			}
		}
		return "", nil
	}
	resolveRel := func(from, imp string, exts []string) (string, []string) {
		base := path.Join(path.Dir(from), imp)
		for _, e := range exts {
			if p := base + e; byPath[p] != nil && owners[p].Element != "" {
				return owners[p].Element, []string{"f:" + p}
			}
		}
		return "", nil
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
			var to string
			var nodes []string
			switch f.Facts.Lang {
			case "go":
				to, nodes = resolveGo(imp)
			case "javascript", "typescript":
				if strings.HasPrefix(imp, ".") {
					to, nodes = resolveRel(f.Path, imp, []string{"", ".js", ".ts", ".tsx", ".jsx", ".mjs", "/index.js", "/index.ts"})
				}
			case "python":
				if !strings.HasPrefix(imp, ".") {
					p := strings.ReplaceAll(imp, ".", "/")
					to, nodes = resolveRel(f.Path, p, []string{".py", "/__init__.py"})
				}
			}
			add(from, to, "import", imp, Evidence{Path: f.Path, Fact: "import:" + imp})
			for _, n := range nodes {
				link(self, n, "import", imp)
			}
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
