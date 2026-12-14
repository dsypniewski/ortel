package facts

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// ---------- Dockerfile ----------

var dockerfileExtractor = &Extractor{
	ID: "dockerfile", Version: 1,
	Match: func(p string) bool {
		b := strings.ToLower(base(p))
		return b == "dockerfile" || strings.HasPrefix(b, "dockerfile.") || strings.HasSuffix(b, ".dockerfile") || b == "containerfile"
	},
	Extract: extractDockerfile,
}

var dockerFromRe = regexp.MustCompile(`(?i)^FROM\s+(?:--platform=\S+\s+)?(\S+)(?:\s+AS\s+(\S+))?`)

func extractDockerfile(src []byte) Facts {
	f := Facts{Lang: "dockerfile"}
	stages := map[string]bool{}
	// Join continuation lines first.
	text := strings.ReplaceAll(string(src), "\\\r\n", " ")
	text = strings.ReplaceAll(text, "\\\n", " ")
	for _, line := range strings.Split(text, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		word, rest, _ := strings.Cut(t, " ")
		rest = strings.TrimSpace(rest)
		switch strings.ToUpper(word) {
		case "FROM":
			if m := dockerFromRe.FindStringSubmatch(t); m != nil {
				img := m[1]
				if !stages[strings.ToLower(img)] && img != "scratch" {
					f.ref("base-image", stripDigest(img))
				}
				if m[2] != "" {
					stages[strings.ToLower(m[2])] = true
					f.sym("docker-stage", m[2], stripDigest(img))
				}
			}
		case "EXPOSE":
			for _, p := range strings.Fields(rest) {
				f.ref("port", p)
			}
		case "ENTRYPOINT", "CMD":
			f.Main = true
		case "ENV":
			// ENV NAME=value or ENV NAME value
			if k, v, ok := strings.Cut(rest, "="); ok && !strings.Contains(k, " ") {
				f.ref("env-set", k+"="+strings.Trim(firstField(v), `"`))
			} else if k, v, ok := strings.Cut(rest, " "); ok {
				f.ref("env-set", k+"="+strings.TrimSpace(v))
			}
		}
	}
	f.normalize()
	return f
}

// stripDigest drops an @sha256:… digest, which changes on every base-image update and says nothing about design.
func stripDigest(img string) string {
	if i := strings.Index(img, "@sha256:"); i >= 0 {
		return img[:i]
	}
	return img
}

func firstField(s string) string {
	if f := strings.Fields(s); len(f) > 0 {
		return f[0]
	}
	return ""
}

// jobSpans finds each job of a GitHub workflow, by name, with its first and last lines: the keys one level in
// below a top-level "jobs:", each running until the next one or the next top-level key (trailing blank and
// comment lines left out).
func jobSpans(src []byte) map[string][2]int {
	out := map[string][2]int{}
	lines := strings.Split(string(src), "\n")
	in, indent, cur, last := false, -1, "", 0
	closeJob := func() {
		if cur != "" {
			out[cur] = [2]int{out[cur][0], last}
		}
		cur = ""
	}
	for i, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") || t == "---" {
			continue
		}
		ind := len(l) - len(strings.TrimLeft(l, " "))
		if ind == 0 {
			closeJob()
			in = strings.HasPrefix(t, "jobs:")
			indent = -1
			continue
		}
		if !in {
			continue
		}
		if indent < 0 {
			indent = ind
		}
		if ind == indent {
			if k, _, ok := strings.Cut(t, ":"); ok {
				closeJob()
				cur = strings.Trim(k, `"'`)
				out[cur] = [2]int{i + 1, i + 1}
			}
		}
		last = i + 1
	}
	closeJob()
	return out
}

// ---------- YAML: Kubernetes, kustomize, skaffold, Helm, GitHub workflows ----------

var yamlExtractor = &Extractor{
	ID: "yaml", Version: 3,
	Match:   func(p string) bool { e := ext(p); return e == ".yaml" || e == ".yml" },
	Extract: extractYAML,
}

var (
	helmKindRe  = regexp.MustCompile(`(?m)^kind:\s*(\w+)\s*$`)
	helmNameRe  = regexp.MustCompile(`(?m)^metadata:\s*\n\s+name:\s*(.+?)\s*$`)
	helmImageRe = regexp.MustCompile(`(?m)^\s*(?:-\s*)?image:\s*(.+?)\s*$`)
)

// isTemplate reports whether YAML is a Helm or Go template: it holds "{{" other than a GitHub Actions
// expression's "${{".
func isTemplate(src []byte) bool {
	for i := bytes.Index(src, []byte("{{")); i >= 0; {
		if i == 0 || src[i-1] != '$' {
			return true
		}
		j := bytes.Index(src[i+2:], []byte("{{"))
		if j < 0 {
			return false
		}
		i += 2 + j
	}
	return false
}

func extractYAML(src []byte) Facts {
	f := Facts{Lang: "yaml"}
	if isTemplate(src) {
		// A Helm or Go template: not valid YAML until rendered. Keep what the raw text shows.
		f.Lang = "yaml-template"
		names := helmNameRe.FindAllStringSubmatch(string(src), -1)
		for i, m := range helmKindRe.FindAllStringSubmatch(string(src), -1) {
			name := "?"
			if i < len(names) {
				name = strings.Trim(names[i][1], `"'`)
			}
			f.sym("k8s-object", m[1]+"/"+name, "")
		}
		for _, m := range helmImageRe.FindAllStringSubmatch(string(src), -1) {
			f.ref("image", stripDigest(strings.Trim(m[1], `"'`)))
		}
		f.normalize()
		return f
	}
	dec := yaml.NewDecoder(bytes.NewReader(src))
	for i := 0; ; i++ {
		var doc map[string]any
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			f.Errors = append(f.Errors, fmt.Sprintf("parse document %d: %s", i+1, firstLine(err)))
			break
		}
		if doc == nil {
			continue
		}
		yamlDoc(&f, doc, src)
	}
	f.normalize()
	return f
}

func yamlDoc(f *Facts, doc map[string]any, src []byte) {
	api, _ := doc["apiVersion"].(string)
	kind, _ := doc["kind"].(string)
	switch {
	case strings.HasPrefix(api, "skaffold/"):
		f.Lang = "skaffold"
		skaffold(f, doc)
	case strings.HasPrefix(api, "kustomize.config.k8s.io/") || kind == "Kustomization" || kind == "Component" && strings.Contains(api, "kustomize"):
		f.Lang = "kustomize"
		for _, key := range []string{"resources", "components", "bases", "patchesStrategicMerge", "crds"} {
			for _, r := range strList(doc[key]) {
				f.ref("resource", r)
			}
		}
		for _, p := range list(doc["patches"]) {
			m, ok := p.(map[string]any)
			if !ok {
				continue
			}
			if s, ok := m["path"].(string); ok {
				f.ref("resource", s)
			}
			// Inline patches are Kubernetes fragments: keep what they change (env vars, images).
			if s, ok := m["patch"].(string); ok {
				dec := yaml.NewDecoder(strings.NewReader(s))
				for {
					var pd map[string]any
					if err := dec.Decode(&pd); err != nil {
						break
					}
					kind, _ := pd["kind"].(string)
					meta, _ := pd["metadata"].(map[string]any)
					name, _ := meta["name"].(string)
					if kind == "" {
						continue
					}
					f.sym("k8s-patch", kind+"/"+name, "")
					spec, _ := pd["spec"].(map[string]any)
					podRefs(f, kind, spec)
				}
			}
		}
		for _, im := range list(doc["images"]) {
			if m, ok := im.(map[string]any); ok {
				if n, ok := m["name"].(string); ok {
					f.ref("image", n)
				}
			}
		}
	case api != "" && kind != "":
		f.Lang = "kubernetes"
		k8sObject(f, kind, doc)
	case kind == "" && doc["jobs"] != nil && doc["on"] != nil:
		// GitHub Actions workflow.
		f.Lang = "github-workflow"
		jobs, _ := doc["jobs"].(map[string]any)
		spans := jobSpans(src)
		for name, j := range jobs {
			sp := spans[name]
			f.symAt("workflow-job", name, "", sp[0])
			f.Symbols[len(f.Symbols)-1].End = sp[1]
			jm, _ := j.(map[string]any)
			for _, st := range list(jm["steps"]) {
				if sm, ok := st.(map[string]any); ok {
					if u, ok := sm["uses"].(string); ok {
						f.ref("action", u)
					}
				}
			}
			if u, ok := jm["uses"].(string); ok {
				f.ref("action", u)
			}
		}
	case doc["apiVersion"] != nil && doc["name"] != nil && doc["version"] != nil && doc["kind"] == nil:
		// Helm Chart.yaml
		f.Lang = "helm-chart"
		f.Name, _ = doc["name"].(string)
		for _, d := range list(doc["dependencies"]) {
			if m, ok := d.(map[string]any); ok {
				n, _ := m["name"].(string)
				v, _ := m["version"].(string)
				f.Deps = append(f.Deps, Dep{Name: n, Version: v})
			}
		}
	}
}

func k8sObject(f *Facts, kind string, doc map[string]any) {
	meta, _ := doc["metadata"].(map[string]any)
	name, _ := meta["name"].(string)
	if name == "" {
		name = "?"
	}
	f.sym("k8s-object", kind+"/"+name, "")
	spec, _ := doc["spec"].(map[string]any)
	switch kind {
	case "Service":
		for _, p := range list(spec["ports"]) {
			if m, ok := p.(map[string]any); ok {
				f.ref("port", fmt.Sprintf("%s:%v", name, m["port"]))
			}
		}
	case "List":
		for _, it := range list(doc["items"]) {
			if m, ok := it.(map[string]any); ok {
				k, _ := m["kind"].(string)
				if k != "" {
					k8sObject(f, k, m)
				}
			}
		}
	}
	podRefs(f, kind, spec)
}

// podRefs records the images, ports and env vars of a workload's containers, wherever its pod spec sits
// (Deployment, StatefulSet, Job, CronJob, Pod…).
func podRefs(f *Facts, kind string, spec map[string]any) {
	for _, pod := range podSpecs(kind, spec) {
		for _, key := range []string{"initContainers", "containers"} {
			for _, c := range list(pod[key]) {
				cm, ok := c.(map[string]any)
				if !ok {
					continue
				}
				if img, ok := cm["image"].(string); ok {
					f.ref("image", stripDigest(img))
				}
				for _, p := range list(cm["ports"]) {
					if pm, ok := p.(map[string]any); ok && pm["containerPort"] != nil {
						f.ref("port", fmt.Sprint(pm["containerPort"]))
					}
				}
				for _, e := range list(cm["env"]) {
					em, ok := e.(map[string]any)
					if !ok {
						continue
					}
					n, _ := em["name"].(string)
					if v, ok := em["value"]; ok {
						f.ref("env-set", fmt.Sprintf("%s=%v", n, v))
					} else if n != "" {
						f.ref("env-set", n+"=") // set from a secret or field ref
					}
				}
			}
		}
	}
}

func podSpecs(kind string, spec map[string]any) []map[string]any {
	if spec == nil {
		return nil
	}
	switch kind {
	case "Pod":
		return []map[string]any{spec}
	case "CronJob":
		jt, _ := spec["jobTemplate"].(map[string]any)
		js, _ := jt["spec"].(map[string]any)
		return podSpecs("Job", js)
	}
	tmpl, _ := spec["template"].(map[string]any)
	if ps, ok := tmpl["spec"].(map[string]any); ok {
		return []map[string]any{ps}
	}
	return nil
}

func skaffold(f *Facts, doc map[string]any) {
	meta, _ := doc["metadata"].(map[string]any)
	f.Name, _ = meta["name"].(string)
	build, _ := doc["build"].(map[string]any)
	for _, a := range list(build["artifacts"]) {
		am, ok := a.(map[string]any)
		if !ok {
			continue
		}
		img, _ := am["image"].(string)
		ctx, _ := am["context"].(string)
		if ctx == "" {
			ctx = "."
		}
		f.sym("build-artifact", img, ctx)
	}
	manifests, _ := doc["manifests"].(map[string]any)
	for _, key := range []string{"rawYaml", "kustomize"} {
		var paths []string
		switch v := manifests[key].(type) {
		case []any:
			paths = strList(v)
		case map[string]any:
			paths = strList(v["paths"])
		}
		for _, p := range paths {
			f.ref("resource", p)
		}
	}
}

func list(v any) []any {
	l, _ := v.([]any)
	return l
}

func strList(v any) []string {
	var out []string
	for _, x := range list(v) {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}
