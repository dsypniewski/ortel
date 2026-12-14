package view

import (
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/dsypniewski/ortel/internal/facts"
)

// The declaration level: each file's types, classes, functions and methods as code nodes (methods inside the type
// they belong to, when it is declared in the same file), and the calls between them. Calls are recorded by the
// extractors as names (see internal/facts/decls.go); here they are matched to declarations by scope, nearest first,
// and dropped when no single declaration fits.

// declKinds are the symbol kinds that become declaration nodes.
var declKinds = map[string]bool{"type": true, "class": true, "interface": true, "func": true, "method": true}

// addSymbols adds the declaration nodes of one file.
func (v *View) addSymbols(el, file string, fa *facts.Facts) {
	if fa == nil || fa.Generated {
		return
	}
	fileID := "f:" + file
	types := map[string]string{} // type name -> node id, in this file
	used := map[string]bool{}
	id := func(name string, line int) string {
		base := "s:" + file + "#" + name
		if used[base] {
			base += "@" + itoa(line) // overloads
		}
		used[base] = true
		return base
	}
	var methods []facts.Symbol
	for _, s := range fa.Symbols {
		if !declKinds[s.Kind] {
			continue
		}
		if s.Kind == "method" {
			methods = append(methods, s)
			continue
		}
		c := Code{ID: id(s.Name, s.Line), Parent: fileID, Element: el, Kind: "symbol", Name: s.Name, Path: file, Decl: s.Kind, Line: s.Line, End: s.End}
		if _, ok := types[s.Name]; !ok && s.Kind != "func" {
			types[s.Name] = c.ID
		}
		v.Code = append(v.Code, c)
		v.symIDs = append(v.symIDs, symRef{c.ID, s})
	}
	for _, s := range methods {
		parent, name := fileID, s.Name
		if t, m, ok := strings.Cut(s.Name, "."); ok && types[t] != "" {
			parent, name = types[t], m
		}
		c := Code{ID: id(s.Name, s.Line), Parent: parent, Element: el, Kind: "symbol", Name: name, Path: file, Decl: "method", Line: s.Line, End: s.End}
		v.Code = append(v.Code, c)
		v.symIDs = append(v.symIDs, symRef{c.ID, s})
	}
}

// symRef ties a declaration node to the symbol it came from.
type symRef struct {
	id  string
	sym facts.Symbol
}

// callLinks matches every declaration's calls to declarations.
func (v *View) callLinks(snap *facts.Snapshot, byPath map[string]*facts.File) []CodeLink {
	type decl struct {
		id, file, dir, el, name, kind string
	}
	byFile := map[string]map[string][]string{} // file -> full name -> ids
	byDir := map[string]map[string][]string{}
	byEl := map[string]map[string][]string{}
	methFile := map[string]map[string][]string{} // file -> method name -> ids
	methDir := map[string]map[string][]string{}
	methEl := map[string]map[string][]string{}
	put := func(m map[string]map[string][]string, k, name, id string) {
		if m[k] == nil {
			m[k] = map[string][]string{}
		}
		m[k][name] = append(m[k][name], id)
	}
	elOf := map[string]string{}
	for _, c := range v.Code {
		if c.Kind == "symbol" {
			elOf[c.ID] = c.Element
		}
	}
	decls := make([]decl, 0, len(v.symIDs))
	for _, r := range v.symIDs {
		file := strings.SplitN(strings.TrimPrefix(r.id, "s:"), "#", 2)[0]
		d := decl{id: r.id, file: file, dir: path.Dir(file), el: elOf[r.id], name: r.sym.Name, kind: r.sym.Kind}
		decls = append(decls, d)
		put(byFile, d.file, d.name, d.id)
		put(byDir, d.dir, d.name, d.id)
		put(byEl, d.el, d.name, d.id)
		if d.kind == "method" {
			_, m, _ := strings.Cut(d.name, ".")
			put(methFile, d.file, m, d.id)
			put(methDir, d.dir, m, d.id)
			put(methEl, d.el, m, d.id)
		}
	}
	goPkgs := map[string]string{} // module path -> folder
	for _, f := range snap.Files {
		if f.Facts != nil && f.Facts.Lang == "go.mod" && f.Facts.Name != "" {
			goPkgs[f.Facts.Name] = path.Dir(f.Path)
		}
	}
	// gRPC: the methods of each service (from .proto files), the services each element calls, and the
	// declarations in the elements that serve each service, by lower-cased short name (servers in some languages
	// spell Convert as convert).
	fileOwner := map[string]string{}
	for _, f := range v.Files {
		fileOwner[f.Path] = f.Owner
	}
	rpcs := map[string]map[string]bool{}
	calledBy := map[string]map[string]bool{}   // element -> services it calls
	served := map[string]map[string][]string{} // service -> lower-cased short name -> ids
	servedBy := map[string][]string{}          // element -> services it serves
	servingFile := map[string]bool{}           // service + "\x00" + file that registers it
	for _, f := range snap.Files {
		if f.Facts == nil {
			continue
		}
		for _, s := range f.Facts.Symbols {
			if s.Kind == "proto-rpc" {
				svc, m, _ := strings.Cut(s.Name, ".")
				if rpcs[svc] == nil {
					rpcs[svc] = map[string]bool{}
				}
				rpcs[svc][strings.ToLower(m)] = true
			}
		}
		for _, r := range f.Facts.Refs {
			switch r.Kind {
			case "grpc-calls":
				el := fileOwner[f.Path]
				if el == "" {
					continue
				}
				if calledBy[el] == nil {
					calledBy[el] = map[string]bool{}
				}
				calledBy[el][r.Value] = true
			case "grpc-serves":
				// The service is registered in one file and often implemented in others of the same element.
				servingFile[r.Value+"\x00"+f.Path] = true
				if el := fileOwner[f.Path]; el != "" && !slices.Contains(servedBy[el], r.Value) {
					servedBy[el] = append(servedBy[el], r.Value)
				}
			}
		}
	}
	for _, d := range decls {
		if d.kind != "method" && d.kind != "func" {
			continue
		}
		short := strings.ToLower(d.name[strings.LastIndex(d.name, ".")+1:])
		for _, svc := range servedBy[d.el] {
			if rpcs[svc][short] {
				put(served, svc, short, d.id)
			}
		}
	}
	// rpcTargets are the server-side declarations a call to method m can reach over gRPC from element el.
	rpcTargets := func(el, m string) []string {
		var out []string
		for svc := range calledBy[el] {
			ids := served[svc][strings.ToLower(m)]
			// Prefer the file that registers the service over other code of the same name nearby (a test
			// client, say).
			in := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return !servingFile[svc+"\x00"+fileOf(id)] })
			if len(in) > 0 {
				ids = in
			}
			out = append(out, ids...)
		}
		sort.Strings(out)
		return out
	}
	var goDir func(string) string
	goImports := func(file string) []string {
		var out []string
		if f := byPath[file]; f != nil && f.Facts != nil {
			for _, imp := range f.Facts.Imports {
				if d := goDir(imp); d != "" {
					out = append(out, d)
				}
			}
		}
		return out
	}
	goDir = func(imp string) string {
		for mod, dir := range goPkgs {
			if imp == mod || strings.HasPrefix(imp, mod+"/") {
				return path.Clean(path.Join(dir, strings.TrimPrefix(imp, mod)))
			}
		}
		return ""
	}
	// importedFiles are the files an import of module imp, written in file from, can mean.
	importedFiles := func(from, lang, imp string) []string {
		var bases []string
		switch lang {
		case "python":
			p := strings.ReplaceAll(imp, ".", "/")
			bases = []string{path.Join(path.Dir(from), p) + ".py", path.Join(path.Dir(from), p, "__init__.py")}
		case "javascript", "typescript":
			if strings.HasPrefix(imp, ".") {
				b := path.Join(path.Dir(from), imp)
				for _, e := range []string{"", ".js", ".ts", ".mjs", ".jsx", ".tsx", "/index.js", "/index.ts"} {
					bases = append(bases, b+e)
				}
			}
		}
		var out []string
		for _, b := range bases {
			if byPath[b] != nil {
				out = append(out, b)
			}
		}
		return out
	}

	type lkey struct{ from, to string }
	links := map[lkey]*CodeLink{}
	for i, r := range v.symIDs {
		d := decls[i]
		lang := ""
		if f := byPath[d.file]; f != nil && f.Facts != nil {
			lang = f.Facts.Lang
		}
		owner := ""
		if d.kind == "method" {
			owner, _, _ = strings.Cut(d.name, ".")
		}
		// one keeps the declarations a call can mean, minus the caller itself (a client method calling the
		// server method of the same name is not recursion). Up to maxMaybe of them are kept, each marked maybe
		// when there is more than one; past that the name says too little to draw anything.
		one := func(ids []string) []string {
			ids = slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == d.id })
			if len(ids) > maxMaybe {
				return nil
			}
			return ids
		}
		for _, call := range r.sym.Calls {
			var to []string
			kind := "call"
			switch {
			case strings.HasPrefix(call, "@"):
				i := strings.LastIndex(call, ".")
				imp, name := call[1:i], call[i+1:]
				if lang == "go" {
					if dir := goDir(imp); dir != "" {
						to = one(byDir[dir][name])
					}
				} else {
					for _, f := range importedFiles(d.file, lang, imp) {
						if to = one(byFile[f][name]); to != nil {
							break
						}
					}
				}
			case strings.HasPrefix(call, "."):
				m := call[1:]
				if lang == "go" {
					// The same package, then the packages this file imports.
					if to = one(methDir[d.dir][m]); len(to) == 0 {
						var ids []string
						for _, dir := range goImports(d.file) {
							ids = append(ids, methDir[dir][m]...)
						}
						to = one(ids)
					}
				} else if to = one(methFile[d.file][m]); len(to) == 0 {
					to = one(methEl[d.el][m])
				}
				if len(to) == 0 {
					// A method of a gRPC service this element calls: the call goes to the code that serves it.
					if to = one(rpcTargets(d.el, m)); len(to) > 0 {
						kind = "rpc"
					}
				}
			case strings.Contains(call, "."): // T.M
				if to = one(byFile[d.file][call]); len(to) == 0 {
					if to = one(byDir[d.dir][call]); len(to) == 0 && lang != "go" {
						to = one(byEl[d.el][call])
					}
				}
			default: // F: a method of the same type first (implicit this), then the nearest declaration named F
				if owner != "" && lang != "go" {
					to = one(byFile[d.file][owner+"."+call])
				}
				if len(to) == 0 {
					if to = one(byFile[d.file][call]); len(to) == 0 {
						if to = one(byDir[d.dir][call]); len(to) == 0 && lang != "go" {
							to = one(byEl[d.el][call])
						}
					}
				}
			}
			for _, t := range to {
				k := lkey{d.id, t}
				if l := links[k]; l == nil {
					short := call[strings.LastIndex(call, ".")+1:]
					links[k] = &CodeLink{From: d.id, To: t, Kind: kind, Labels: []string{short}, Maybe: len(to) > 1}
				} else if len(to) == 1 {
					l.Maybe = false // another call names this target alone
				}
			}
		}
	}
	out := make([]CodeLink, 0, len(links))
	for _, l := range links {
		out = append(out, *l)
	}
	slices.SortFunc(out, func(a, b CodeLink) int { return strings.Compare(a.From+"\x00"+a.To, b.From+"\x00"+b.To) })
	return out
}

// fileOf is the file a declaration node is in.
func fileOf(id string) string {
	return strings.SplitN(strings.TrimPrefix(id, "s:"), "#", 2)[0]
}

// maxMaybe is the most declarations one call is drawn to when its name fits several.
const maxMaybe = 4

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for ; n > 0; n /= 10 {
		b = append([]byte{byte('0' + n%10)}, b...)
	}
	return string(b)
}
