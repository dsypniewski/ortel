package view

import (
	"cmp"
	"maps"
	"path"
	"slices"
	"strings"
	"unicode"

	"github.com/dsypniewski/ortel/internal/facts"
	"github.com/dsypniewski/ortel/internal/index"
	"github.com/dsypniewski/ortel/internal/model"
)

// The declaration level: each file's types, classes, functions and methods as code nodes (methods inside the type
// they belong to, when it is declared in the same file), and the calls between them. Calls come only from the
// compiler-based indexes `ortel index` writes (internal/index); without an index the view shows none.

// addSymbols adds the declaration nodes of one file.
func (v *View) addSymbols(el, file string, fa *facts.Facts, test bool) {
	fileID := "f:" + file
	types := map[string]string{} // type name -> node id, in this file
	for _, d := range facts.Decls(fa) {
		s := d.Symbol
		c := Code{ID: "s:" + file + "#" + d.Key, Parent: fileID, Element: el, Kind: "symbol", Name: s.Name, Path: file, Decl: s.Kind, Line: s.Line, End: s.End, Test: test, Role: Role(s, fa, test)}
		if s.Kind == "proto-service" || s.Kind == "proto-rpc" {
			// A gRPC service is shown in the element that exposes it, from one copy of its definition; its
			// rpcs sit inside it. Other services and copies stay in the file's list of what it declares.
			svc, _, _ := strings.Cut(s.Name, ".")
			home := v.homes[file+"#"+svc]
			if home == "" {
				continue
			}
			c.Element = home
			if s.Kind == "proto-service" {
				c.Parent = home
			} else {
				c.RPC = v.msgs.rpc(file, fa.Package, s.Detail)
			}
		}
		switch s.Kind {
		case "method", "proto-rpc": // inside their type or service
			if t, m, ok := strings.Cut(s.Name, "."); ok && types[t] != "" {
				c.Parent, c.Name = types[t], m
			}
		case "type", "class", "interface", "proto-service":
			if _, ok := types[s.Name]; !ok {
				types[s.Name] = c.ID
			}
		}
		v.Code = append(v.Code, c)
		v.symIDs = append(v.symIDs, symRef{c.ID, s})
	}
}

// Role is what is special about a declaration, by its language's rules, or "":
//   - entry: where the program starts (Go's main in package main, main in a Python file that runs as a script,
//     and Python's if __name__ == "__main__": block, Java's main and C#'s Main in a file with an entry point);
//   - init: runs when its package loads (Go's init);
//   - constructor: builds an instance (Python's __init__, Java and C# constructors, JavaScript's constructor);
//   - test: a test the language's test runner finds (Go's TestX, BenchmarkX, FuzzX and ExampleX, and Python's
//     test_x, in test files; C# and Java methods with a test attribute or annotation; JavaScript's it and test
//     cases).
func Role(s facts.Symbol, fa *facts.Facts, test bool) string {
	if s.Kind == "module" && s.Name == "__main__" {
		return "entry" // Python's if __name__ == "__main__": block
	}
	if (s.Kind == "method" || s.Kind == "func") && s.Detail == "test" {
		return "test" // [Fact], @Test, it("…"): marked as a test where it is declared
	}
	if s.Kind == "method" && s.Detail == "constructor" {
		return "constructor" // Java and C# constructors, JavaScript's constructor()
	}
	if s.Kind != "func" && s.Kind != "method" {
		return ""
	}
	name := s.Name
	if i := strings.LastIndex(name, "."); i >= 0 {
		name = name[i+1:]
	}
	switch fa.Lang {
	case "go":
		switch {
		case s.Kind == "func" && name == "main" && fa.Package == "main":
			return "entry"
		case s.Kind == "func" && name == "init":
			return "init"
		case s.Kind == "func" && test && goTest(name):
			return "test"
		}
	case "python":
		switch {
		case s.Kind == "func" && name == "main" && fa.Main:
			return "entry"
		case s.Kind == "method" && name == "__init__":
			return "constructor"
		case test && strings.HasPrefix(name, "test"):
			return "test"
		}
	case "java":
		if s.Kind == "method" && name == "main" && fa.Main {
			return "entry"
		}
	case "csharp":
		if s.Kind == "method" && name == "Main" {
			return "entry"
		}
	}
	return ""
}

// goTest reports whether a function name is one go test runs: Test, Benchmark, Fuzz or Example, then nothing
// or a name that doesn't start with a lower-case letter.
func goTest(name string) bool {
	for _, p := range []string{"Test", "Benchmark", "Fuzz", "Example"} {
		if rest, ok := strings.CutPrefix(name, p); ok {
			return rest == "" || !unicode.IsLower(rune(rest[0]))
		}
	}
	return false
}

// symRef ties a declaration node to the symbol it came from.
type symRef struct {
	id  string
	sym facts.Symbol
}

// indexLinks turns the calls the indexes found into links between declaration nodes. A call lands on the
// function or method node declared on the callee's line, or up to three lines above it (where attributes and
// annotations come first); calls between declarations Ortel doesn't show are left out.
func (v *View) indexLinks(g *index.Graph) []CodeLink {
	byFile := map[string][]symRef{}
	for _, r := range v.symIDs {
		f := fileOf(r.id)
		byFile[f] = append(byFile[f], r)
	}
	// nodeOf finds the declaration node of one of kinds for a location.
	nodeOf := func(l index.Loc, kinds ...string) string {
		best, bestLine := "", 0
		for _, r := range byFile[l.File] {
			if slices.Contains(kinds, r.sym.Kind) && r.sym.Line <= l.Line && r.sym.Line >= l.Line-3 && r.sym.Line > bestLine {
				best, bestLine = r.id, r.sym.Line
			}
		}
		return best
	}
	node := func(l index.Loc) string { return nodeOf(l, "func", "method") }
	// The rpc cards of the gRPC services shown in the elements exposing them, by "Service.Method".
	rpcCards := map[string]string{}
	for _, r := range v.symIDs {
		if r.sym.Kind == "proto-rpc" && rpcCards[r.sym.Name] == "" {
			rpcCards[r.sym.Name] = r.id
		}
	}
	links := map[string]*CodeLink{}
	add := func(from, to, kind, label, via string) {
		k := from + "\x00" + to + "\x00" + kind
		if c, ok := links[k]; ok {
			if via == "" {
				c.Via = "" // called directly as well
			}
			return
		}
		links[k] = &CodeLink{From: from, To: to, Kind: kind, Labels: []string{label}, Via: via, By: "index"}
	}
	// testAt finds the test case a loose call is made in (a JavaScript it(…) callback), innermost first.
	testAt := func(l index.Loc) string {
		best, bestLine := "", 0
		for _, r := range byFile[l.File] {
			if r.sym.Detail == "test" && r.sym.Line <= l.Line && l.Line <= max(r.sym.End, r.sym.Line) && r.sym.Line > bestLine {
				best, bestLine = r.id, r.sym.Line
			}
		}
		return best
	}
	for _, l := range g.Links {
		from, to := node(l.From), node(l.To)
		if l.Loose {
			from = testAt(l.From)
		}
		if from == "" || to == "" || from == to {
			continue
		}
		if card := rpcCards[l.Label]; l.Kind == "rpc" && card != "" {
			// A call over gRPC goes to the rpc in the service's contract, and the rpc to the method handling it.
			add(from, card, "rpc", l.Label, l.Via)
			add(card, to, "handles", l.Label, "")
			continue
		}
		add(from, to, l.Kind, l.Label, l.Via)
	}
	// Each HTTP route card to the function handling it.
	cards := map[string]string{}
	for _, rt := range v.routes {
		cards[rt.file+"#"+rt.key] = rt.id
	}
	for _, r := range g.Routes {
		// A handler Ortel doesn't show on its own (a function nested in another) is in the declaration holding it.
		if card, to := cards[r.At.File+"#"+r.Key], cmp.Or(node(r.Handler), enclosing(byFile[r.Handler.File], r.Handler.Line)); card != "" && to != "" {
			add(card, to, "handles", r.Key, "")
		}
	}
	// The class hierarchy: an extends or implements link where both types are nodes, and every supertype's name
	// on the subtype, so the ones declared elsewhere (libraries, generated code) can be listed.
	types := []string{"type", "class", "interface"}
	supers := map[string]map[string]bool{}
	decl := map[string]string{}
	for _, r := range v.symIDs {
		decl[r.id] = r.sym.Kind
	}
	for _, sp := range g.Supers {
		from := nodeOf(sp.From, types...)
		if from == "" || sp.Label == "" {
			continue
		}
		if supers[from] == nil {
			supers[from] = map[string]bool{}
		}
		supers[from][sp.Label] = true
		if sp.To == nil {
			continue
		}
		to := nodeOf(*sp.To, types...)
		if to == "" || to == from {
			continue
		}
		kind := "extends"
		if decl[to] == "interface" && decl[from] != "interface" {
			kind = "implements"
		}
		links[from+"\x00"+to+"\x00"+kind] = &CodeLink{From: from, To: to, Kind: kind, Labels: []string{sp.Label}, By: "index"}
	}
	// Libraries each declaration uses, from outside the repository.
	v.libs = map[string][]string{}
	shown := map[string]map[string]bool{}
	for _, u := range g.Uses {
		at := ""
		if !u.Top {
			at = cmp.Or(node(u.At), nodeOf(u.At, types...))
		}
		if at == "" {
			// A nested function Ortel doesn't show on its own, or code that runs when the file loads (not its
			// leading imports, which no node holds).
			at = enclosing(byFile[u.At.File], u.At.Line)
		}
		if at == "" {
			continue
		}
		v.libs[at] = append(v.libs[at], u.Names...)
		if shown[at] == nil {
			shown[at] = map[string]bool{}
		}
		shown[at][u.Lib] = true
	}
	for i := range v.Code {
		if ss := supers[v.Code[i].ID]; ss != nil {
			v.Code[i].Supers = keys(ss)
		}
		if ls := shown[v.Code[i].ID]; ls != nil {
			v.Code[i].Libs = keys(ls)
		}
	}

	out := make([]CodeLink, 0, len(links))
	for _, l := range links {
		out = append(out, *l)
	}
	return out
}

// enclosing is the innermost declaration whose lines hold a line, else the top-level code that holds it, else "".
func enclosing(syms []symRef, line int) string {
	best, bestLine, top := "", 0, ""
	for _, r := range syms {
		if r.sym.Line > line || line > max(r.sym.End, r.sym.Line) {
			continue
		}
		if r.sym.Kind == "module" {
			if top == "" || r.sym.Name == "__main__" {
				top = r.id // the __main__ block sits inside the top-level code's lines
			}
		} else if r.sym.Line > bestLine {
			best, bestLine = r.id, r.sym.Line
		}
	}
	return cmp.Or(best, top)
}

// fileOf is the file a declaration node is in.
func fileOf(id string) string {
	return strings.SplitN(strings.TrimPrefix(id, "s:"), "#", 2)[0]
}

// grpcHomes places each gRPC service the map says an element exposes (an exposes relation whose evidence cites
// grpc-serves:X) in that element, from one definition of it: the .proto file owned by the element or its nearest
// ancestor, the first by path when several are. It returns "<proto path>#<service>" -> element.
func grpcHomes(m *model.Map, parent func(string) string, owners map[string]model.Owner, byPath map[string]*facts.File) map[string]string {
	defs := map[string][]string{} // service -> the .proto files that declare it, by path
	for p, f := range byPath {
		if f.Facts == nil || f.Facts.Lang != "proto" {
			continue
		}
		for _, s := range f.Facts.Symbols {
			if s.Kind == "proto-service" && s.Line > 0 {
				defs[s.Name] = append(defs[s.Name], p)
			}
		}
	}
	homes := map[string]string{}
	for _, r := range m.Relations {
		if r.Kind != "exposes" {
			continue
		}
		for _, ev := range r.Evidence {
			svc, ok := strings.CutPrefix(ev.Fact, "grpc-serves:")
			if !ok || len(defs[svc]) == 0 {
				continue
			}
			files := slices.Sorted(slices.Values(defs[svc]))
			best, bestDepth := files[0], -1
			for _, p := range files {
				depth := 0
				for el := r.To; el != ""; el = parent(el) {
					if owners[p].Element == el {
						if bestDepth < 0 || depth < bestDepth {
							best, bestDepth = p, depth
						}
						break
					}
					depth++
				}
			}
			if k := best + "#" + svc; homes[k] == "" || r.To < homes[k] {
				homes[k] = r.To
			}
		}
	}
	return homes
}

// route is an HTTP route card: a route the code registers, shown in the element that exposes it.
type route struct {
	id, el    string
	file, key string // key: methods and path, "GET,HEAD /cart", or the path alone
	path      string
}

// addRoutes adds a card for each HTTP route an element registers to the interface it exposes over HTTP (an
// exposes relation whose protocol is HTTP), named by its methods and path.
func (v *View) addRoutes(m *model.Map, parent func(string) string, owners map[string]model.Owner, byPath map[string]*facts.File) {
	within := func(el, anc string) bool {
		for ; el != ""; el = parent(el) {
			if el == anc {
				return true
			}
		}
		return false
	}
	paths := slices.Sorted(maps.Keys(byPath))
	seen := map[string]bool{}
	for _, r := range m.Relations {
		if r.Kind != "exposes" || !strings.HasPrefix(strings.ToLower(r.Protocol), "http") {
			continue
		}
		for _, p := range paths {
			fa := byPath[p].Facts
			if fa == nil || fa.Generated || !within(owners[p].Element, r.From) || facts.IsTestFile(p) {
				continue
			}
			keys := map[string]int{}
			for _, ref := range fa.Refs {
				if key, _, ok := strings.Cut(ref.Value, "="); ref.Kind == "http-handler" && ok && len(ref.Lines) > 0 {
					keys[key] = ref.Lines[0]
				}
			}
			if len(keys) == 0 { // languages that don't record handlers: the paths alone
				for _, ref := range fa.Refs {
					if ref.Kind == "http-route" && len(ref.Lines) > 0 {
						keys[ref.Value] = ref.Lines[0]
					}
				}
			}
			for _, key := range slices.Sorted(maps.Keys(keys)) {
				id := "s:" + p + "#" + key
				if seen[id] {
					continue
				}
				seen[id] = true
				path := key
				if _, after, ok := strings.Cut(key, " "); ok {
					path = after
				}
				v.Code = append(v.Code, Code{ID: id, Parent: r.To, Element: r.To, Kind: "symbol", Name: strings.ReplaceAll(key, ",", ", "), Path: p, Decl: "http-route", Line: keys[key]})
				v.routes = append(v.routes, route{id: id, el: r.To, file: p, key: key, path: path})
			}
		}
	}
}

// routeMatches reports whether an HTTP call ("GET /product/") is one a route takes ("GET,HEAD /product/{id}"):
// the same method (when the route names methods) and the same path, where a {variable} takes any one segment and
// a call path ending in "/" (a prefix the code adds to) takes one segment more.
func routeMatches(route, call string) bool {
	split := func(k string) ([]string, string) {
		if m, p, ok := strings.Cut(k, " "); ok {
			return strings.Split(m, ","), p
		}
		return nil, k
	}
	rm, rp := split(route)
	cm, cp := split(call)
	if len(rm) > 0 && len(cm) > 0 && !slices.Contains(rm, cm[0]) {
		return false
	}
	rs := strings.Split(strings.Trim(rp, "/"), "/")
	cs := strings.Split(strings.Trim(cp, "/"), "/")
	if strings.HasSuffix(cp, "/") && cp != "/" {
		cs = append(cs, "*")
	}
	if len(rs) != len(cs) {
		return false
	}
	for i := range rs {
		variable := strings.HasPrefix(rs[i], "{") && strings.HasSuffix(rs[i], "}")
		switch {
		case variable && cs[i] != "":
		case cs[i] == "*" || rs[i] != cs[i]:
			return false
		}
	}
	return true
}

// protoMessages holds the fields of the messages .proto files define, by "<file>#<name>" and by
// "<package>.<name>" (the first file by path, when several define one).
type protoMessages map[string][]string

func messagesOf(byPath map[string]*facts.File) protoMessages {
	pm := protoMessages{}
	for _, p := range slices.Sorted(maps.Keys(byPath)) {
		fa := byPath[p].Facts
		if fa == nil || fa.Lang != "proto" {
			continue
		}
		for _, s := range fa.Symbols {
			if s.Kind != "proto-message" {
				continue
			}
			fields := []string{}
			if s.Detail != "" {
				fields = strings.Split(s.Detail, "; ")
			}
			pm[p+"#"+s.Name] = fields
			full := s.Name
			if fa.Package != "" {
				full = fa.Package + "." + s.Name
			}
			if _, ok := pm[full]; !ok {
				pm[full] = fields
			}
		}
	}
	return pm
}

// rpc reads an rpc's "<request> -> <response>" (each maybe "stream X") and finds each message: in the same file,
// then in its package, then by its full name.
func (pm protoMessages) rpc(file, pkg, detail string) *RPC {
	req, resp, ok := strings.Cut(detail, " -> ")
	if !ok {
		return nil
	}
	msg := func(t string) Message {
		t, stream := strings.CutPrefix(t, "stream ")
		m := Message{Type: t, Stream: stream, Fields: []string{}}
		name := strings.TrimPrefix(t, ".")
		keys := []string{file + "#" + name, file + "#" + strings.TrimPrefix(name, pkg+"."), name}
		if pkg != "" {
			keys = append(keys, pkg+"."+name)
		}
		for _, k := range keys {
			if f, ok := pm[k]; ok {
				m.Fields, m.Found = f, true
				break
			}
		}
		return m
	}
	return &RPC{Request: msg(req), Response: msg(resp)}
}

// buildLinks joins each skaffold artifact to the Dockerfile it builds from ("build") and to the Kubernetes objects
// and kustomize patches that run its image ("image"): those whose image is the artifact's image exactly, as skaffold
// itself matches them, tag aside.
func (v *View) buildLinks(byPath map[string]*facts.File) []CodeLink {
	byFile := map[string][]symRef{}
	var arts []symRef
	for _, r := range v.symIDs {
		byFile[fileOf(r.id)] = append(byFile[fileOf(r.id)], r)
		if r.sym.Kind == "build-artifact" && r.sym.Name != "" {
			arts = append(arts, r)
		}
	}
	paths := slices.Sorted(maps.Keys(byPath))
	var out []CodeLink
	for _, a := range arts {
		dir := path.Dir(fileOf(a.id))
		if df := path.Join(dir, a.sym.Detail); a.sym.Detail != "" && byPath[df] != nil {
			out = append(out, CodeLink{From: a.id, To: "f:" + df, Kind: "build", Labels: []string{path.Base(df)}, By: "facts"})
		}
		seen := map[string]bool{}
		for _, p := range paths {
			fa := byPath[p].Facts
			if fa == nil {
				continue
			}
			for _, ref := range fa.Refs {
				if ref.Kind != "image" || imageName(ref.Value) != a.sym.Name {
					continue
				}
				for _, l := range ref.Lines {
					to := enclosing(byFile[p], l)
					if to == "" || seen[to] {
						continue
					}
					if k := symKind(byFile[p], to); k != "k8s-object" && k != "k8s-patch" {
						continue
					}
					seen[to] = true
					out = append(out, CodeLink{From: a.id, To: to, Kind: "image", Labels: []string{a.sym.Name}, By: "facts"})
				}
			}
		}
	}
	return out
}

// imageName is an image reference without its tag ("adservice:v1" -> "adservice"; a registry port stays).
func imageName(ref string) string {
	if i := strings.LastIndex(ref, ":"); i > strings.LastIndex(ref, "/") {
		return ref[:i]
	}
	return ref
}

func symKind(syms []symRef, id string) string {
	for _, r := range syms {
		if r.id == id {
			return r.sym.Kind
		}
	}
	return ""
}
