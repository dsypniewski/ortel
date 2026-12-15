// Package facts extracts deterministic facts from source files (imports, contracts, dependencies, deployment
// objects…) and derives build units from them. It never calls a model. Facts for a file depend only on its
// contents and the extractor's version, so they are cached by blob sha (see cache.go).
package facts

import (
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Facts is what one extractor found in one file. Every list is sorted and has no duplicates.
type Facts struct {
	Lang      string   `json:"lang"`
	Generated bool     `json:"generated,omitempty"` // written by a code generator (protoc, …)
	Package   string   `json:"package,omitempty"`   // Go/Java/proto package, C# namespace
	Name      string   `json:"name,omitempty"`      // module, project, chart or image name a manifest declares
	Main      bool     `json:"main,omitempty"`      // an entry point: Go package main, Python __main__, Java/C# Main
	Imports   []string `json:"imports,omitempty"`   // what the file imports, as written
	Deps      []Dep    `json:"deps,omitempty"`      // dependencies a manifest declares
	Symbols   []Symbol `json:"symbols,omitempty"`   // things the file defines: rpcs, resources, k8s objects…
	Refs      []Ref    `json:"refs,omitempty"`      // things the file points at: env vars, images, gRPC services…
	Errors    []string `json:"errors,omitempty"`    // what couldn't be read; the rest of the facts still stand
}

// Dep is a declared dependency.
type Dep struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
	Scope   string `json:"scope,omitempty"` // "", dev, test, build, indirect, provider
}

// Symbol is something a file defines.
type Symbol struct {
	Kind   string `json:"kind"` // see SymbolKinds
	Name   string `json:"name"`
	Detail string `json:"detail,omitempty"`
	Line   int    `json:"line,omitempty"` // where it is declared, for code declarations
	End    int    `json:"end,omitempty"`  // its last line, for code declarations
}

// Ref is something a file points at.
type Ref struct {
	Kind  string `json:"kind"` // see RefKinds
	Value string `json:"value"`
	Lines []int  `json:"lines,omitempty"` // every line it is on, for refs found in code (gRPC, env reads, routes)
}

// SymbolKinds and RefKinds document the kinds extractors emit. The schema checks the shape, not the list, so a
// new kind needs no schema change; add it here.
var (
	SymbolKinds = []string{
		"proto-service", "proto-rpc", "proto-message", "proto-enum",
		"tf-resource", "tf-data", "tf-module", "tf-provider", "tf-variable", "tf-output",
		"k8s-object", // Name is "Kind/name"
		"k8s-patch",  // a kustomize patch changes this object: "Kind/name"
		"docker-stage",
		"workflow-job",
		"build-artifact", // skaffold: Name is the image, Detail its Dockerfile, from the skaffold file's folder
		// Code declarations (with Line): Name is "Type.method" for methods.
		"type", "class", "interface", "func", "method",
		// Code that runs when the file loads, outside any declaration: "(top level)", and Python's
		// `if __name__ == "__main__":` block as "__main__".
		"module",
	}
	RefKinds = []string{
		"env-read",     // the code reads this environment variable
		"env-set",      // a manifest sets NAME=value
		"grpc-serves",  // the code implements this gRPC service
		"grpc-calls",   // the code creates a client for this gRPC service
		"grpc-handler", // Service.rpc=handler: a Node server binds this function to this rpc (addService)
		"http-route",   // the code registers this HTTP path
		"http-handler", // "GET,HEAD /cart=handler": a route with its methods and the function named as its handler
		"http-calls",   // "GET /cart": the code calls this path of an HTTP server
		"image",        // a deployment runs this container image
		"base-image",   // a Dockerfile builds FROM this image
		"port",         // a port that is exposed or listened on
		"resource",     // a kustomization/helm/skaffold file includes this path
		"action",       // a CI workflow uses this action
		"module-source",
	}
)

// Extractor reads one kind of file.
type Extractor struct {
	ID      string
	Version int
	// Match reports whether the extractor handles a file at this path.
	Match func(p string) bool
	// Extract reads the file's contents. It must depend on nothing but src, so results can be cached by blob sha.
	Extract func(src []byte) Facts
}

// Key names the extractor and its version, as used in cache paths and snapshots.
func (e *Extractor) Key() string { return e.ID + "@" + strconv.Itoa(e.Version) }

// Extractors in the order they are tried; the first match wins.
var Extractors = []*Extractor{
	goModExtractor, goExtractor, protoExtractor, terraformExtractor,
	packageJSONExtractor, jsExtractor, tsExtractor, pythonReqExtractor, pythonExtractor,
	gradleExtractor, mavenExtractor, javaExtractor, csprojExtractor, csharpExtractor,
	dockerfileExtractor, yamlExtractor,
}

// skipDirs are folders whose files are never read: vendored or installed dependencies.
var skipDirs = []string{"node_modules", "vendor", "third_party", ".git", "bower_components", "__pycache__"}

// Pick returns the extractor for a path, or nil.
func Pick(p string) *Extractor {
	for _, part := range strings.Split(path.Dir(p), "/") {
		if slices.Contains(skipDirs, part) {
			return nil
		}
	}
	for _, e := range Extractors {
		if e.Match(p) {
			return e
		}
	}
	return nil
}

// normalize sorts and dedupes every list so the same input always gives the same bytes.
func (f *Facts) normalize() {
	f.Imports = sortedUnique(f.Imports)
	f.Errors = sortedUnique(f.Errors)
	slices.SortFunc(f.Deps, func(a, b Dep) int {
		return strings.Compare(a.Name+"\x00"+a.Scope+"\x00"+a.Version, b.Name+"\x00"+b.Scope+"\x00"+b.Version)
	})
	f.Deps = slices.Compact(f.Deps)
	slices.SortFunc(f.Symbols, func(a, b Symbol) int {
		if c := strings.Compare(a.Kind+"\x00"+a.Name+"\x00"+a.Detail, b.Kind+"\x00"+b.Name+"\x00"+b.Detail); c != 0 {
			return c
		}
		return a.Line - b.Line
	})
	f.Symbols = slices.CompactFunc(f.Symbols, func(a, b Symbol) bool {
		return a.Kind == b.Kind && a.Name == b.Name && a.Detail == b.Detail && a.Line == b.Line
	})
	slices.SortFunc(f.Refs, func(a, b Ref) int { return strings.Compare(a.Kind+"\x00"+a.Value, b.Kind+"\x00"+b.Value) })
	var refs []Ref
	for _, r := range f.Refs {
		if n := len(refs); n > 0 && refs[n-1].Kind == r.Kind && refs[n-1].Value == r.Value {
			refs[n-1].Lines = append(refs[n-1].Lines, r.Lines...)
		} else {
			refs = append(refs, Ref{Kind: r.Kind, Value: r.Value, Lines: slices.Clone(r.Lines)})
		}
	}
	for i := range refs {
		slices.Sort(refs[i].Lines)
		refs[i].Lines = slices.Compact(refs[i].Lines)
		if len(refs[i].Lines) == 0 {
			refs[i].Lines = nil
		}
	}
	f.Refs = refs
}

func (f *Facts) ref(kind, value string) {
	if value != "" {
		f.Refs = append(f.Refs, Ref{Kind: kind, Value: value})
	}
}

// refAt records a ref and the line it is on.
func (f *Facts) refAt(kind, value string, line int) {
	if value != "" {
		f.Refs = append(f.Refs, Ref{Kind: kind, Value: value, Lines: []int{line}})
	}
}

// RefLines returns the lines a file's facts place a ref on (kind and value, as in a "kind:value" fact).
func (f *Facts) RefLines(kind, value string) []int {
	for _, r := range f.Refs {
		if r.Kind == kind && r.Value == value {
			return r.Lines
		}
	}
	return nil
}

// match is one regular expression match and the line it starts on.
type match struct {
	sub  []string
	line int
}

// matches is FindAllStringSubmatch with the line of each match.
func matches(re *regexp.Regexp, s string) []match {
	var out []match
	for _, ix := range re.FindAllStringSubmatchIndex(s, -1) {
		m := match{line: 1 + strings.Count(s[:ix[0]], "\n")}
		for i := 0; i < len(ix); i += 2 {
			if ix[i] < 0 {
				m.sub = append(m.sub, "")
			} else {
				m.sub = append(m.sub, s[ix[i]:ix[i+1]])
			}
		}
		out = append(out, m)
	}
	return out
}

func (f *Facts) sym(kind, name, detail string) { f.symAt(kind, name, detail, 0) }

func (f *Facts) symAt(kind, name, detail string, line int) {
	if name != "" {
		f.Symbols = append(f.Symbols, Symbol{Kind: kind, Name: name, Detail: detail, Line: line})
	}
}

func sortedUnique(s []string) []string {
	if len(s) == 0 {
		return nil
	}
	slices.Sort(s)
	return slices.Compact(s)
}

func base(p string) string { return path.Base(p) }
func ext(p string) string  { return strings.ToLower(path.Ext(p)) }

// Decl is a code declaration that Ortel shows as its own node: a type, class, interface, function or method, or
// the code that runs when the file loads (kind module).
// Key names it within its file: its name, plus "@line" when an earlier declaration has the same name (overloads).
type Decl struct {
	Key string
	Symbol
}

// declKinds are the symbol kinds that are declarations: code, plus the blocks of API definitions and
// infrastructure files that the map's relations point at (gRPC services and their rpcs, Terraform resources,
// data sources and modules, CI jobs, Kubernetes objects and kustomize patches, skaffold artifacts and Dockerfile
// stages).
var declKinds = map[string]bool{
	"type": true, "class": true, "interface": true, "func": true, "method": true, "module": true,
	"proto-service": true, "proto-rpc": true, "tf-resource": true, "tf-data": true, "tf-module": true, "workflow-job": true,
	"k8s-object": true, "k8s-patch": true, "build-artifact": true, "docker-stage": true,
}

// Decls lists a file's declarations, types and functions first, then methods and rpcs, each group in symbol order. A
// generated file has none.
func Decls(fa *Facts) []Decl {
	if fa == nil || fa.Generated {
		return nil
	}
	used := map[string]bool{}
	var out, methods []Decl
	key := func(s Symbol) string {
		k := s.Name
		if used[k] {
			k += "@" + strconv.Itoa(s.Line)
		}
		used[k] = true
		return k
	}
	for _, s := range fa.Symbols {
		if !declKinds[s.Kind] {
			continue
		}
		if s.Kind == "method" || s.Kind == "proto-rpc" {
			methods = append(methods, Decl{Symbol: s})
			continue
		}
		out = append(out, Decl{Key: key(s), Symbol: s})
	}
	for _, d := range methods {
		d.Key = key(d.Symbol)
		out = append(out, d)
	}
	return out
}
