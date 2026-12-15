package index

import (
	"cmp"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/scip-code/scip/bindings/go/scip"
	"google.golang.org/protobuf/proto"

	"github.com/dsypniewski/ortel/internal/facts"
)

// Loc is where a declaration is: its file and the line of its name (1-based).
type Loc struct {
	File string
	Line int
}

// Link is one declaration calling or using another.
type Link struct {
	From, To Loc
	Kind     string // call (in the same program) or rpc (a gRPC client call to the method that serves it)
	Via      string // "interface": the call is to an interface method, and To is one of its implementations
	Label    string // what is called: the callee's name, or Service.Method for rpc
	// Loose: the call is made outside every declaration the index knows (in a test framework's callback, say), on
	// From's line, which is no declaration's.
	Loose bool
}

// Route is an HTTP route registered in the code and the function the index resolves its handler to.
type Route struct {
	At      Loc    // where the route is registered (the facts' http-handler line)
	Key     string // its methods and path, "GET,HEAD /cart"
	Handler Loc    // the function handling it
}

// Super is a type a type of the repository extends or implements, as the index records it.
type Super struct {
	From  Loc  // the subtype
	To    *Loc // the supertype, when it is declared in a hand-written file of the repository
	Label string
}

// Use is a declaration's use of code from outside the repository: a library, a framework, the standard library.
type Use struct {
	At    Loc      // the declaration (a function or method, or a type for uses outside any of them)
	Top   bool     // outside every declaration, in code that runs when the file loads: At is the line of the use
	Lib   string   // the library as people name it: the import path (Go) or package (npm, NuGet, Maven, pip)
	Names []string // every name the index gives it (package, namespace), for matching what an import says
}

// Graph is what the indexes of one repository say.
type Graph struct {
	Manifest *Manifest
	Links    []Link
	Routes   []Route
	Supers   []Super
	Uses     []Use
}

// readMeta opens an index file and returns the version of the tool that wrote it.
func readMeta(file string) (string, error) {
	idx, err := readIndex(file)
	if err != nil {
		return "", err
	}
	if idx.Metadata == nil || idx.Metadata.ToolInfo == nil {
		return "", nil
	}
	return idx.Metadata.ToolInfo.Version, nil
}

func readIndex(file string) (*scip.Index, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var idx scip.Index
	if err := proto.Unmarshal(b, &idx); err != nil {
		return nil, err
	}
	return &idx, nil
}

// def is a callable declaration (function, method, constructor) found in an index.
type def struct {
	sym  string
	loc  Loc
	body scip.Range // the whole declaration, 0-based
}

// Load reads the indexes in dir and works out the calls between declarations of the snapshot's files. Only
// hand-written files of the snapshot take part: calls into generated code, dependencies or build output are
// left out, except that a gRPC client call is followed to the method that serves it.
func Load(dir string, snap *facts.Snapshot) (*Graph, error) {
	m, err := ReadManifest(dir)
	if err != nil {
		return nil, err
	}
	if m.Commit != snap.Commit {
		return nil, fmt.Errorf("the index is of commit %s, not %s; run `ortel index` again", short(m.Commit), short(snap.Commit))
	}
	known := map[string]bool{}     // hand-written files of the snapshot
	spans := map[string][][2]int{} // file -> declaration spans from the facts, 1-based, for indexers that give none
	rpcs := map[string]string{}    // service.lower(method) -> Service.Method, from the proto files
	type handler struct{ key, name string }
	handlers := map[string]map[int][]handler{} // file -> line -> the rpcs a Node server binds there (addService)
	routes := map[string]map[int][]handler{}   // file -> line -> the HTTP routes registered there, with their handler
	for _, f := range snap.Files {
		if f.Facts == nil {
			continue
		}
		for _, r := range f.Facts.Refs {
			if key, fn, ok := strings.Cut(r.Value, "="); r.Kind == "http-handler" && ok && fn != "" {
				if routes[f.Path] == nil {
					routes[f.Path] = map[int][]handler{}
				}
				for _, l := range r.Lines {
					routes[f.Path][l] = append(routes[f.Path][l], handler{key, fn})
				}
				continue
			}
			rpc, fn, ok := strings.Cut(r.Value, "=")
			if r.Kind != "grpc-handler" || !ok {
				continue
			}
			svc, meth, _ := strings.Cut(rpc, ".")
			if handlers[f.Path] == nil {
				handlers[f.Path] = map[int][]handler{}
			}
			for _, l := range r.Lines {
				handlers[f.Path][l] = append(handlers[f.Path][l], handler{svc + "." + strings.ToLower(meth), fn})
			}
		}
		for _, s := range f.Facts.Symbols {
			switch {
			case s.Kind == "proto-rpc":
				svc, meth, _ := strings.Cut(s.Name, ".")
				rpcs[svc+"."+strings.ToLower(meth)] = s.Name
			case (s.Kind == "func" || s.Kind == "method") && s.End > 0:
				spans[f.Path] = append(spans[f.Path], [2]int{s.Line, s.End})
			}
		}
		if !f.Facts.Generated {
			known[f.Path] = true
		}
	}

	defs := map[string]def{}       // symbol -> declaration
	docDefs := map[string][]def{}  // file -> its declarations
	impls := map[string][]string{} // interface method -> methods implementing it
	type ref struct {
		sym, file string
		at        scip.Range
	}
	var refs []ref
	types := map[string][]def{}  // file -> type declarations, for finding gRPC servers
	var supers [][2]string       // type -> a type it extends or implements
	var bases []ref              // references to generated gRPC server types, in hand-written files
	var outside []ref            // references in hand-written files, kept when the symbol is defined outside the repository
	defined := map[string]bool{} // symbols any indexed document defines
	own := map[string]bool{}     // packages the repository's own code is in, as the indexes name them

	for _, u := range m.Units {
		if u.Status != StatusOK {
			continue
		}
		idx, err := readIndex(filepath.Join(dir, u.Index))
		if err != nil {
			return nil, fmt.Errorf("%s: %v; run `ortel index --force`", u.Index, err)
		}
		for _, d := range idx.Documents {
			file := path.Join(u.Path, filepath.ToSlash(d.RelativePath))
			for _, o := range d.Occurrences {
				if o.SymbolRoles&int32(scip.SymbolRole_Definition) != 0 && !scip.IsLocalSymbol(o.Symbol) {
					if !defined[o.Symbol] {
						if p := pkgName(o.Symbol); p != "" {
							own[p] = true
						}
					}
					defined[o.Symbol] = true
				}
			}
			for _, si := range d.Symbols {
				defined[si.Symbol] = true
				if strings.HasSuffix(si.Symbol, "#") {
					for _, r := range si.Relationships {
						if r.IsImplementation && strings.HasSuffix(r.Symbol, "#") && r.Symbol != si.Symbol {
							supers = append(supers, [2]string{si.Symbol, r.Symbol})
						}
					}
				}
				if !callable(si.Symbol) {
					continue
				}
				for _, r := range si.Relationships {
					if r.IsImplementation && member(r.Symbol) {
						impls[r.Symbol] = append(impls[r.Symbol], si.Symbol)
					}
				}
			}
			if !known[file] {
				continue
			}
			for _, o := range d.Occurrences {
				if scip.IsLocalSymbol(o.Symbol) {
					continue
				}
				at, ok := o.SourceRange()
				if !ok {
					continue
				}
				isDef := o.SymbolRoles&int32(scip.SymbolRole_Definition) != 0
				if !isDef {
					outside = append(outside, ref{o.Symbol, file, at})
				}
				switch {
				case !isDef && strings.HasSuffix(o.Symbol, "#"):
					if serverService(o.Symbol, rpcs) != "" {
						bases = append(bases, ref{o.Symbol, file, at})
					}
				case !isDef && member(o.Symbol):
					refs = append(refs, ref{o.Symbol, file, at})
				case isDef && strings.HasSuffix(o.Symbol, "#"):
					// A type's body; without one, its first lines (where Java and Python name what it extends).
					body, ok := o.EnclosingSourceRange()
					if !ok {
						body = scip.Range{Start: at.Start, End: scip.Position{Line: at.Start.Line + 2, Character: 1 << 20}}
					}
					types[file] = append(types[file], def{sym: o.Symbol, loc: Loc{file, int(at.Start.Line) + 1}, body: body})
				case isDef && callable(o.Symbol):
					body, ok := o.EnclosingSourceRange()
					if !ok {
						body, ok = factSpan(spans[file], int(at.Start.Line))
					}
					if !ok {
						continue
					}
					dd := def{sym: o.Symbol, loc: Loc{file, int(at.Start.Line) + 1}, body: body}
					if _, dup := defs[o.Symbol]; !dup {
						defs[o.Symbol] = dd
					}
					docDefs[file] = append(docDefs[file], dd)
				}
			}
		}
	}

	// gRPC servers. A method serves an rpc when it implements the generated server's method (the index records
	// that for C# and Python), or when its type names a generated server base inside its declaration (Go embeds
	// UnimplementedXServer, Java extends XImplBase) and the method has the rpc's name: that is how those
	// languages bind a method to the base's.
	servers := map[string][]string{} // service.lower(method) -> methods serving it
	for base, ims := range impls {
		if k := grpcKey(base, serverSuffixes, rpcs); k != "" {
			servers[k] = append(servers[k], ims...)
		}
	}
	serves := map[string]map[string]bool{} // type symbol -> services
	for _, b := range bases {
		var best *def
		for i, t := range types[b.file] {
			if contains(t.body, b.at) && (best == nil || contains(best.body, t.body)) {
				best = &types[b.file][i]
			}
		}
		if best != nil {
			if serves[best.sym] == nil {
				serves[best.sym] = map[string]bool{}
			}
			serves[best.sym][serverService(b.sym, rpcs)] = true
		}
	}
	for sym := range defs {
		owner, meth := ownerOf(sym)
		for svc := range serves[owner] {
			if k := svc + "." + strings.ToLower(meth); rpcs[k] != "" && !slices.Contains(servers[k], sym) {
				servers[k] = append(servers[k], sym)
			}
		}
	}

	// Node servers bind a function to each rpc by name in server.addService(X.service, {rpc: fn}): the function is
	// what the index resolves the handler's name to on that line.
	for _, r := range refs {
		for _, h := range handlers[r.file][int(r.at.Start.Line)+1] {
			if rpcs[h.key] != "" && name(r.sym) == h.name && !slices.Contains(servers[h.key], r.sym) {
				servers[h.key] = append(servers[h.key], r.sym)
			}
		}
	}

	g := &Graph{Manifest: m}
	// HTTP routes name their handler on the line that registers them (r.HandleFunc("/cart", svc.viewCart)), or,
	// for a decorator (@app.route), define it within the next few lines: the handler is what the index resolves
	// that name to there.
	bound := map[string]bool{}
	bind := func(file string, line int, h handler, sym string) {
		if d, ok := defs[sym]; ok && name(sym) == h.name && !bound[file+"\x00"+h.key] {
			bound[file+"\x00"+h.key] = true
			g.Routes = append(g.Routes, Route{At: Loc{file, line}, Key: h.key, Handler: d.loc})
		}
	}
	for _, r := range outside {
		l := int(r.at.Start.Line) + 1
		for _, h := range routes[r.file][l] {
			bind(r.file, l, h, r.sym)
		}
	}
	for file, byLine := range routes {
		for line, hs := range byLine {
			for _, h := range hs {
				for _, d := range docDefs[file] {
					if d.loc.Line > line && d.loc.Line <= line+5 {
						bind(file, line, h, d.sym)
					}
				}
			}
		}
	}
	slices.SortFunc(g.Routes, func(a, b Route) int {
		return cmp.Or(strings.Compare(a.At.File, b.At.File), a.At.Line-b.At.Line, strings.Compare(a.Key, b.Key))
	})
	seen := map[string]bool{}
	add := func(from def, toSym, kind, via, label string) {
		to, ok := defs[toSym]
		if !ok || to.loc == from.loc {
			return
		}
		k := fmt.Sprint(from.loc, to.loc, kind, from.sym == "")
		if seen[k] {
			return
		}
		seen[k] = true
		if label == "" {
			label = name(toSym)
		}
		g.Links = append(g.Links, Link{From: from.loc, To: to.loc, Kind: kind, Via: via, Label: label, Loose: from.sym == ""})
	}
	clients := map[string]string{} // symbol -> service.lower(method) when it is a gRPC client method
	for _, r := range refs {
		// A reference belongs to the innermost declaration whose body holds it.
		var best *def
		for i, d := range docDefs[r.file] {
			if contains(d.body, r.at) && (best == nil || contains(best.body, d.body)) {
				best = &docDefs[r.file][i]
			}
		}
		if best == nil {
			// Outside every declaration: kept with its line, for the declarations only the facts know (a test
			// case's callback).
			best = &def{loc: Loc{File: r.file, Line: int(r.at.Start.Line) + 1}}
		}
		add(*best, r.sym, "call", "", "")
		for _, im := range impls[r.sym] {
			add(*best, im, "call", "interface", "")
		}
		k, ok := clients[r.sym]
		if !ok {
			k = grpcKey(r.sym, clientSuffixes, rpcs)
			clients[r.sym] = k
		}
		if k != "" {
			for _, s := range servers[k] {
				add(*best, s, "rpc", "", rpcs[k])
			}
		}
	}
	// Uses of code from outside the repository, by the innermost function or method holding them, else the
	// innermost type, else the line they are on (code that runs when the file loads).
	libs := map[string]*Use{} // symbol -> its library, nil when it has none
	uses := map[Loc]map[string]*Use{}
	for _, r := range outside {
		if defined[r.sym] {
			continue
		}
		lib, ok := libs[r.sym]
		if !ok {
			lib = library(r.sym)
			libs[r.sym] = lib
		}
		if lib == nil || own[pkgName(r.sym)] || builtins[lib.Lib] {
			continue
		}
		var at *def
		for _, ds := range [][]def{docDefs[r.file], types[r.file]} {
			for i, d := range ds {
				if contains(d.body, r.at) && (at == nil || contains(at.body, d.body)) {
					at = &ds[i]
				}
			}
			if at != nil {
				break
			}
		}
		loc, top := Loc{r.file, int(r.at.Start.Line) + 1}, true // code that runs when the file loads
		if at != nil {
			loc, top = at.loc, false
		}
		if uses[loc] == nil {
			uses[loc] = map[string]*Use{}
		}
		if u := uses[loc][lib.Lib]; u == nil {
			uses[loc][lib.Lib] = &Use{At: loc, Top: top, Lib: lib.Lib, Names: slices.Clone(lib.Names)}
		} else {
			for _, n := range lib.Names {
				if !slices.Contains(u.Names, n) {
					u.Names = append(u.Names, n)
				}
			}
		}
	}
	for _, m := range uses {
		for _, u := range m {
			sort.Strings(u.Names)
			g.Uses = append(g.Uses, *u)
		}
	}
	sort.Slice(g.Uses, func(i, j int) bool {
		a, b := g.Uses[i], g.Uses[j]
		if a.At != b.At {
			return less(a.At, b.At)
		}
		return a.Lib < b.Lib
	})

	// The class hierarchy: every supertype of a type declared in a hand-written file, drawn when it is declared in
	// one too and named otherwise.
	typeAt := map[string]Loc{}
	for _, ts := range types {
		for _, t := range ts {
			if _, dup := typeAt[t.sym]; !dup {
				typeAt[t.sym] = t.loc
			}
		}
	}
	seenSuper := map[[2]string]bool{}
	for _, sp := range supers {
		from, ok := typeAt[sp[0]]
		if !ok || seenSuper[sp] {
			continue
		}
		seenSuper[sp] = true
		s := Super{From: from, Label: typeName(sp[1])}
		if to, ok := typeAt[sp[1]]; ok && to != from {
			s.To = &to
		}
		g.Supers = append(g.Supers, s)
	}
	sort.Slice(g.Supers, func(i, j int) bool {
		a, b := g.Supers[i], g.Supers[j]
		if a.From != b.From {
			return less(a.From, b.From)
		}
		return a.Label < b.Label
	})

	sort.Slice(g.Links, func(i, j int) bool {
		a, b := g.Links[i], g.Links[j]
		if a.From != b.From {
			return less(a.From, b.From)
		}
		if a.To != b.To {
			return less(a.To, b.To)
		}
		if a.Kind != b.Kind {
			return a.Kind < b.Kind
		}
		return !a.Loose && b.Loose
	})
	return g, nil
}

// builtins are what indexers name a language's built-ins (Python's builtins module, the TypeScript compiler's
// lib.d.ts for JavaScript), which are no library anyone imports.
var builtins = map[string]bool{"builtins": true, "typescript": true}

// pkgName is the package part of a symbol ("" when there is none). It is cut from the string, without a full
// parse: scheme, manager, name and version are separated by single spaces.
func pkgName(sym string) string {
	f := strings.SplitN(sym, " ", 5)
	if len(f) < 5 || f[2] == "." {
		return ""
	}
	return f[2]
}

// library names the library a symbol defined outside the repository comes from, or returns nil when the index
// doesn't say (a local symbol, or a dependency the indexer couldn't resolve).
func library(sym string) *Use {
	s, err := scip.ParseSymbol(sym)
	if err != nil || s.Package == nil || s.Package.Name == "" || s.Package.Name == "." {
		return nil
	}
	var ns []string
	for _, d := range s.Descriptors {
		if d.Suffix != scip.Descriptor_Namespace {
			break
		}
		ns = append(ns, d.Name)
	}
	u := &Use{}
	add := func(n string) {
		if n != "" && !slices.Contains(u.Names, n) {
			u.Names = append(u.Names, n)
		}
	}
	space := strings.Join(ns, ".")
	if s.Package.Manager == "gomod" {
		space = strings.Join(ns, "/") // one descriptor holding the import path
	}
	// Go names a library by import path, and Python's standard library by module (scip-python files it all
	// under one python-stdlib package); everything else by its npm, NuGet, Maven or pip package.
	u.Lib = s.Package.Name
	if (s.Package.Manager == "gomod" || s.Package.Name == "python-stdlib") && space != "" {
		u.Lib = space
	}
	add(u.Lib)
	add(s.Package.Name)
	add(space)
	return u
}

func less(a, b Loc) bool {
	if a.File != b.File {
		return a.File < b.File
	}
	return a.Line < b.Line
}

// callable reports whether a symbol is a function, method or constructor ("…().").
func callable(sym string) bool { return strings.HasSuffix(sym, ").") }

// member reports whether a symbol can be called: a function or method, or a term of a type, which is how some
// indexers name interface methods (scip-go) and attributes that hold a callable (gRPC stubs in Python).
func member(sym string) bool {
	return callable(sym) || (strings.HasSuffix(sym, ".") && strings.Contains(sym, "#"))
}

// ownerOf splits a method symbol into its type's symbol and its name.
func ownerOf(sym string) (string, string) {
	i := strings.LastIndex(sym, "#")
	if i < 0 || !callable(sym) {
		return "", ""
	}
	return sym[:i+1], name(sym)
}

func contains(outer, inner scip.Range) bool {
	return !less2(inner.Start, outer.Start) && !less2(outer.End, inner.End)
}

func less2(a, b scip.Position) bool {
	return a.Line < b.Line || (a.Line == b.Line && a.Character < b.Character)
}

// factSpan is the body of the declaration whose name is on line l (0-based), from the facts: one that starts
// on that line or up to three lines above it (attributes and annotations come first).
func factSpan(spans [][2]int, l int) (scip.Range, bool) {
	for d := 0; d <= 3; d++ {
		for _, s := range spans {
			if s[0]-1 == l-d {
				return scip.Range{Start: scip.Position{Line: int32(s[0] - 1)}, End: scip.Position{Line: int32(s[1] - 1), Character: 1 << 20}}, true
			}
		}
	}
	return scip.Range{}, false
}

// typeName names a type symbol by the types it is nested in and its own name ("AdServiceGrpc.AdServiceImplBase"),
// with the package first for Go ("http.Handler").
func typeName(sym string) string {
	s, err := scip.ParseSymbol(sym)
	if err != nil {
		return ""
	}
	var parts []string
	for _, d := range s.Descriptors {
		switch {
		case d.Suffix == scip.Descriptor_Type:
			parts = append(parts, d.Name)
		case d.Suffix == scip.Descriptor_Namespace && s.Scheme == "scip-go" && len(parts) == 0:
			parts = []string{path.Base(d.Name)} // Go names a type by its package: http.Handler
		}
	}
	return strings.Join(parts, ".")
}

// name is a callable symbol's own name ("GetCart").
func name(sym string) string {
	s, err := scip.ParseSymbol(sym)
	if err != nil || len(s.Descriptors) == 0 {
		return ""
	}
	return s.Descriptors[len(s.Descriptors)-1].Name
}

// The names gRPC's code generators give the client and server side of a service, by language: Go and C# call
// the client XClient, Python XStub and Java XBlockingStub or XFutureStub (XStub for async); servers implement
// XServer (Go, also UnimplementedXServer), XBase (C#), XImplBase (Java) or XServicer (Python).
var (
	clientSuffixes = []string{"BlockingStub", "FutureStub", "Client", "Stub"}
	serverSuffixes = []string{"ImplBase", "Servicer", "Server", "Base"}
)

// grpcKey is service.lower(method) when sym is a method of a generated gRPC client or server type of a service
// the proto files declare, and "" otherwise.
func grpcKey(sym string, suffixes []string, rpcs map[string]string) string {
	if len(rpcs) == 0 {
		return ""
	}
	s, err := scip.ParseSymbol(sym)
	if err != nil || len(s.Descriptors) < 2 {
		return ""
	}
	meth, typ := s.Descriptors[len(s.Descriptors)-1], s.Descriptors[len(s.Descriptors)-2]
	if (meth.Suffix != scip.Descriptor_Method && meth.Suffix != scip.Descriptor_Term) || typ.Suffix != scip.Descriptor_Type {
		return ""
	}
	// C#'s generated clients have an Async variant of each method: GetCartAsync for GetCart.
	names := []string{meth.Name}
	if n, ok := strings.CutSuffix(meth.Name, "Async"); ok && n != "" {
		names = append(names, n)
	}
	for _, svc := range services(typ.Name, suffixes) {
		for _, n := range names {
			if k := svc + "." + strings.ToLower(n); rpcs[k] != "" {
				return k
			}
		}
	}
	return ""
}

// serverService is the service a generated gRPC server type serves (sym ends with the type), or "" when it is
// not one of a service the proto files declare.
func serverService(sym string, rpcs map[string]string) string {
	if len(rpcs) == 0 {
		return ""
	}
	s, err := scip.ParseSymbol(sym)
	if err != nil || len(s.Descriptors) == 0 {
		return ""
	}
	typ := s.Descriptors[len(s.Descriptors)-1]
	if typ.Suffix != scip.Descriptor_Type {
		return ""
	}
	for _, svc := range services(typ.Name, serverSuffixes) {
		for k := range rpcs {
			if strings.HasPrefix(k, svc+".") {
				return svc
			}
		}
	}
	return ""
}

// services is what a generated type's name could make of a service name, given the suffixes its generator
// adds (Go also prefixes Unimplemented or Unsafe to server types).
func services(typ string, suffixes []string) []string {
	var out []string
	for _, pre := range []string{"", "Unimplemented", "Unsafe"} {
		t, ok := strings.CutPrefix(typ, pre)
		if !ok {
			continue
		}
		for _, suf := range suffixes {
			if svc, ok := strings.CutSuffix(t, suf); ok && svc != "" {
				out = append(out, svc)
			}
		}
	}
	return out
}
