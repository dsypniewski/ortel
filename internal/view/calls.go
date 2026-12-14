package view

import (
	"slices"
	"strings"

	"github.com/dsypniewski/ortel/internal/facts"
	"github.com/dsypniewski/ortel/internal/index"
)

// The declaration level: each file's types, classes, functions and methods as code nodes (methods inside the type
// they belong to, when it is declared in the same file), and the calls between them. Calls come only from the
// compiler-based indexes `ortel index` writes (internal/index); without an index the view shows none.

// declKinds are the symbol kinds that become declaration nodes.
var declKinds = map[string]bool{"type": true, "class": true, "interface": true, "func": true, "method": true}

// addSymbols adds the declaration nodes of one file.
func (v *View) addSymbols(el, file string, fa *facts.Facts, test bool) {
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
		c := Code{ID: id(s.Name, s.Line), Parent: fileID, Element: el, Kind: "symbol", Name: s.Name, Path: file, Decl: s.Kind, Line: s.Line, End: s.End, Test: test}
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
		c := Code{ID: id(s.Name, s.Line), Parent: parent, Element: el, Kind: "symbol", Name: name, Path: file, Decl: "method", Line: s.Line, End: s.End, Test: test}
		v.Code = append(v.Code, c)
		v.symIDs = append(v.symIDs, symRef{c.ID, s})
	}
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
	links := map[string]*CodeLink{}
	for _, l := range g.Links {
		from, to := node(l.From), node(l.To)
		if from == "" || to == "" || from == to {
			continue
		}
		k := from + "\x00" + to + "\x00" + l.Kind
		if c, ok := links[k]; ok {
			if l.Via == "" {
				c.Via = "" // called directly as well
			}
			continue
		}
		links[k] = &CodeLink{From: from, To: to, Kind: l.Kind, Labels: []string{l.Label}, Via: l.Via}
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
		links[from+"\x00"+to+"\x00"+kind] = &CodeLink{From: from, To: to, Kind: kind, Labels: []string{sp.Label}}
	}
	for i := range v.Code {
		if ss := supers[v.Code[i].ID]; ss != nil {
			v.Code[i].Supers = keys(ss)
		}
	}

	out := make([]CodeLink, 0, len(links))
	for _, l := range links {
		out = append(out, *l)
	}
	return out
}

// fileOf is the file a declaration node is in.
func fileOf(id string) string {
	return strings.SplitN(strings.TrimPrefix(id, "s:"), "#", 2)[0]
}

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
