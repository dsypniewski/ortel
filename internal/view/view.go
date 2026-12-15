// Package view builds the data the viewer reads (the query layer of design section 7, in its first form): the
// map, plus what the facts say about each element (files, languages, units, wiring), the code inside each element
// and the links between that code, from the indexes and from facts. It is deterministic: the same map and facts give the same bytes.
package view

import (
	"cmp"
	"maps"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/dsypniewski/ortel/internal/describe"
	"github.com/dsypniewski/ortel/internal/facts"
	"github.com/dsypniewski/ortel/internal/index"
	"github.com/dsypniewski/ortel/internal/model"
)

// FormatVersion is the version of the view data (schemas/view.schema.json).
const FormatVersion = 3

// View is everything the viewer shows for one project.
type View struct {
	Format    int            `json:"format"`
	Project   Project        `json:"project"`
	Repo      Repo           `json:"repo"`
	Analysis  model.Analysis `json:"analysis"`
	Elements  []Element      `json:"elements"`
	Relations []Relation     `json:"relations"`
	Files     []File         `json:"files"`
	Code      []Code         `json:"code"`      // the code level: folders and files inside each element
	CodeLinks []CodeLink     `json:"codeLinks"` // calls, gRPC calls, imports and the class hierarchy between code nodes

	Index *IndexStatus `json:"index,omitempty"` // how the calls were found; absent when the commit has no index

	symIDs  []symRef            // declaration nodes in the order they were added, for indexLinks
	serving map[string][]string // gRPC service -> the declarations serving it
	homes   map[string]string   // "<proto path>#<service>" -> the element that exposes it, for the copy shown there
	routes  []route             // HTTP route cards, in the elements exposing them
	parent  func(string) string // an element's parent
	msgs    protoMessages       // the messages .proto files define
	libs    map[string][]string // declaration node -> every name of the libraries it uses (index.Use.Names)
}

// Code is a folder or file inside an element: the level below the map, worked out from the files it owns. Folder
// chains with nothing else in them are folded into one node ("src/main/java/"). An element that also has map
// children gets one "Code" folder holding its own files, so the map level stays uncluttered.
type Code struct {
	ID      string       `json:"id"`     // "o:<element>" (its other files), "f:<path>" or "s:<path>#<name>"
	Parent  string       `json:"parent"` // an element id or another code id
	Element string       `json:"element"`
	Kind    string       `json:"kind"` // folder, file, symbol
	Name    string       `json:"name"`
	Path    string       `json:"path"`            // the folder (with a trailing slash) or file; a gRPC service's .proto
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
	Text    string       `json:"text,omitempty"`    // what a file or declaration does, written by an agent
	Libs    []string     `json:"libs,omitempty"`    // libraries from outside the repository a declaration uses
	RPC     *RPC         `json:"rpc,omitempty"`     // a gRPC rpc's request and response
	// TestedBy are the tests that call a declaration of non-test code, directly or through other test code
	// (see testedBy).
	TestedBy []string `json:"testedBy,omitempty"`
	Trace    *Trace   `json:"trace,omitempty"` // for an HTTP route or rpc: where a request to it goes (see traces)
}

// Trace is where a request to an HTTP route or rpc goes: the code links followed from it and the relations to
// what the code reached reads, writes, calls or messages.
type Trace struct {
	Links     []int    `json:"links"`     // indexes into codeLinks
	Relations []int    `json:"relations"` // indexes into relations
	Nodes     []string `json:"nodes"`     // the declarations reached, the route or rpc first
}

// RPC is what a gRPC rpc takes and returns.
type RPC struct {
	Request  Message `json:"request"`
	Response Message `json:"response"`
}

// Message is an rpc's request or response: the message type as the .proto names it, whether a stream of them
// is sent, and its fields when the definition is found.
type Message struct {
	Type   string   `json:"type"`
	Stream bool     `json:"stream,omitempty"`
	Fields []string `json:"fields"` // "<type> <name> = <number>", in source order
	Found  bool     `json:"found"`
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

// CodeLink is a link between two code nodes, at the lowest level its source knows. The indexes give calls, gRPC
// calls and the class hierarchy between declarations. Facts give what the indexes don't already show: a gRPC
// client (from the declaration that creates it) to the code serving the service, and an import from a file to
// the files it brings in.
type CodeLink struct {
	From   string   `json:"from"`
	To     string   `json:"to"`
	Kind   string   `json:"kind"` // call, rpc, handles, extends, implements (index); grpc, http, import, config, build, image (facts)
	Labels []string `json:"labels"`
	Via    string   `json:"via,omitempty"` // "interface": a call to an interface method, drawn to an implementation
	By     string   `json:"by"`            // index or facts
}

// Relation is a map relation, with where its evidence places it inside each end and the code links it stands for.
type Relation struct {
	model.Relation
	// FromCode and ToCode are the code nodes inside each end that its evidence points at, as low as the evidence
	// allows: the declarations its cited lines fall in, the declarations that use a library its evidence says is
	// imported (from the indexes), or else the cited file.
	FromCode []string `json:"fromCode,omitempty"`
	ToCode   []string `json:"toCode,omitempty"`
	// Links are the code links (indexes into codeLinks) that go from inside the from element to inside the to
	// element. Each link belongs to at most one relation, the one with the most specific ends.
	Links []int `json:"links,omitempty"`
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
	Text       string         `json:"text,omitempty"`   // what it does and is responsible for, written by an agent
}

// Unit is a build or deploy unit owned by an element.
type Unit struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	Path string `json:"path"`
}

// File is one file and the element that owns it.
type File struct {
	Path  string `json:"path"`
	Owner string `json:"owner,omitempty"`
	Lang  string `json:"lang,omitempty"`
}

// Build makes the view of a map. snap must be the facts of the map's commit, calls what its indexes say (nil
// when the commit hasn't been indexed) and desc what agents wrote about its parts (nil when nothing yet). A
// file's description is used only when it was written from the file as it is at the commit.
func Build(m *model.Map, snap *facts.Snapshot, project Project, repoURL string, calls *index.Graph, desc *describe.Store) *View {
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
	v.parent = parent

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

	for _, r := range m.Relations {
		v.Relations = append(v.Relations, Relation{Relation: r})
	}

	v.homes = grpcHomes(m, parent, owners, byPath)
	v.msgs = messagesOf(byPath)
	inDir := v.buildCode(m, paths, owners, byPath)
	v.addRoutes(m, parent, owners, byPath)
	if calls != nil {
		v.CodeLinks = v.indexLinks(calls)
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
	v.serving = v.servingNodes()
	factLinks := v.factLinks(snap, owners, byPath, inDir)
	factLinks = append(factLinks, v.buildLinks(byPath)...)
	v.CodeLinks = append(v.CodeLinks, notShown(factLinks, v.CodeLinks)...)
	slices.SortFunc(v.CodeLinks, func(a, b CodeLink) int {
		return strings.Compare(a.From+"\x00"+a.To+"\x00"+a.Kind, b.From+"\x00"+b.To+"\x00"+b.Kind)
	})
	v.testedBy()
	v.relationLinks(m, parent)
	v.relationEnds(owners, parent, byPath)
	v.configLinks(owners, byPath)
	v.traces()
	v.addTexts(desc, byPath)
	return v
}

// relationEnds works out, for each relation, the code nodes inside each end that its evidence points at.
func (v *View) relationEnds(owners map[string]model.Owner, parent func(string) string, byPath map[string]*facts.File) {
	byFile := map[string][]symRef{}
	for _, r := range v.symIDs {
		byFile[fileOf(r.id)] = append(byFile[fileOf(r.id)], r)
	}
	within := func(el, anc string) bool {
		for ; el != ""; el = parent(el) {
			if el == anc {
				return true
			}
		}
		return false
	}
	isFile := map[string]bool{}
	elOf := map[string]string{}
	for _, c := range v.Code {
		if c.Kind == "file" {
			isFile[c.Path] = true
		}
		elOf[c.ID] = c.Element
	}
	for i := range v.Relations {
		r := &v.Relations[i]
		for _, end := range []struct {
			el  string
			out *[]string
		}{{r.From, &r.FromCode}, {r.To, &r.ToCode}} {
			found := map[string][]string{} // cited file -> nodes in it
			var files []string
			for _, ev := range r.Evidence {
				o := owners[ev.Path].Element
				if o == "" || !isFile[ev.Path] || !within(o, end.el) {
					continue
				}
				if _, ok := found[ev.Path]; !ok {
					files = append(files, ev.Path)
					found[ev.Path] = nil
				}
				found[ev.Path] = append(found[ev.Path], inLines(byFile[ev.Path], ev.Lines)...)
				kind, value, _ := strings.Cut(ev.Fact, ":")
				if len(found[ev.Path]) == 0 {
					// A fact that names a declaration (a Terraform resource, a CI job, a gRPC service).
					for _, s := range byFile[ev.Path] {
						if s.sym.Kind == kind && s.sym.Name == value {
							found[ev.Path] = append(found[ev.Path], s.id)
						}
					}
				}
				if kind == "grpc-serves" {
					// What serves the service: the type whose methods serve its rpcs, or the handlers bound to them.
					for _, n := range v.serving[value] {
						if within(elOf[n], end.el) {
							found[ev.Path] = append(found[ev.Path], n)
						}
					}
				}
				if fa := byPath[ev.Path].Facts; fa != nil && kind != "import" && len(found[ev.Path]) == 0 {
					// The declarations holding the lines the facts place the cited fact on.
					for _, l := range fa.RefLines(kind, value) {
						if n := enclosing(byFile[ev.Path], l); n != "" {
							found[ev.Path] = append(found[ev.Path], n)
						}
					}
				}
				if lib, ok := strings.CutPrefix(ev.Fact, "import:"); ok {
					for _, s := range byFile[ev.Path] {
						if usesLib(v.libs[s.id], lib) {
							found[ev.Path] = append(found[ev.Path], s.id)
						}
					}
				}
			}
			var nodes []string
			for _, f := range files {
				// A file's declarations can be shown elsewhere (a gRPC service, in the element exposing it).
				found[f] = slices.DeleteFunc(found[f], func(n string) bool { return !within(elOf[n], end.el) })
				if len(found[f]) == 0 {
					nodes = append(nodes, "f:"+f)
				}
				for _, n := range found[f] {
					if !slices.Contains(nodes, n) {
						nodes = append(nodes, n)
					}
				}
			}
			if len(nodes) == 0 {
				// An end the evidence cites nothing in, such as the API a service exposes: the card of the HTTP
				// route or gRPC service a cited fact names, when it sits inside that end.
				for _, ev := range r.Evidence {
					kind, value, _ := strings.Cut(ev.Fact, ":")
					if kind == "http-route" {
						for _, rt := range v.routes {
							if rt.path == value && within(rt.el, end.el) && !slices.Contains(nodes, rt.id) {
								nodes = append(nodes, rt.id)
							}
						}
					}
					if kind != "grpc-serves" && kind != "grpc-calls" {
						continue
					}
					for _, s := range v.symIDs {
						if s.sym.Kind == "proto-service" && s.sym.Name == value && within(elOf[s.id], end.el) && !slices.Contains(nodes, s.id) {
							nodes = append(nodes, s.id)
						}
					}
				}
			}
			if len(nodes) == 0 && strings.HasPrefix(strings.ToLower(r.Protocol), "http") {
				// Over HTTP to an element with a single route: that route.
				var in []string
				for _, rt := range v.routes {
					if within(rt.el, end.el) {
						in = append(in, rt.id)
					}
				}
				if len(in) == 1 {
					nodes = in
				}
			}
			sort.Strings(nodes)
			*end.out = nodes
		}
	}
}

// configLinks joins each environment variable a deployment's object sets to the code reading it in the element
// that object deploys (config links, labelled with the variable), and puts them on that deploys relation.
func (v *View) configLinks(owners map[string]model.Owner, byPath map[string]*facts.File) {
	byID := map[string]symRef{}
	byFile := map[string][]symRef{}
	for _, r := range v.symIDs {
		byID[r.id] = r
		byFile[fileOf(r.id)] = append(byFile[fileOf(r.id)], r)
	}
	paths := slices.Sorted(maps.Keys(byPath))
	for i := range v.Relations {
		r := &v.Relations[i]
		if r.Kind != "deploys" {
			continue
		}
		links := map[string]*CodeLink{}
		for _, n := range r.FromCode {
			obj, ok := byID[n]
			if !ok || obj.sym.Kind != "k8s-object" && obj.sym.Kind != "k8s-patch" {
				continue
			}
			fa := byPath[fileOf(n)].Facts
			for _, ref := range fa.Refs {
				name, _, _ := strings.Cut(ref.Value, "=")
				if ref.Kind != "env-set" || !slices.ContainsFunc(ref.Lines, func(l int) bool { return l >= obj.sym.Line && l <= max(obj.sym.End, obj.sym.Line) }) {
					continue
				}
				for _, p := range paths {
					ra := byPath[p].Facts
					if ra == nil || ra.Generated || facts.IsTestFile(p) || !v.within(owners[p].Element, r.To) {
						continue
					}
					for _, l := range ra.RefLines("env-read", name) {
						to := cmp.Or(enclosing(byFile[p], l), "f:"+p)
						k := n + "\x00" + to
						if links[k] == nil {
							links[k] = &CodeLink{From: n, To: to, Kind: "config", By: "facts"}
						}
						if !slices.Contains(links[k].Labels, name) {
							links[k].Labels = append(links[k].Labels, name)
						}
					}
				}
			}
		}
		for _, k := range slices.Sorted(maps.Keys(links)) {
			l := links[k]
			sort.Strings(l.Labels)
			r.Links = append(r.Links, len(v.CodeLinks))
			v.CodeLinks = append(v.CodeLinks, *l)
		}
	}
}

// within reports whether element el is anc or inside it.
func (v *View) within(el, anc string) bool {
	for ; el != ""; el = v.parent(el) {
		if el == anc {
			return true
		}
	}
	return false
}

// inLines returns the declarations a line range ("12" or "12-40") points at: the innermost one holding the whole
// range, or else every outermost one the range overlaps; failing those, the top-level code that holds it.
func inLines(syms []symRef, lines string) []string {
	var code, top []symRef
	for _, r := range syms {
		if r.sym.Kind == "module" {
			top = append(top, r)
		} else {
			code = append(code, r)
		}
	}
	if out := inLinesOf(code, lines); out != nil {
		return out
	}
	return inLinesOf(top, lines) // code that runs when the file loads
}

func inLinesOf(syms []symRef, lines string) []string {
	if lines == "" {
		return nil
	}
	a, b, _ := strings.Cut(lines, "-")
	from, err := strconv.Atoi(a)
	if err != nil {
		return nil
	}
	to := from
	if b != "" {
		if to, err = strconv.Atoi(b); err != nil {
			return nil
		}
	}
	end := func(s facts.Symbol) int { return max(s.End, s.Line) }
	var holder *symRef
	var over []symRef
	for i, r := range syms {
		if r.sym.Line <= from && end(r.sym) >= to && (holder == nil || r.sym.Line > holder.sym.Line) {
			holder = &syms[i]
		}
		if r.sym.Line <= to && end(r.sym) >= from {
			over = append(over, r)
		}
	}
	if holder != nil {
		return []string{holder.id}
	}
	var out []string
	for _, r := range over {
		nested := false
		for _, o := range over {
			if o.id != r.id && o.sym.Line <= r.sym.Line && end(o.sym) >= end(r.sym) && (o.sym.Line < r.sym.Line || end(o.sym) > end(r.sym)) {
				nested = true
			}
		}
		if !nested {
			out = append(out, r.id)
		}
	}
	return out
}

// usesLib reports whether one of a declaration's library names is what an import names: the same, inside it
// (a package below the imported one) or holding it (an import of part of a package).
func usesLib(names []string, imp string) bool {
	for _, n := range names {
		if n == imp || strings.HasPrefix(n, imp+".") || strings.HasPrefix(n, imp+"/") || strings.HasPrefix(imp, n+"/") {
			return true
		}
	}
	return false
}

// addTexts puts the agents' descriptions on the elements, files and declarations they describe.
func (v *View) addTexts(desc *describe.Store, byPath map[string]*facts.File) {
	if desc == nil {
		return
	}
	for i := range v.Elements {
		v.Elements[i].Text = desc.Elements[v.Elements[i].ID]
	}
	for i := range v.Code {
		c := &v.Code[i]
		t, ok := desc.Files[c.Path]
		if !ok || byPath[c.Path] == nil || t.Blob != byPath[c.Path].Blob {
			continue
		}
		switch c.Kind {
		case "file":
			c.Text = t.Text
		case "symbol":
			_, key, _ := strings.Cut(c.ID, "#")
			c.Text = t.Symbols[key]
		}
	}
}

// notShown keeps the links from facts that the index links don't already show: a gRPC client whose file makes
// no indexed gRPC call to that service, and an import whose file makes no indexed call or use of the imported file.
func notShown(facts, index []CodeLink) []CodeLink {
	seen := map[string]bool{}
	for _, l := range index {
		if l.Kind != "rpc" { // a call over the network isn't an in-process use
			seen[codeFile(l.From)+"\x00"+codeFile(l.To)] = true
		}
		if l.Kind == "rpc" && len(l.Labels) > 0 {
			svc, _, _ := strings.Cut(l.Labels[0], ".")
			seen[codeFile(l.From)+"\x00rpc\x00"+svc] = true
		}
	}
	var out []CodeLink
	for _, l := range facts {
		if l.Kind == "grpc" && len(l.Labels) > 0 && seen[codeFile(l.From)+"\x00rpc\x00"+l.Labels[0]] {
			continue
		}
		if l.Kind == "import" && seen[codeFile(l.From)+"\x00"+codeFile(l.To)] {
			continue
		}
		out = append(out, l)
	}
	return out
}

// servingNodes finds, for each gRPC service, the declarations that serve it, from the index's rpc links: the type
// whose methods serve its rpcs, or the function itself when it isn't a method (a Node handler).
func (v *View) servingNodes() map[string][]string {
	byID := map[string]*Code{}
	for i := range v.Code {
		byID[v.Code[i].ID] = &v.Code[i]
	}
	out := map[string][]string{}
	for _, l := range v.CodeLinks {
		if l.Kind != "rpc" && l.Kind != "handles" || len(l.Labels) == 0 || byID[l.To] == nil || byID[l.To].Decl == "proto-rpc" {
			continue
		}
		svc, _, _ := strings.Cut(l.Labels[0], ".")
		n := l.To
		if p := byID[byID[n].Parent]; p != nil && p.Kind == "symbol" && (p.Decl == "type" || p.Decl == "class") {
			n = p.ID
		}
		if !slices.Contains(out[svc], n) {
			out[svc] = append(out[svc], n)
		}
	}
	for _, ns := range out {
		sort.Strings(ns)
	}
	return out
}

// codeFile is the file a file or declaration node is in.
func codeFile(id string) string {
	if f, ok := strings.CutPrefix(id, "f:"); ok {
		return f
	}
	return fileOf(id)
}

// relationTakes reports whether code links can stand behind a relation of a kind: every kind but deployment.
func relationTakes(kind string) bool { return kind != "deploys" && kind != "runs_on" }

// relationLinks gives each relation the code links that go from inside its from element to inside its to
// element, so the viewer draws one arrow for both. A link inside both ends (a relation between an element and
// one of its own descendants) belongs to neither.
func (v *View) relationLinks(m *model.Map, parent func(string) string) {
	elOf := map[string]string{}
	for _, c := range v.Code {
		elOf[c.ID] = c.Element
	}
	within := func(el, anc string) bool {
		for ; el != ""; el = parent(el) {
			if el == anc {
				return true
			}
		}
		return false
	}
	depth := func(el string) int {
		d := 0
		for ; el != ""; el = parent(el) {
			d++
		}
		return d
	}
	for i, l := range v.CodeLinks {
		if l.Kind == "extends" || l.Kind == "implements" {
			continue
		}
		fe, te := elOf[l.From], elOf[l.To]
		if fe == "" || te == "" {
			continue
		}
		best, bestDepth := -1, 0
		if l.Kind == "handles" {
			// An rpc handled by a method of the service exposing it: the exposes relation stands for it, drawn
			// from the rpc to the method.
			for j, r := range m.Relations {
				if r.Kind == "exposes" && within(fe, r.To) && within(te, r.From) && !within(te, r.To) {
					if d := depth(r.From) + depth(r.To); d > bestDepth {
						best, bestDepth = j, d
					}
				}
			}
			if best >= 0 {
				v.Relations[best].Links = append(v.Relations[best].Links, i)
			}
			continue
		}
		for j, r := range m.Relations {
			if !relationTakes(r.Kind) || within(r.From, r.To) || within(r.To, r.From) {
				continue
			}
			if within(fe, r.From) && within(te, r.To) && !within(fe, r.To) && !within(te, r.From) {
				if d := depth(r.From) + depth(r.To); d > bestDepth {
					best, bestDepth = j, d
				}
			}
		}
		if best >= 0 {
			v.Relations[best].Links = append(v.Relations[best].Links, i)
		}
	}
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

// sourceLangs are the file types that make up what an element is: program source and the files that define
// infrastructure. API definitions (.proto) are not among them: their services are shown in the element that
// exposes them (grpcHomes), and the files themselves are other files. Their files sit straight inside the element; every other file (build files,
// docs, assets, templates) goes in the element's "Other files" section.
var sourceLangs = map[string]bool{
	"go": true, "javascript": true, "typescript": true, "python": true, "java": true, "csharp": true,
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

// factLinks finds links from facts: gRPC clients matched to the files that serve the service, and imports that
// resolve to files or packages. Each starts and ends at the lowest node the facts place it in: a gRPC client at
// the declaration that creates it, a server at the type declared on the line that serves it.
func (v *View) factLinks(snap *facts.Snapshot, owners map[string]model.Owner, byPath map[string]*facts.File, inDir map[string][]string) []CodeLink {
	type lkey struct{ from, to, kind string }
	links := map[lkey]*CodeLink{}
	link := func(from, to, kind, label string) {
		if from == "" || to == "" || from == to {
			return
		}
		k := lkey{from, to, kind}
		l := links[k]
		if l == nil {
			l = &CodeLink{From: from, To: to, Kind: kind, By: "facts"}
			links[k] = l
		}
		if !slices.Contains(l.Labels, label) {
			l.Labels = append(l.Labels, label)
		}
	}
	byFile := map[string][]symRef{}
	for _, r := range v.symIDs {
		f := fileOf(r.id)
		byFile[f] = append(byFile[f], r)
	}
	// at is the innermost declaration of one of kinds around a line of a file (or on it, with exact), else the file.
	at := func(file string, line int, exact bool, kinds ...string) string {
		best, bestLine := "f:"+file, 0
		for _, r := range byFile[file] {
			end := max(r.sym.End, r.sym.Line)
			if exact {
				end = r.sym.Line
			}
			if line > 0 && slices.Contains(kinds, r.sym.Kind) && r.sym.Line <= line && line <= end && r.sym.Line > bestLine {
				best, bestLine = r.id, r.sym.Line
			}
		}
		return best
	}

	// gRPC: what serves each service (non-generated code only): its card in the element exposing it, else what the
	// index says serves it, else the type declared on a line the facts say serves it, else the file.
	servers := map[string][]string{}
	carded := map[string]bool{}
	for _, r := range v.symIDs {
		if r.sym.Kind == "proto-service" && !carded[r.sym.Name] {
			servers[r.sym.Name], carded[r.sym.Name] = []string{r.id}, true
		}
	}
	for _, f := range snap.Files {
		if f.Facts == nil || f.Facts.Generated || owners[f.Path].Element == "" {
			continue
		}
		for _, r := range f.Facts.Refs {
			if r.Kind != "grpc-serves" || carded[r.Value] {
				continue
			}
			nodes := v.serving[r.Value]
			if len(nodes) == 0 {
				for _, l := range r.Lines {
					nodes = append(nodes, at(f.Path, l, true, "type", "class"))
				}
			}
			for _, n := range nodes {
				if !slices.Contains(servers[r.Value], n) {
					servers[r.Value] = append(servers[r.Value], n)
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
	// Each resolver returns the files an import lands in (for Go, every file of the package).
	resolveGo := func(imp string) []string {
		for mod, dir := range goPkgs {
			if imp == mod || strings.HasPrefix(imp, mod+"/") {
				return inDir[path.Clean(path.Join(dir, strings.TrimPrefix(imp, mod)))]
			}
		}
		return nil
	}
	resolveRel := func(from, imp string, exts []string) []string {
		base := path.Join(path.Dir(from), imp)
		for _, e := range exts {
			if p := base + e; byPath[p] != nil && owners[p].Element != "" {
				return []string{"f:" + p}
			}
		}
		return nil
	}

	for _, f := range snap.Files {
		if f.Facts == nil || f.Facts.Generated || owners[f.Path].Element == "" {
			continue
		}
		self := "f:" + f.Path
		for _, r := range f.Facts.Refs {
			if r.Kind == "http-calls" {
				// A call to a path of an HTTP server another element exposes: to the route that takes it.
				for _, l := range r.Lines {
					from := at(f.Path, l, false, "func", "method")
					if !strings.HasPrefix(from, "s:") {
						from = cmp.Or(enclosing(byFile[f.Path], l), from)
					}
					for _, rt := range v.routes {
						if !v.within(rt.el, owners[f.Path].Element) && routeMatches(rt.key, r.Value) {
							link(from, rt.id, "http", r.Value)
						}
					}
				}
			}
			if r.Kind == "grpc-calls" {
				for _, l := range r.Lines {
					from := at(f.Path, l, false, "func", "method")
					if !strings.HasPrefix(from, "s:") {
						from = cmp.Or(enclosing(byFile[f.Path], l), from) // code that runs when the file loads
					}
					for _, s := range servers[r.Value] {
						link(from, s, "grpc", r.Value)
					}
				}
			}
		}
		for _, imp := range f.Facts.Imports {
			var nodes []string
			switch f.Facts.Lang {
			case "go":
				nodes = resolveGo(imp)
			case "javascript", "typescript":
				if strings.HasPrefix(imp, ".") {
					nodes = resolveRel(f.Path, imp, []string{"", ".js", ".ts", ".tsx", ".jsx", ".mjs", "/index.js", "/index.ts"})
				}
			case "python":
				if !strings.HasPrefix(imp, ".") {
					nodes = resolveRel(f.Path, strings.ReplaceAll(imp, ".", "/"), []string{".py", "/__init__.py"})
				}
			}
			for _, n := range nodes {
				link(self, n, "import", imp)
			}
		}
	}
	cl := make([]CodeLink, 0, len(links))
	for _, l := range links {
		sort.Strings(l.Labels)
		cl = append(cl, *l)
	}
	return cl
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

// testedBy marks each declaration of non-test code that test code calls (an index call, rpc or HTTP call), and
// the methods handling a called rpc or route, with the tests making that call: the declarations the test runner finds (Role test) that reach the caller through
// test code, or the caller itself when none do (test frameworks whose tests have no role yet).
func (v *View) testedBy() {
	idx := map[string]int{}
	for i, c := range v.Code {
		idx[c.ID] = i
	}
	isTest := func(id string) bool { i, ok := idx[id]; return ok && v.Code[i].Kind == "symbol" && v.Code[i].Test }
	callers := map[string][]string{} // test declaration -> the test declarations calling it
	direct := map[string][]string{}  // non-test declaration -> the test declarations calling it
	for _, l := range v.CodeLinks {
		if l.By != "index" || l.Kind != "call" && l.Kind != "rpc" && l.Kind != "http" || !isTest(l.From) {
			continue
		}
		if isTest(l.To) {
			callers[l.To] = append(callers[l.To], l.From)
		} else if i, ok := idx[l.To]; ok && v.Code[i].Kind == "symbol" {
			direct[l.To] = append(direct[l.To], l.From)
		}
	}
	tests := map[string][]string{} // test declaration -> the tests reaching it, worked out once
	testsOf := func(start string) []string {
		if t, ok := tests[start]; ok {
			return t
		}
		seen, queue, found := map[string]bool{start: true}, []string{start}, map[string]bool{}
		for len(queue) > 0 {
			n := queue[0]
			queue = queue[1:]
			if v.Code[idx[n]].Role == "test" {
				found[n] = true
				continue
			}
			for _, c := range callers[n] {
				if !seen[c] {
					seen[c] = true
					queue = append(queue, c)
				}
			}
		}
		if len(found) == 0 {
			found[start] = true
		}
		tests[start] = slices.Sorted(maps.Keys(found))
		return tests[start]
	}
	// A test calling an rpc or route reaches the method handling it too.
	handlers := map[string][]string{}
	for _, l := range v.CodeLinks {
		if l.Kind == "handles" {
			handlers[l.From] = append(handlers[l.From], l.To)
		}
	}
	tested := map[string]map[string]bool{}
	for to, from := range direct {
		for _, n := range append([]string{to}, handlers[to]...) {
			if j, ok := idx[n]; !ok || v.Code[j].Test {
				continue
			}
			if tested[n] == nil {
				tested[n] = map[string]bool{}
			}
			for _, f := range from {
				for _, t := range testsOf(f) {
					tested[n][t] = true
				}
			}
		}
	}
	for n, set := range tested {
		v.Code[idx[n]].TestedBy = slices.Sorted(maps.Keys(set))
	}
}

// traces follows a request from each HTTP route and rpc card: forward along calls, gRPC and HTTP calls and the
// links from routes and rpcs to their handlers, through non-test code; then to the relations without code links
// (calls, publishes, subscribes, reads, writes) that start at a reached declaration or its file.
func (v *View) traces() {
	out := map[string][]int{}
	for i, l := range v.CodeLinks {
		switch l.Kind {
		case "call", "rpc", "http", "handles":
			out[l.From] = append(out[l.From], i)
		}
	}
	idx := map[string]int{}
	for i, c := range v.Code {
		idx[c.ID] = i
	}
	for i := range v.Code {
		start := &v.Code[i]
		if start.Decl != "http-route" && start.Decl != "proto-rpc" || start.Test {
			continue
		}
		t := &Trace{Links: []int{}, Relations: []int{}, Nodes: []string{start.ID}}
		seen := map[string]bool{start.ID: true}
		for q := 0; q < len(t.Nodes); q++ {
			for _, li := range out[t.Nodes[q]] {
				to := v.CodeLinks[li].To
				if j, ok := idx[to]; !ok || v.Code[j].Test {
					continue
				}
				t.Links = append(t.Links, li)
				if !seen[to] {
					seen[to] = true
					t.Nodes = append(t.Nodes, to)
				}
			}
		}
		at := map[string]bool{}
		for _, n := range t.Nodes {
			at[n], at["f:"+v.Code[idx[n]].Path] = true, true
		}
		for ri, r := range v.Relations {
			switch r.Kind {
			case "calls", "publishes", "subscribes", "reads", "writes":
			default:
				continue
			}
			if len(r.Links) == 0 && slices.ContainsFunc(r.FromCode, func(n string) bool { return at[n] }) {
				t.Relations = append(t.Relations, ri)
			}
		}
		slices.Sort(t.Links)
		if len(t.Links) > 0 || len(t.Relations) > 0 {
			start.Trace = t
		}
	}
}
