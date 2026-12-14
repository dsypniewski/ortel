package facts

import (
	"go/ast"
	"go/token"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Declarations: the types, classes, functions and methods a source file defines, with their line span and the names
// each one calls or uses, so the viewer can show how a component is built down to its functions and how they
// connect. Generated files are skipped: their declarations are the contract's, which the contract file lists.
//
// A name in Symbol.Calls is one of:
//   - "F":        a plain call, construction or type use: F(…), new F(…), F{…}, a base class F
//   - "T.M":      a method called on the declaring type itself (receiver, self, this) or on a type by name (T.M(…))
//   - ".M":       a method called on something else, whose type isn't known
//   - "@imp.F":   F in an imported package or module (imp is the import path as written)
//
// Names are matched to declarations later, across files (internal/view); unmatched names are simply dropped there.

const maxCalls = 120

// setSpan records the last line and the calls of the symbol just added.
func (f *Facts) setSpan(end int, calls []string) {
	if len(f.Symbols) == 0 {
		return
	}
	s := &f.Symbols[len(f.Symbols)-1]
	s.End = end
	calls = sortedUnique(calls)
	if len(calls) > maxCalls {
		calls = calls[:maxCalls]
	}
	s.Calls = calls
}

// ---- Go ------------------------------------------------------------------------------------------------------

var goBuiltins = map[string]bool{
	"append": true, "cap": true, "clear": true, "close": true, "complex": true, "copy": true, "delete": true,
	"imag": true, "len": true, "make": true, "max": true, "min": true, "new": true, "panic": true, "print": true,
	"println": true, "real": true, "recover": true, "string": true, "int": true, "int32": true, "int64": true,
	"uint": true, "uint32": true, "uint64": true, "float32": true, "float64": true, "byte": true, "rune": true,
	"bool": true, "error": true, "any": true,
}

// goDecls records a Go file's top-level types, functions and methods, with what each one calls.
func goDecls(f *Facts, fset *token.FileSet, file *ast.File) {
	alias := map[string]string{} // package name in this file -> import path
	for _, im := range file.Imports {
		p, err := strconv.Unquote(im.Path.Value)
		if err != nil {
			continue
		}
		name := path.Base(p)
		if len(name) > 1 && name[0] == 'v' && strings.Trim(name[1:], "0123456789") == "" {
			name = path.Base(path.Dir(p)) // example.com/x/v2 is package x
		}
		name = strings.TrimPrefix(strings.ReplaceAll(name, "-", ""), "go")
		if im.Name != nil {
			name = im.Name.Name
		}
		if name != "_" && name != "." {
			alias[name] = p
		}
	}
	// ref turns X.Sel into a call name, given the receiver variable and its type (if in a method).
	ref := func(x, sel, recv, recvType string) string {
		switch {
		case recv != "" && x == recv:
			return recvType + "." + sel
		case alias[x] != "":
			return "@" + alias[x] + "." + sel
		default:
			return "." + sel
		}
	}
	typeRefs := func(e ast.Expr, out *[]string) {
		ast.Inspect(e, func(n ast.Node) bool {
			switch t := n.(type) {
			case *ast.Ident:
				if !goBuiltins[t.Name] {
					*out = append(*out, t.Name)
				}
			case *ast.SelectorExpr:
				if x, ok := t.X.(*ast.Ident); ok && alias[x.Name] != "" {
					*out = append(*out, "@"+alias[x.Name]+"."+t.Sel.Name)
				}
				return false
			}
			return true
		})
	}
	for _, d := range file.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			line, end := fset.Position(d.Pos()).Line, fset.Position(d.End()).Line
			recv, recvType := "", ""
			if d.Recv != nil && len(d.Recv.List) > 0 {
				recvType = recvName(d.Recv.List[0].Type)
				if len(d.Recv.List[0].Names) > 0 {
					recv = d.Recv.List[0].Names[0].Name
				}
				f.symAt("method", recvType+"."+d.Name.Name, "", line)
			} else {
				f.symAt("func", d.Name.Name, "", line)
			}
			var calls []string
			if d.Body != nil {
				ast.Inspect(d.Body, func(n ast.Node) bool {
					switch t := n.(type) {
					case *ast.CallExpr:
						if id, ok := t.Fun.(*ast.Ident); ok && !goBuiltins[id.Name] {
							calls = append(calls, id.Name)
						}
					case *ast.SelectorExpr:
						// Calls (x.M()), method values passed around (handler registration), package members.
						if x, ok := t.X.(*ast.Ident); ok {
							calls = append(calls, ref(x.Name, t.Sel.Name, recv, recvType))
						} else {
							calls = append(calls, "."+t.Sel.Name)
						}
					case *ast.CompositeLit:
						if t.Type != nil {
							typeRefs(t.Type, &calls)
						}
					}
					return true
				})
			}
			f.setSpan(end, calls)
		case *ast.GenDecl:
			if d.Tok != token.TYPE {
				continue
			}
			for _, s := range d.Specs {
				ts := s.(*ast.TypeSpec)
				line, end := fset.Position(ts.Pos()).Line, fset.Position(ts.End()).Line
				switch ts.Type.(type) {
				case *ast.InterfaceType:
					f.symAt("interface", ts.Name.Name, "", line)
				case *ast.StructType:
					f.symAt("type", ts.Name.Name, "struct", line)
				default:
					f.symAt("type", ts.Name.Name, "", line)
				}
				// A type uses the types of its fields (or the type it is defined as).
				var uses []string
				typeRefs(ts.Type, &uses)
				f.setSpan(end, slices.DeleteFunc(uses, func(u string) bool { return u == ts.Name.Name }))
			}
		}
	}
}

func recvName(e ast.Expr) string {
	switch t := e.(type) {
	case *ast.StarExpr:
		return recvName(t.X)
	case *ast.IndexExpr:
		return recvName(t.X)
	case *ast.IndexListExpr:
		return recvName(t.X)
	case *ast.Ident:
		return t.Name
	}
	return "?"
}

// ---- Calls in source text (the other languages) ----------------------------------------------------------------

var (
	callRe = regexp.MustCompile(`([A-Za-z_$][\w$]*(?:\s*\.\s*[A-Za-z_$][\w$]*)*)\s*\(`)
	// Words that look like calls but aren't, in any of the languages read here.
	notCalls = map[string]bool{
		"if": true, "for": true, "foreach": true, "while": true, "switch": true, "catch": true, "return": true,
		"new": true, "typeof": true, "sizeof": true, "nameof": true, "lock": true, "using": true, "await": true,
		"function": true, "super": true, "base": true, "this": true, "self": true, "elif": true, "and": true,
		"or": true, "not": true, "in": true, "print": true, "len": true, "str": true, "int": true, "float": true,
		"dict": true, "list": true, "set": true, "tuple": true, "range": true, "isinstance": true, "require": true,
		"import": true, "synchronized": true, "assert": true, "yield": true, "throw": true, "def": true,
		"class": true, "delete": true, "void": true, "else": true, "do": true, "with": true, "except": true,
		"lambda": true, "async": true, "get": true, "set_": true, "default": true, "case": true,
	}
)

// callsIn finds the calls in a piece of source. self names the receiver word (this, self) and owner the type the
// code belongs to; modules maps names bound by imports to the import they come from.
func callsIn(src, self, owner string, modules map[string]string) []string {
	var out []string
	for _, m := range callRe.FindAllStringSubmatch(src, -1) {
		parts := strings.Split(strings.ReplaceAll(m[1], " ", ""), ".")
		last := parts[len(parts)-1]
		if notCalls[last] && len(parts) == 1 {
			continue
		}
		switch {
		case len(parts) == 1:
			out = append(out, last)
		case (parts[0] == self || parts[0] == "this" || parts[0] == "self") && len(parts) == 2 && owner != "":
			out = append(out, owner+"."+last)
		case modules[parts[0]] != "" && len(parts) == 2:
			out = append(out, "@"+modules[parts[0]]+"."+last)
		case len(parts) == 2 && parts[0] != "" && parts[0][0] >= 'A' && parts[0][0] <= 'Z':
			out = append(out, parts[0]+"."+last) // Type.method(…): a static call, or a module-like object
		default:
			out = append(out, "."+last)
		}
	}
	return out
}

// spanText is the text of lines from..to (1-based, inclusive).
func spanText(lines []string, from, to int) string {
	if from < 1 {
		from = 1
	}
	if to > len(lines) {
		to = len(lines)
	}
	if from > to {
		return ""
	}
	return strings.Join(lines[from-1:to], "\n")
}

// ---- JavaScript and TypeScript ---------------------------------------------------------------------------------

var (
	jsFuncRe   = regexp.MustCompile(`^(?:export\s+)?(?:default\s+)?(?:async\s+)?function\s*\*?\s*([A-Za-z_$][\w$]*)\s*\(`)
	jsClassRe  = regexp.MustCompile(`^(?:export\s+)?(?:default\s+)?(?:abstract\s+)?class\s+([A-Za-z_$][\w$]*)(?:\s+extends\s+([A-Za-z_$][\w$.]*))?`)
	jsArrowRe  = regexp.MustCompile(`^(?:export\s+)?(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*(?::[^=]+)?=\s*(?:async\s+)?(?:function\b|\([^)]*\)\s*(?::[^=]+)?=>|[A-Za-z_$][\w$]*\s*=>)`)
	tsIfaceRe  = regexp.MustCompile(`^(?:export\s+)?(?:declare\s+)?interface\s+([A-Za-z_$][\w$]*)`)
	tsTypeRe   = regexp.MustCompile(`^(?:export\s+)?(?:declare\s+)?type\s+([A-Za-z_$][\w$]*)\s*(?:<[^=]*>)?\s*=`)
	jsBindRe   = regexp.MustCompile(`(?m)^\s*(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*=\s*require\(\s*['"]([^'"]+)['"]\s*\)`)
	jsImportAs = regexp.MustCompile(`(?m)^\s*import\s+(?:\*\s+as\s+)?([A-Za-z_$][\w$]*)\s+from\s+['"]([^'"]+)['"]`)
)

// jsDecls records top-level functions, classes, function-valued constants and (TypeScript) interfaces and types. A
// declaration runs until the next top-level declaration.
func jsDecls(f *Facts, src string) {
	lines := strings.Split(src, "\n")
	modules := map[string]string{}
	for _, m := range jsBindRe.FindAllStringSubmatch(src, -1) {
		modules[m[1]] = m[2]
	}
	for _, m := range jsImportAs.FindAllStringSubmatch(src, -1) {
		modules[m[1]] = m[2]
	}
	type decl struct {
		kind, name, base string
		line             int
	}
	var ds []decl
	for i, line := range lines {
		n := i + 1
		if m := jsFuncRe.FindStringSubmatch(line); m != nil {
			ds = append(ds, decl{"func", m[1], "", n})
		} else if m := jsClassRe.FindStringSubmatch(line); m != nil {
			ds = append(ds, decl{"class", m[1], m[2], n})
		} else if m := jsArrowRe.FindStringSubmatch(line); m != nil {
			ds = append(ds, decl{"func", m[1], "", n})
		} else if m := tsIfaceRe.FindStringSubmatch(line); m != nil {
			ds = append(ds, decl{"interface", m[1], "", n})
		} else if m := tsTypeRe.FindStringSubmatch(line); m != nil {
			ds = append(ds, decl{"type", m[1], "", n})
		}
	}
	for i, d := range ds {
		end := len(lines)
		if i+1 < len(ds) {
			end = ds[i+1].line - 1
		}
		for end > d.line && strings.TrimSpace(lines[end-1]) == "" {
			end--
		}
		f.symAt(d.kind, d.name, "", d.line)
		var calls []string
		if d.kind == "func" || d.kind == "class" {
			owner := ""
			if d.kind == "class" {
				owner = d.name
			}
			calls = callsIn(spanText(lines, d.line, end), "this", owner, modules)
			calls = slices.DeleteFunc(calls, func(c string) bool { return c == d.name })
		}
		if d.base != "" {
			calls = append(calls, d.base)
		}
		f.setSpan(end, calls)
	}
}

// ---- Python ----------------------------------------------------------------------------------------------------

var (
	pyClassRe   = regexp.MustCompile(`^(\s*)class\s+([A-Za-z_]\w*)\s*(?:\(([^)]*)\))?`)
	pyDefRe     = regexp.MustCompile(`^(\s*)(?:async\s+)?def\s+([A-Za-z_]\w*)\s*\(`)
	pyImportAs  = regexp.MustCompile(`(?m)^\s*import\s+([\w.]+)(?:\s+as\s+(\w+))?\s*$`)
	pyFromNames = regexp.MustCompile(`(?m)^\s*from\s+([\w.]+)\s+import\s+([\w, ]+)$`)
)

// pyDecls records classes, functions and methods, following indentation to know which class a def belongs to and
// where each one ends.
func pyDecls(f *Facts, src string) {
	lines := strings.Split(src, "\n")
	modules := map[string]string{}
	for _, m := range pyImportAs.FindAllStringSubmatch(src, -1) {
		name := m[1]
		if m[2] != "" {
			name = m[2]
		} else if i := strings.LastIndex(name, "."); i >= 0 {
			continue // import a.b binds a, used as a.b.f(): not worth resolving
		}
		modules[name] = m[1]
	}
	for _, m := range pyFromNames.FindAllStringSubmatch(src, -1) {
		for _, n := range strings.Split(m[2], ",") {
			n = strings.TrimSpace(n)
			if n != "" && n[0] >= 'a' && n[0] <= 'z' {
				modules[n] = m[1] + "." + n // from pkg import module (a module used as module.f())
			}
		}
	}
	indentOf := func(l string) int { return len(l) - len(strings.TrimLeft(l, " \t")) }
	blank := func(l string) bool { t := strings.TrimSpace(l); return t == "" || strings.HasPrefix(t, "#") }
	endOf := func(start, indent int) int {
		end := start
		for j := start; j < len(lines); j++ { // lines[j] is line j+1
			if blank(lines[j]) {
				continue
			}
			if indentOf(lines[j]) <= indent {
				break
			}
			end = j + 1
		}
		return end
	}
	type open struct {
		indent, body int // the class line's indentation, and its body's (-1 until the first body line)
		name         string
	}
	var classes []*open
	for i, line := range lines {
		n := i + 1
		if blank(line) {
			continue
		}
		indent := indentOf(line)
		for len(classes) > 0 && indent <= classes[len(classes)-1].indent {
			classes = classes[:len(classes)-1]
		}
		if len(classes) > 0 && classes[len(classes)-1].body < 0 {
			classes[len(classes)-1].body = indent
		}
		if m := pyClassRe.FindStringSubmatch(line); m != nil {
			f.symAt("class", m[2], "", n)
			var bases []string
			for _, b := range strings.Split(m[3], ",") {
				if b = strings.TrimSpace(b); b != "" && !strings.Contains(b, "=") {
					bases = append(bases, callsIn(b+"(", "", "", modules)...)
				}
			}
			f.setSpan(endOf(n, indent), bases)
			classes = append(classes, &open{indent, -1, m[2]})
		} else if m := pyDefRe.FindStringSubmatch(line); m != nil {
			owner := ""
			switch {
			case len(classes) > 0 && indent == classes[len(classes)-1].body:
				owner = classes[len(classes)-1].name
				f.symAt("method", owner+"."+m[2], "", n)
			case indent == 0:
				f.symAt("func", m[2], "", n)
			default:
				continue
			}
			end := endOf(n, indent)
			calls := callsIn(spanText(lines, n+1, end), "self", owner, modules)
			f.setSpan(end, calls)
		}
	}
}

// ---- Java and C# -----------------------------------------------------------------------------------------------

// braceRules describes a C-like language for braceDecls.
type braceRules struct {
	typeRe   *regexp.Regexp // group 1: keyword (class, interface…), group 2: name
	baseRe   *regexp.Regexp // group 1: the base types after the name
	methodRe *regexp.Regexp // group 1: name
}

var (
	javaRules = braceRules{
		typeRe:   regexp.MustCompile(`^\s*(?:@\w+(?:\([^)]*\))?\s+)*(?:(?:public|protected|private|static|final|abstract|sealed|non-sealed|strictfp)\s+)*(class|interface|enum|record|@interface)\s+(\w+)`),
		baseRe:   regexp.MustCompile(`(?:extends|implements)\s+([\w.<>, ]+?)\s*(?:\{|implements|$)`),
		methodRe: regexp.MustCompile(`^\s*(?:@\w+(?:\([^)]*\))?\s+)*(?:(?:public|protected|private|static|final|abstract|synchronized|native|default)\s+)*(?:<[^>]+>\s+)?[\w.<>\[\]?, ]+?\s+(\w+)\s*\([^;=]*$`),
	}
	csRules = braceRules{
		typeRe:   regexp.MustCompile(`^\s*(?:\[[^\]]*\]\s*)*(?:(?:public|private|protected|internal|static|sealed|abstract|partial|readonly|file|unsafe|new)\s+)*(class|interface|record|struct|enum)\s+(\w+)`),
		baseRe:   regexp.MustCompile(`\w\s*(?:<[^>]*>)?\s*(?:\([^)]*\))?\s*:\s*([\w.<>, ]+?)\s*(?:\{|where|$)`),
		methodRe: regexp.MustCompile(`^\s*(?:\[[^\]]*\]\s*)*(?:(?:public|private|protected|internal|static|async|override|virtual|sealed|abstract|extern|unsafe|new|partial)\s+)+[\w.<>\[\]?, ]+?\s+(\w+)\s*(?:<[^>]*>)?\s*\([^;=]*$`),
	}
	notMethods = map[string]bool{"if": true, "for": true, "foreach": true, "while": true, "switch": true, "catch": true, "return": true, "new": true, "using": true, "lock": true, "else": true, "synchronized": true}
	genericRe  = regexp.MustCompile(`<[^<>]*>`)
)

// braceDecls records types and methods in Java or C#, tracking brace depth to know which type a method is in and
// where each one ends. Methods count only directly inside a type body, which keeps local calls and lambdas out.
func braceDecls(f *Facts, src string, r braceRules) {
	type open struct {
		depth int
		name  string
		sym   int // index in f.Symbols
	}
	var types []open
	type method struct {
		depth, sym, line int
		owner            string
	}
	var cur *method // the method whose body is being read
	depth := 0
	pending := -1 // a symbol declared on this line whose body starts at the next "{"
	pendingType := ""
	lines := strings.Split(src, "\n")
	finish := func(sym, end int, calls []string) {
		s := &f.Symbols[sym]
		s.End = end
		calls = sortedUnique(calls)
		if len(calls) > maxCalls {
			calls = calls[:maxCalls]
		}
		s.Calls = calls
	}
	for i, line := range lines {
		n := i + 1
		code := stripLineComment(line)
		if cur == nil {
			if m := r.typeRe.FindStringSubmatch(code); m != nil {
				kind := "class"
				switch m[1] {
				case "interface", "@interface":
					kind = "interface"
				case "enum", "struct", "record":
					kind = "type"
				}
				f.symAt(kind, m[2], m[1], n)
				pending, pendingType = len(f.Symbols)-1, m[2]
				if b := r.baseRe.FindStringSubmatch(code); b != nil {
					var bases []string
					for _, x := range strings.Split(genericRe.ReplaceAllString(b[1], ""), ",") {
						if x = strings.TrimSpace(x); x != "" {
							bases = append(bases, x[strings.LastIndex(x, ".")+1:])
						}
					}
					f.Symbols[pending].Calls = bases
				}
			} else if len(types) > 0 && depth == types[len(types)-1].depth+1 {
				if m := r.methodRe.FindStringSubmatch(code); m != nil && !notMethods[m[1]] {
					owner := types[len(types)-1].name
					f.symAt("method", owner+"."+m[1], "", n)
					cur = &method{depth: depth, sym: len(f.Symbols) - 1, line: n, owner: owner}
				}
			}
		}
		for _, c := range code {
			switch c {
			case '{':
				if pending >= 0 && pendingType != "" {
					types = append(types, open{depth, pendingType, pending})
					pending, pendingType = -1, ""
				}
				depth++
			case '}':
				depth--
				if cur != nil && depth == cur.depth {
					finish(cur.sym, n, callsIn(spanText(lines, cur.line, n), "this", cur.owner, nil))
					cur = nil
				}
				for len(types) > 0 && depth <= types[len(types)-1].depth {
					t := types[len(types)-1]
					f.Symbols[t.sym].End = n
					types = types[:len(types)-1]
				}
			case ';':
				// An abstract or interface method ends at its semicolon.
				if cur != nil && depth == cur.depth {
					finish(cur.sym, n, nil)
					cur = nil
				}
			}
		}
	}
	if cur != nil {
		finish(cur.sym, len(lines), callsIn(spanText(lines, cur.line, len(lines)), "this", cur.owner, nil))
	}
	for _, t := range types {
		f.Symbols[t.sym].End = len(lines)
	}
	// Methods don't call themselves through their own name in a way worth drawing.
	for i := range f.Symbols {
		s := &f.Symbols[i]
		if s.Kind == "method" {
			s.Calls = slices.DeleteFunc(s.Calls, func(c string) bool { return c == s.Name || c == s.Name[strings.Index(s.Name, ".")+1:] })
		}
	}
}

// stripLineComment drops a // comment and the contents of string literals, so braces in them aren't counted.
func stripLineComment(line string) string {
	var b strings.Builder
	in := byte(0)
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case in != 0:
			if c == '\\' {
				i++
			} else if c == in {
				in = 0
				b.WriteByte(c)
			}
		case c == '"' || c == '\'':
			in = c
			b.WriteByte(c)
		case c == '/' && i+1 < len(line) && line[i+1] == '/':
			return b.String()
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}
