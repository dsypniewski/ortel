// Package index works out what calls what in a repository with compiler-based indexers: SCIP indexers
// (https://github.com/scip-code) that each language's own compiler or type checker drives. Ortel never guesses
// a call from a name. A language whose indexer isn't installed is reported, with where to read how to set it
// up, and its calls are left out.
package index

import (
	"path"
	"sort"
	"strings"

	"github.com/dsypniewski/ortel/internal/facts"
)

// Unit is one project inside the repository that an indexer runs on: a Go module, an npm package, a Python
// project, a .NET solution or project, or a Gradle or Maven build.
type Unit struct {
	Lang string `json:"lang"` // go, typescript, javascript, python, csharp, java
	Path string `json:"path"` // its folder, "" for the repository root
}

// Slug names the unit's files in the index folder.
func (u Unit) Slug() string {
	p := u.Path
	if p == "" {
		p = "root"
	}
	return u.Lang + "-" + strings.ReplaceAll(p, "/", "-")
}

// Units finds the units of a snapshot. Each is a folder holding the file a language's build starts from, with
// code of that language below it; code no such file covers gets a unit at the top-most folder holding it.
func Units(snap *facts.Snapshot) []Unit {
	var paths []string
	langOf := map[string]string{}
	for _, f := range snap.Files {
		if skipped(f.Path) {
			continue
		}
		paths = append(paths, f.Path)
		if f.Facts != nil && !f.Facts.Generated {
			langOf[f.Path] = f.Facts.Lang
		} else if f.Facts != nil {
			langOf[f.Path] = "generated-" + f.Facts.Lang
		}
	}
	// code reports whether any file of one of langs sits below dir (generated files count: they may be all
	// a unit has, and the indexer needs them anyway).
	code := func(dir string, langs ...string) bool {
		for _, p := range paths {
			if !under(p, dir) {
				continue
			}
			l := strings.TrimPrefix(langOf[p], "generated-")
			for _, want := range langs {
				if l == want {
					return true
				}
			}
		}
		return false
	}
	dirsWith := func(names ...string) []string {
		set := map[string]bool{}
		for _, p := range paths {
			base := path.Base(p)
			for _, n := range names {
				if base == n || (strings.HasPrefix(n, "*") && strings.HasSuffix(base, n[1:])) {
					set[dir(p)] = true
				}
			}
		}
		return sorted(set)
	}

	var units []Unit
	add := func(lang string, dirs []string) {
		for _, d := range dirs {
			units = append(units, Unit{Lang: lang, Path: d})
		}
	}

	// Go: every module.
	var goMods []string
	for _, d := range dirsWith("go.mod") {
		if code(d, "go") {
			goMods = append(goMods, d)
		}
	}
	add("go", goMods)

	// JavaScript and TypeScript: the top-most npm packages, then whatever code they leave out.
	var pkgs []string
	for _, d := range topMost(dirsWith("package.json")) {
		if code(d, "javascript", "typescript") {
			pkgs = append(pkgs, d)
		}
	}
	pkgs = append(pkgs, uncovered(paths, langOf, pkgs, "javascript", "typescript")...)
	for _, d := range sortDirs(pkgs) {
		lang := "javascript"
		if code(d, "typescript") {
			lang = "typescript"
		}
		units = append(units, Unit{Lang: lang, Path: d})
	}

	// Python: the top-most projects, then whatever code they leave out.
	var py []string
	for _, d := range topMost(dirsWith("pyproject.toml", "setup.py", "setup.cfg", "Pipfile", "requirements.txt", "requirements.in")) {
		if code(d, "python") {
			py = append(py, d)
		}
	}
	py = append(py, uncovered(paths, langOf, py, "python")...)
	add("python", sortDirs(py))

	// C#: each solution, and each project no solution sits above.
	var cs []string
	slns := dirsWith("*.sln", "*.slnx")
	for _, d := range slns {
		if code(d, "csharp") {
			cs = append(cs, d)
		}
	}
	for _, d := range dirsWith("*.csproj") {
		if !coveredBy(d, slns) && code(d, "csharp") {
			cs = append(cs, d)
		}
	}
	add("csharp", sortDirs(cs))

	// Java: the top-most Gradle or Maven builds.
	var java []string
	for _, d := range topMost(dirsWith("build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts", "pom.xml")) {
		if code(d, "java") {
			java = append(java, d)
		}
	}
	add("java", java)

	sort.SliceStable(units, func(i, j int) bool {
		if units[i].Path != units[j].Path {
			return units[i].Path < units[j].Path
		}
		return units[i].Lang < units[j].Lang
	})
	return units
}

// skipped are paths no unit is made for: dependencies checked into the repository.
func skipped(p string) bool {
	for _, part := range strings.Split(p, "/") {
		if part == "node_modules" || part == "vendor" || part == "third_party" {
			return true
		}
	}
	return false
}

// uncovered is the top-most folders holding hand-written code of langs that none of dirs covers.
func uncovered(paths []string, langOf map[string]string, dirs []string, langs ...string) []string {
	set := map[string]bool{}
	for _, p := range paths {
		for _, l := range langs {
			if langOf[p] == l && !coveredBy(p, dirs) {
				set[dir(p)] = true
			}
		}
	}
	return topMost(sorted(set))
}

func dir(p string) string {
	d := path.Dir(p)
	if d == "." {
		return ""
	}
	return d
}

// under reports whether p is dir or inside it ("" is the root).
func under(p, dir string) bool {
	return dir == "" || p == dir || strings.HasPrefix(p, dir+"/")
}

func coveredBy(p string, dirs []string) bool {
	for _, d := range dirs {
		if under(p, d) {
			return true
		}
	}
	return false
}

// topMost drops every folder that is inside another one of dirs (which must be sorted).
func topMost(dirs []string) []string {
	var out []string
	for _, d := range dirs {
		if !coveredBy(d, out) {
			out = append(out, d)
		}
	}
	return out
}

func sortDirs(dirs []string) []string {
	sort.Strings(dirs)
	return dirs
}

func sorted(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
