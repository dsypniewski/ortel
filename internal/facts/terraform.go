package facts

import (
	"regexp"
	"strings"
)

var terraformExtractor = &Extractor{
	ID: "terraform", Version: 2,
	Match:   func(p string) bool { return ext(p) == ".tf" },
	Extract: extractTerraform,
}

var (
	tfBlockRe  = regexp.MustCompile(`^(resource|data)\s+"([^"]+)"\s+"([^"]+)"\s*\{`)
	tfNamedRe  = regexp.MustCompile(`^(module|provider|variable|output)\s+"([^"]+)"\s*\{`)
	tfAttrRe   = regexp.MustCompile(`^\s*(source|version)\s*=\s*"([^"]*)"`)
	tfReqProvR = regexp.MustCompile(`^\s*([A-Za-z0-9_-]+)\s*=\s*\{`)
)

// extractTerraform reads top-level blocks of a .tf file with a brace-counting line scanner: resources, data
// sources, modules (with their source), providers, variables, outputs, and required_providers as dependencies.
// Each block's symbol carries its first and last lines.
func extractTerraform(src []byte) Facts {
	f := Facts{Lang: "terraform"}
	lines := strings.Split(stripHCLComments(string(src)), "\n")
	depth := 0
	var top string      // kind of the open top-level block
	var topName string  // its name (module name)
	var inReqProv bool  // inside terraform { required_providers { … } }
	var provName string // inside one required provider entry
	var prov Dep
	open := -1 // the symbol of the open top-level block, if any
	for n, line := range lines {
		t := strings.TrimSpace(line)
		if depth == 0 {
			if m := tfBlockRe.FindStringSubmatch(t); m != nil {
				kind := "tf-resource"
				if m[1] == "data" {
					kind = "tf-data"
				}
				f.symAt(kind, m[2]+"."+m[3], "", n+1)
				top, topName, open = m[1], m[3], len(f.Symbols)-1
			} else if m := tfNamedRe.FindStringSubmatch(t); m != nil {
				f.symAt("tf-"+m[1], m[2], "", n+1)
				top, topName, open = m[1], m[2], len(f.Symbols)-1
			} else if strings.HasPrefix(t, "terraform") && strings.HasSuffix(t, "{") {
				top, topName = "terraform", ""
			} else {
				top, topName = "", ""
			}
		}
		switch {
		case top == "module" && depth == 1:
			if m := tfAttrRe.FindStringSubmatch(line); m != nil && m[1] == "source" {
				f.ref("module-source", m[2])
				// Record the source on the module symbol too, so a reader sees what it instantiates.
				for i := range f.Symbols {
					if f.Symbols[i].Kind == "tf-module" && f.Symbols[i].Name == topName {
						f.Symbols[i].Detail = m[2]
					}
				}
			}
		case top == "terraform" && depth == 1 && strings.HasPrefix(t, "required_providers"):
			inReqProv = true
		case inReqProv && depth == 2:
			if m := tfReqProvR.FindStringSubmatch(line); m != nil {
				provName, prov = m[1], Dep{Name: m[1], Scope: "provider"}
			}
		case inReqProv && depth == 3 && provName != "":
			if m := tfAttrRe.FindStringSubmatch(line); m != nil {
				if m[1] == "source" {
					prov.Name = m[2]
				} else {
					prov.Version = m[2]
				}
			}
		case top == "terraform" && depth == 1:
			if m := tfAttrRe.FindStringSubmatch(line); m == nil && strings.HasPrefix(t, "required_version") {
				if _, v, ok := strings.Cut(t, "="); ok {
					f.Deps = append(f.Deps, Dep{Name: "terraform", Version: strings.Trim(strings.TrimSpace(v), `"`), Scope: "build"})
				}
			}
		}
		depth += strings.Count(line, "{") - strings.Count(line, "}")
		if depth < 0 {
			depth = 0
		}
		if depth == 0 && open >= 0 {
			f.Symbols[open].End = n + 1
			open = -1
		}
		if inReqProv && provName != "" && depth <= 2 {
			f.Deps = append(f.Deps, prov)
			provName = ""
		}
		if inReqProv && depth <= 1 {
			inReqProv = false
		}
	}
	f.normalize()
	return f
}

// stripHCLComments removes #, // and /* */ comments, leaving strings alone (well enough for facts).
func stripHCLComments(s string) string {
	var b strings.Builder
	inStr := false
	for i := 0; i < len(s); i++ {
		c := s[i]
		if inStr {
			b.WriteByte(c)
			if c == '\\' && i+1 < len(s) {
				i++
				b.WriteByte(s[i])
			} else if c == '"' {
				inStr = false
			}
			continue
		}
		switch {
		case c == '"':
			inStr = true
			b.WriteByte(c)
		case c == '#' || c == '/' && i+1 < len(s) && s[i+1] == '/':
			for i < len(s) && s[i] != '\n' {
				i++
			}
			b.WriteByte('\n')
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			end := strings.Index(s[i+2:], "*/")
			if end < 0 {
				return b.String()
			}
			b.WriteString(strings.Repeat("\n", strings.Count(s[i:i+2+end], "\n")))
			i += end + 3
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}
