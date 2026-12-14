// Package facts extracts deterministic facts from source files (imports, contracts, dependencies, deployment
// objects…) and derives build units from them. It never calls a model. Facts for a file depend only on its
// contents and the extractor's version, so they are cached by blob sha (see cache.go).
package facts

import (
	"path"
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
	// Calls are the names a code declaration calls or uses, as written (see decls.go for the forms).
	Calls []string `json:"calls,omitempty"`
}

// Ref is something a file points at.
type Ref struct {
	Kind  string `json:"kind"` // see RefKinds
	Value string `json:"value"`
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
		"build-artifact", // skaffold: Name is the image, Detail the build context
		// Code declarations (with Line): Name is "Type.method" for methods.
		"type", "class", "interface", "func", "method",
	}
	RefKinds = []string{
		"env-read",    // the code reads this environment variable
		"env-set",     // a manifest sets NAME=value
		"grpc-serves", // the code implements this gRPC service
		"grpc-calls",  // the code creates a client for this gRPC service
		"http-route",  // the code registers this HTTP path
		"image",       // a deployment runs this container image
		"base-image",  // a Dockerfile builds FROM this image
		"port",        // a port that is exposed or listened on
		"resource",    // a kustomization/helm/skaffold file includes this path
		"action",      // a CI workflow uses this action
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
	f.Refs = slices.Compact(f.Refs)
}

func (f *Facts) ref(kind, value string) {
	if value != "" {
		f.Refs = append(f.Refs, Ref{Kind: kind, Value: value})
	}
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
