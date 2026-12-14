package facts

import (
	"path"
	"slices"
	"strings"
)

// Unit is a build or deploy unit found from file facts: something that is built, packaged or deployed on its
// own. Units are the raw material for containers on the map (design section 4.3).
type Unit struct {
	Kind     string   `json:"kind"` // see UnitKinds
	Name     string   `json:"name"`
	Path     string   `json:"path"` // folder, or file for units defined by one file (Dockerfile, k8s workload)
	Lang     string   `json:"lang,omitempty"`
	Module   string   `json:"module,omitempty"` // Go: module path of the binary's package
	Test     bool     `json:"test,omitempty"`
	Evidence []string `json:"evidence"` // files that make this a unit
}

// UnitKinds documents the unit kinds DeriveUnits emits.
var UnitKinds = []string{
	"go-module", "go-binary", "node-package", "python-app", "gradle-project", "maven-project", "dotnet-project",
	"container-image", "terraform-module", "helm-chart", "kustomization", "k8s-workload",
}

var workloadKinds = []string{"Deployment", "StatefulSet", "DaemonSet", "Job", "CronJob", "Pod", "ReplicaSet"}

// DeriveUnits finds units from the files of a snapshot. Files must be sorted by path.
func DeriveUnits(files []File) []Unit {
	var units []Unit
	dirs := map[string][]File{} // folder -> files with facts directly in it
	for _, f := range files {
		if f.Facts != nil {
			dirs[path.Dir(f.Path)] = append(dirs[path.Dir(f.Path)], f)
		}
	}
	goMods := map[string]string{} // folder -> module path
	for _, f := range files {
		if f.Facts != nil && f.Facts.Lang == "go.mod" {
			goMods[path.Dir(f.Path)] = f.Facts.Name
		}
	}
	dirNames := make([]string, 0, len(dirs))
	for d := range dirs {
		dirNames = append(dirNames, d)
	}
	slices.Sort(dirNames)

	for _, d := range dirNames {
		fs := dirs[d]
		var goMain, pyMain, pyReq, tf []string
		for _, f := range fs {
			fa := f.Facts
			switch fa.Lang {
			case "go":
				if fa.Main && !fa.Generated && !strings.HasSuffix(f.Path, "_test.go") {
					goMain = append(goMain, f.Path)
				}
			case "python":
				if fa.Main && !fa.Generated && !isTestPath(f.Path) {
					pyMain = append(pyMain, f.Path)
				}
			case "requirements":
				pyReq = append(pyReq, f.Path)
			case "terraform":
				tf = append(tf, f.Path)
			}
		}
		if len(goMain) > 0 {
			mod, modDir := nearestModule(d, goMods)
			pkg := mod
			if modDir != d && mod != "" {
				rel := strings.TrimPrefix(d, modDir+"/")
				if modDir == "." {
					rel = d
				}
				pkg = mod + "/" + rel
			}
			units = append(units, Unit{Kind: "go-binary", Name: dirName(d), Path: d, Lang: "go", Module: pkg, Test: isTestPath(d), Evidence: goMain})
		}
		if len(pyMain) > 0 || len(pyReq) > 0 {
			units = append(units, Unit{Kind: "python-app", Name: dirName(d), Path: d, Lang: "python", Test: isTestPath(d), Evidence: append(pyReq, pyMain...)})
		}
		if len(tf) > 0 {
			units = append(units, Unit{Kind: "terraform-module", Name: dirName(d), Path: d, Lang: "terraform", Evidence: tf})
		}
	}

	for _, f := range files {
		fa := f.Facts
		if fa == nil {
			continue
		}
		d := path.Dir(f.Path)
		one := func(kind, name, lang string) {
			if name == "" {
				name = dirName(d)
			}
			units = append(units, Unit{Kind: kind, Name: name, Path: d, Lang: lang, Test: isTestPath(f.Path), Evidence: []string{f.Path}})
		}
		switch fa.Lang {
		case "go.mod":
			one("go-module", fa.Name, "go")
		case "package.json":
			one("node-package", fa.Name, "javascript")
		case "gradle":
			if base(f.Path) == "build.gradle" || base(f.Path) == "build.gradle.kts" {
				one("gradle-project", "", "java")
			}
		case "maven":
			one("maven-project", fa.Name, "java")
		case "csproj":
			name := strings.TrimSuffix(base(f.Path), path.Ext(f.Path))
			test := isTestPath(f.Path)
			for _, dep := range fa.Deps {
				test = test || dep.Scope == "test"
			}
			units = append(units, Unit{Kind: "dotnet-project", Name: name, Path: d, Lang: "csharp", Test: test, Evidence: []string{f.Path}})
		case "dockerfile":
			name := imageName(d)
			if b := base(f.Path); !strings.EqualFold(b, "Dockerfile") {
				name += " (" + b + ")"
			}
			units = append(units, Unit{Kind: "container-image", Name: name, Path: f.Path, Evidence: []string{f.Path}})
		case "helm-chart":
			one("helm-chart", fa.Name, "")
		case "kustomize":
			one("kustomization", "", "")
		case "kubernetes", "yaml-template":
			for _, s := range fa.Symbols {
				kind, name, _ := strings.Cut(s.Name, "/")
				if s.Kind == "k8s-object" && slices.Contains(workloadKinds, kind) {
					units = append(units, Unit{Kind: "k8s-workload", Name: name, Path: f.Path, Lang: kind, Evidence: []string{f.Path}})
				}
			}
		}
	}
	slices.SortFunc(units, func(a, b Unit) int {
		return strings.Compare(a.Kind+"\x00"+a.Path+"\x00"+a.Name, b.Kind+"\x00"+b.Path+"\x00"+b.Name)
	})
	return slices.CompactFunc(units, func(a, b Unit) bool { return a.Kind == b.Kind && a.Path == b.Path && a.Name == b.Name })
}

// imageName names a container image after its folder, skipping generic folder names (src/cartservice/src →
// cartservice).
func imageName(d string) string {
	for d != "." && d != "/" {
		switch strings.ToLower(path.Base(d)) {
		case "src", "app", "docker", "build", "deploy", "image", "container":
			d = path.Dir(d)
			continue
		}
		return path.Base(d)
	}
	return "(root)"
}

func nearestModule(d string, mods map[string]string) (mod, dir string) {
	for {
		if m, ok := mods[d]; ok {
			return m, d
		}
		if d == "." || d == "/" || d == "" {
			return "", ""
		}
		d = path.Dir(d)
	}
}

func dirName(d string) string {
	if d == "." {
		return "(root)"
	}
	return path.Base(d)
}

// IsTestFile reports whether a file is test code or test data, by the conventions of the languages Ortel reads:
// a test folder (test, tests, __tests__, e2e, testdata, src/test in Java, Project.Tests in .NET), or a test
// file name (Go's _test.go, Python's test_*.py, *_test.py and conftest.py, JavaScript's *.test.* and *.spec.*,
// Java's and C#'s *Test and *Tests classes).
func IsTestFile(p string) bool {
	if isTestPath(p) {
		return true
	}
	base := path.Base(p)
	stem, ext := strings.TrimSuffix(base, path.Ext(base)), path.Ext(base)
	switch ext {
	case ".go":
		return strings.HasSuffix(base, "_test.go")
	case ".py":
		return base == "conftest.py"
	case ".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts":
		return strings.Contains(base, ".test.") || strings.Contains(base, ".spec.")
	case ".java", ".cs", ".kt":
		return strings.HasSuffix(stem, "Test") || strings.HasSuffix(stem, "Tests")
	}
	return false
}

func isTestPath(p string) bool {
	for _, part := range strings.Split(p, "/") {
		l := strings.ToLower(part)
		if l == "test" || l == "tests" || l == "testdata" || l == "__tests__" || l == "e2e" ||
			strings.HasPrefix(l, "test_") || strings.HasSuffix(l, "_test.py") || strings.HasSuffix(l, ".tests") ||
			strings.HasSuffix(l, ".tests.csproj") {
			return true
		}
	}
	return false
}
