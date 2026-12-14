package mapjob

import (
	"fmt"
	"io"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/dsypniewski/ortel/internal/facts"
)

// Digest writes a readable summary of a facts snapshot for an agent: the layout, build units, contracts, the
// wiring between services, deployment and dependencies. It is deterministic, and short enough to read in one go;
// the full snapshot stays available for detail.
func Digest(w io.Writer, s *facts.Snapshot) {
	p := func(f string, a ...any) { fmt.Fprintf(w, f, a...) }
	p("# Facts: %s at %s\n\n", s.Repo, s.Commit)
	p("%d files, %d with facts (%d generated, %d excluded). Every fact below comes from the code without judgment;\n", s.Summary.Files, s.Summary.WithFacts, s.Summary.Generated, s.Summary.Excluded)
	p("the full snapshot (every file, every fact) is the JSON file named in job.json.\n\n")

	// ---- layout
	p("## Layout\n\nFolders down to three levels, with their file count and the languages facts were read for.\n\n```\n")
	type dirInfo struct {
		files int
		langs map[string]int
	}
	dirs := map[string]*dirInfo{}
	for _, f := range s.Files {
		parts := strings.Split(f.Path, "/")
		for depth := 1; depth <= 3 && depth < len(parts); depth++ {
			d := strings.Join(parts[:depth], "/") + "/"
			if dirs[d] == nil {
				dirs[d] = &dirInfo{langs: map[string]int{}}
			}
			dirs[d].files++
			if f.Facts != nil {
				dirs[d].langs[f.Facts.Lang]++
			}
		}
	}
	var top []string
	for _, f := range s.Files {
		if !strings.Contains(f.Path, "/") {
			top = append(top, f.Path)
		}
	}
	names := sortedKeys(dirs)
	for _, d := range names {
		depth := strings.Count(d, "/") - 1
		p("%s%-*s %4d  %s\n", strings.Repeat("  ", depth), 44-2*depth, path.Base(strings.TrimSuffix(d, "/"))+"/", dirs[d].files, langList(dirs[d].langs))
	}
	if len(top) > 0 {
		p("(top level) %s\n", strings.Join(top, " "))
	}
	p("```\n\n")

	// ---- units
	p("## Build and deploy units\n\nFound from manifests, entry points, Dockerfiles and deployment files.\n\n")
	p("| Kind | Name | Path | Notes |\n|---|---|---|---|\n")
	for _, u := range s.Units {
		notes := []string{}
		if u.Test {
			notes = append(notes, "test")
		}
		if u.Module != "" && u.Kind == "go-binary" {
			notes = append(notes, u.Module)
		}
		if u.Lang != "" && u.Kind == "k8s-workload" {
			notes = append(notes, u.Lang)
		}
		p("| %s | %s | `%s` | %s |\n", u.Kind, mdEscape(u.Name), u.Path, strings.Join(notes, ", "))
	}
	p("\n")

	byPath := map[string]*facts.File{}
	for i := range s.Files {
		byPath[s.Files[i].Path] = &s.Files[i]
	}
	withFacts := func(lang ...string) []*facts.File {
		var out []*facts.File
		for i := range s.Files {
			f := &s.Files[i]
			if f.Facts != nil && (len(lang) == 0 || slices.Contains(lang, f.Facts.Lang)) {
				out = append(out, f)
			}
		}
		return out
	}

	// ---- contracts, with identical copies folded
	p("## Contracts\n\n")
	protos := withFacts("proto")
	if len(protos) == 0 {
		p("No .proto files.\n\n")
	}
	byBlob := map[string][]string{}
	var blobs []string
	for _, f := range protos {
		if byBlob[f.Blob] == nil {
			blobs = append(blobs, f.Blob)
		}
		byBlob[f.Blob] = append(byBlob[f.Blob], f.Path)
	}
	sort.Slice(blobs, func(i, j int) bool { return byBlob[blobs[i]][0] < byBlob[blobs[j]][0] })
	for _, b := range blobs {
		ps := byBlob[b]
		f := byPath[ps[0]]
		p("### `%s` (package %s)\n", ps[0], orNone(f.Facts.Package))
		if len(ps) > 1 {
			p("Identical copies: %s\n", codeList(ps[1:]))
		}
		var svcs []string
		rpcs := map[string][]string{}
		for _, sym := range f.Facts.Symbols {
			switch sym.Kind {
			case "proto-service":
				svcs = append(svcs, sym.Name)
			case "proto-rpc":
				svc, rpc, _ := strings.Cut(sym.Name, ".")
				rpcs[svc] = append(rpcs[svc], rpc+"("+sym.Detail+")")
			}
		}
		for _, svc := range svcs {
			p("- service **%s**: %s\n", svc, strings.Join(rpcs[svc], "; "))
		}
		var msgs int
		for _, sym := range f.Facts.Symbols {
			if sym.Kind == "proto-message" {
				msgs++
			}
		}
		p("- %d messages\n\n", msgs)
	}
	// Other copies of the same proto with different contents are worth knowing about.
	seenName := map[string][]string{}
	for _, f := range protos {
		seenName[path.Base(f.Path)] = append(seenName[path.Base(f.Path)], f.Blob)
	}
	for _, n := range sortedKeys(seenName) {
		if bs := slices.Compact(sortedCopy(seenName[n])); len(bs) > 1 {
			p("Note: %s exists in %d different versions (each listed above with its identical copies); diff them to see what differs.\n\n", n, len(bs))
		}
	}

	// ---- wiring, grouped by unit folder
	p("## Wiring found in code\n\nGrouped by the nearest folder holding a build unit. `serves`/`calls` are gRPC services; `env` lists\nenvironment variables the code reads; `routes` are HTTP paths it registers.\n\n")
	unitDirs := map[string]bool{}
	for _, u := range s.Units {
		if !strings.HasSuffix(u.Path, ".yaml") && !strings.HasSuffix(u.Path, ".yml") && !strings.Contains(path.Base(u.Path), "Dockerfile") {
			unitDirs[u.Path] = true
		}
	}
	group := func(file string) string {
		for d := path.Dir(file); ; d = path.Dir(d) {
			if unitDirs[d] {
				return d
			}
			if d == "." || d == "/" {
				return "(other)"
			}
		}
	}
	type wiring struct{ serves, calls, env, routes, imports map[string]bool }
	wires := map[string]*wiring{}
	for _, f := range withFacts() {
		if f.Facts.Generated {
			continue
		}
		var w0 *wiring
		get := func() *wiring {
			if w0 == nil {
				g := group(f.Path)
				if wires[g] == nil {
					wires[g] = &wiring{map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}, map[string]bool{}}
				}
				w0 = wires[g]
			}
			return w0
		}
		switch f.Facts.Lang {
		case "go", "python", "javascript", "typescript", "java", "csharp":
		default:
			continue
		}
		for _, r := range f.Facts.Refs {
			switch r.Kind {
			case "grpc-serves":
				get().serves[r.Value] = true
			case "grpc-calls":
				where := path.Base(f.Path)
				if looksLikeClient(f.Path) {
					where += ", looks like a test or manual client"
				}
				get().calls[r.Value+" ("+where+")"] = true
			case "env-read":
				get().env[r.Value] = true
			case "http-route":
				get().routes[r.Value] = true
			}
		}
	}
	for _, g := range sortedKeys(wires) {
		w0 := wires[g]
		p("**`%s`**\n", g)
		line := func(label string, m map[string]bool) {
			if len(m) > 0 {
				p("- %s: %s\n", label, strings.Join(sortedKeys(m), ", "))
			}
		}
		line("serves", w0.serves)
		line("calls", w0.calls)
		line("routes", w0.routes)
		line("env", w0.env)
		p("\n")
	}

	// ---- deployment
	p("## Deployment\n\n")
	for _, f := range withFacts("skaffold") {
		p("**skaffold** `%s`: ", f.Path)
		var arts []string
		for _, sym := range f.Facts.Symbols {
			if sym.Kind == "build-artifact" {
				arts = append(arts, fmt.Sprintf("%s ← `%s`", sym.Name, sym.Detail))
			}
		}
		p("%s\n\n", strings.Join(arts, ", "))
	}
	k8s := withFacts("kubernetes")
	if len(k8s) > 0 {
		p("**Kubernetes** (%d files). Workloads, with the env vars they set and the images they run:\n\n", len(k8s))
		// Fold files that declare the same objects (the same manifest copied into several folders).
		sig := map[string][]string{}
		var order []string
		for _, f := range k8s {
			k := objSig(f)
			if sig[k] == nil {
				order = append(order, k)
			}
			sig[k] = append(sig[k], f.Path)
		}
		for _, k := range order {
			ps := sig[k]
			f := byPath[ps[0]]
			p("- `%s`", ps[0])
			if len(ps) > 1 {
				p(" (same objects in %s)", codeList(ps[1:]))
			}
			var objs []string
			for _, sym := range f.Facts.Symbols {
				if sym.Kind == "k8s-object" {
					objs = append(objs, sym.Name)
				}
			}
			p(": %s\n", strings.Join(capList(objs, 15), ", "))
			var env, img, ports []string
			for _, r := range f.Facts.Refs {
				switch r.Kind {
				case "env-set":
					env = append(env, r.Value)
				case "image":
					img = append(img, r.Value)
				case "port":
					ports = append(ports, r.Value)
				}
			}
			if len(img) > 0 {
				p("  - images: %s\n", strings.Join(capList(img, 15), ", "))
			}
			if len(env) > 0 {
				p("  - env: %s\n", strings.Join(capList(env, 30), ", "))
			}
			if len(ports) > 0 {
				p("  - ports: %s\n", strings.Join(capList(ports, 20), ", "))
			}
		}
		p("\n")
	}
	if tpl := withFacts("yaml-template"); len(tpl) > 0 {
		p("**Templates** (Helm or similar, %d files, not rendered): %s\n\n", len(tpl), codeList(pathsOf(tpl)))
	}
	if ks := withFacts("kustomize"); len(ks) > 0 {
		p("**Kustomize** (%d files): %s\n\n", len(ks), codeList(pathsOf(ks)))
	}
	for _, f := range withFacts("terraform") {
		var syms []string
		for _, sym := range f.Facts.Symbols {
			if sym.Kind == "tf-resource" || sym.Kind == "tf-module" || sym.Kind == "tf-data" {
				syms = append(syms, strings.TrimPrefix(sym.Kind, "tf-")+" "+sym.Name)
			}
		}
		if len(syms) > 0 {
			p("**Terraform** `%s`: %s\n", f.Path, strings.Join(syms, ", "))
		}
	}
	p("\n")
	if dfs := withFacts("dockerfile"); len(dfs) > 0 {
		p("**Dockerfiles**:\n")
		for _, f := range dfs {
			p("- `%s`: from %s", f.Path, strings.Join(refValues(f, "base-image"), ", "))
			if ports := refValues(f, "port"); len(ports) > 0 {
				p("; exposes %s", strings.Join(ports, ", "))
			}
			p("\n")
		}
		p("\n")
	}
	if wf := withFacts("github-workflow"); len(wf) > 0 {
		p("**CI workflows**: %s\n\n", codeList(pathsOf(wf)))
	}

	// ---- dependencies
	p("## Declared dependencies\n\nDirect, non-test dependencies per manifest; they hint at datastores and outside services.\n\n")
	for _, f := range withFacts("go.mod", "package.json", "requirements", "gradle", "maven", "csproj") {
		var ds []string
		for _, d := range f.Facts.Deps {
			if d.Scope == "" || d.Scope == "peer" {
				ds = append(ds, d.Name)
			}
		}
		if len(ds) == 0 {
			continue
		}
		p("- `%s`: %s\n", f.Path, strings.Join(capList(ds, 40), ", "))
	}
	p("\n")

	// ---- generated
	var gen []string
	for _, f := range s.Files {
		if f.Facts != nil && f.Facts.Generated {
			gen = append(gen, f.Path)
		}
	}
	if len(gen) > 0 {
		p("## Generated files\n\n%s\n\n", codeList(gen))
	}
	var skipped []string
	for _, f := range s.Files {
		if f.Skipped != "" {
			skipped = append(skipped, f.Path+" ("+f.Skipped+")")
		}
	}
	if len(skipped) > 0 {
		p("## Not read\n\n%s\n\n", strings.Join(skipped, ", "))
	}
}

// looksLikeClient spots files that call a service only to try it out: client.py, AdServiceClient.java, tests.
func looksLikeClient(p string) bool {
	b := strings.ToLower(path.Base(p))
	b = strings.TrimSuffix(b, path.Ext(b))
	return strings.HasSuffix(b, "client") || strings.HasPrefix(b, "test") || strings.HasSuffix(b, "_test") || strings.HasSuffix(b, "test") ||
		strings.Contains("/"+strings.ToLower(p), "/test/") || strings.Contains("/"+strings.ToLower(p), "/tests/")
}

func objSig(f *facts.File) string {
	var b strings.Builder
	for _, s := range f.Facts.Symbols {
		b.WriteString(s.Kind + s.Name + ";")
	}
	for _, r := range f.Facts.Refs {
		b.WriteString(r.Kind + r.Value + ";")
	}
	return b.String()
}

func refValues(f *facts.File, kind string) []string {
	var out []string
	for _, r := range f.Facts.Refs {
		if r.Kind == kind {
			out = append(out, r.Value)
		}
	}
	return out
}

func pathsOf(fs []*facts.File) []string {
	out := make([]string, len(fs))
	for i, f := range fs {
		out[i] = f.Path
	}
	return out
}

func langList(m map[string]int) string {
	keys := sortedKeys(m)
	sort.SliceStable(keys, func(i, j int) bool { return m[keys[i]] > m[keys[j]] })
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s %d", k, m[k])
	}
	return strings.Join(parts, ", ")
}

func codeList(ps []string) string {
	q := make([]string, len(ps))
	for i, s := range ps {
		q[i] = "`" + s + "`"
	}
	return strings.Join(capList(q, 40), ", ")
}

func capList(s []string, n int) []string {
	if len(s) <= n {
		return s
	}
	return append(slices.Clone(s[:n]), fmt.Sprintf("… %d more", len(s)-n))
}

func mdEscape(s string) string { return strings.ReplaceAll(s, "|", `\|`) }

func orNone(s string) string {
	if s == "" {
		return "(none)"
	}
	return s
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func sortedCopy(s []string) []string {
	c := slices.Clone(s)
	slices.Sort(c)
	return c
}
