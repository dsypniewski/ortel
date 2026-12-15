package facts

import (
	"cmp"
	"go/ast"
	"go/token"
	"regexp"
	"strings"
)

// Declarations: the types, classes, functions and methods a source file defines, with the lines each one spans, so
// the viewer can show how a component is built down to its functions. Generated files are skipped: their
// declarations are the contract's, which the contract file lists. What calls what is not worked out here: it comes
// from compiler-based indexers (`ortel index`, internal/index), never from matching names.

// setEnd records the last line of the symbol just added.
func (f *Facts) setEnd(end int) {
	if len(f.Symbols) > 0 {
		f.Symbols[len(f.Symbols)-1].End = end
	}
}

// ---- Go ------------------------------------------------------------------------------------------------------

// goDecls records a Go file's top-level types, functions and methods.
func goDecls(f *Facts, fset *token.FileSet, file *ast.File) {
	for _, d := range file.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			line, end := fset.Position(d.Pos()).Line, fset.Position(d.End()).Line
			if d.Recv != nil && len(d.Recv.List) > 0 {
				f.symAt("method", recvName(d.Recv.List[0].Type)+"."+d.Name.Name, "", line)
			} else {
				f.symAt("func", d.Name.Name, "", line)
			}
			f.setEnd(end)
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
				f.setEnd(end)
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

// ---- JavaScript and TypeScript ---------------------------------------------------------------------------------

var (
	jsFuncRe  = regexp.MustCompile(`^(?:export\s+)?(?:default\s+)?(?:async\s+)?function\s*\*?\s*([A-Za-z_$][\w$]*)\s*\(`)
	jsClassRe = regexp.MustCompile(`^(?:export\s+)?(?:default\s+)?(?:abstract\s+)?class\s+([A-Za-z_$][\w$]*)`)
	jsArrowRe = regexp.MustCompile(`^(?:export\s+)?(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*(?::[^=]+)?=\s*(?:async\s+)?(?:function\b|\([^)]*\)\s*(?::[^=]+)?=>|[A-Za-z_$][\w$]*\s*=>)`)
	tsIfaceRe = regexp.MustCompile(`^(?:export\s+)?(?:declare\s+)?interface\s+([A-Za-z_$][\w$]*)`)
	tsTypeRe  = regexp.MustCompile(`^(?:export\s+)?(?:declare\s+)?type\s+([A-Za-z_$][\w$]*)\s*(?:<[^=]*>)?\s*=`)
)

// jsCode blanks out comments and the contents of strings and template literals, line by line, so braces and
// keywords in them aren't read as code. Quotes stay, so a line keeps its shape.
func jsCode(src string) []string {
	lines := strings.Split(src, "\n")
	out := make([]string, len(lines))
	in := byte(0) // ', ", ` or '*' for a block comment, carried across lines for ` and *
	for i, line := range lines {
		var b strings.Builder
		for j := 0; j < len(line); j++ {
			c := line[j]
			switch {
			case in == '*':
				if c == '*' && j+1 < len(line) && line[j+1] == '/' {
					in = 0
					j++
				}
			case in != 0:
				if c == '\\' {
					j++
				} else if c == in {
					in = 0
					b.WriteByte(c)
				}
			case c == '/' && j+1 < len(line) && line[j+1] == '/':
				j = len(line)
			case c == '/' && j+1 < len(line) && line[j+1] == '*':
				in = '*'
				j++
			case c == '"' || c == '\'' || c == '`':
				in = c
				b.WriteByte(c)
			default:
				b.WriteByte(c)
			}
		}
		if in == '"' || in == '\'' {
			in = 0 // an unclosed quote doesn't run past its line
		}
		out[i] = b.String()
	}
	return out
}

// braceEnd is the line (1-based) where the statement starting on line start (1-based) ends: where its braces
// close, or its line when it opens none and ends there.
func braceEnd(code []string, start int) int {
	depth, opened := 0, false
	for i := start - 1; i < len(code); i++ {
		for _, c := range code[i] {
			switch c {
			case '{':
				depth++
				opened = true
			case '}':
				depth--
			}
		}
		if opened && depth <= 0 {
			return i + 1
		}
		if t := strings.TrimSpace(code[i]); !opened && t != "" && !strings.HasSuffix(t, "=>") && !strings.ContainsAny(t[len(t)-1:], "=(,+-*/|&?:<") {
			return i + 1
		}
	}
	return len(code)
}

var (
	jsMethodRe   = regexp.MustCompile(`^\s*(?:(?:static|async|get|set|public|private|protected|readonly|override)\s+)*\*?\s*(#?[A-Za-z_$][\w$]*)\s*\([^)]*\)?\s*(?::[^{]*)?\{?\s*$`)
	jsImportLn   = regexp.MustCompile(`^\s*(?:import\s|export\s+(?:\*|\{[^}]*\})\s+from\s|['"]['"]\s*;?\s*$|(?:const|let|var)\s+[\w${}\s,:]+=\s*require\(\s*['"][^'"]*['"]\s*\)\s*;?\s*$|(?:module\.)?exports(?:\.[\w$]+)?\s*=\s*[\w$.]+\s*;?\s*$)`)
	jsExportFnRe = regexp.MustCompile(`^(?:module\.)?exports(?:\.([A-Za-z_$][\w$]*))?\s*=\s*(?:async\s+)?(?:function\s*\*?\s*([A-Za-z_$][\w$]*)?\s*\(|\([^)]*\)\s*=>|[A-Za-z_$][\w$]*\s*=>)`)
	jsNotMethod  = map[string]bool{"if": true, "for": true, "while": true, "switch": true, "catch": true, "function": true, "return": true, "with": true}
)

// jsDecls records top-level functions, classes (with their methods), function-valued constants and (TypeScript)
// interfaces and types, each ending where its braces close, plus the code that runs when the file loads
// ("(top level)": from the first to the last statement outside those declarations that isn't an import or export).
func jsDecls(f *Facts, src string) {
	code := jsCode(src)
	inDecl := make([]bool, len(code)+2)
	depth := 0
	for i := 0; i < len(code); i++ {
		n := i + 1
		line := code[i]
		if depth == 0 {
			kind, name := "", ""
			if m := jsFuncRe.FindStringSubmatch(line); m != nil {
				kind, name = "func", m[1]
			} else if m := jsClassRe.FindStringSubmatch(line); m != nil {
				kind, name = "class", m[1]
			} else if m := jsArrowRe.FindStringSubmatch(line); m != nil {
				kind, name = "func", m[1]
			} else if m := jsExportFnRe.FindStringSubmatch(line); m != nil {
				kind, name = "func", cmp.Or(m[2], m[1], "exports") // module.exports = function charge (…)
			} else if m := tsIfaceRe.FindStringSubmatch(line); m != nil {
				kind, name = "interface", m[1]
			} else if m := tsTypeRe.FindStringSubmatch(line); m != nil {
				kind, name = "type", m[1]
			}
			if kind != "" {
				end := braceEnd(code, n)
				f.symAt(kind, name, "", n)
				f.setEnd(end)
				for j := n; j <= end; j++ {
					inDecl[j] = true
				}
				if kind == "class" {
					jsMethods(f, code, name, n, end)
				}
				i = end - 1
				continue
			}
		}
		for _, c := range line {
			switch c {
			case '{', '(', '[':
				depth++
			case '}', ')', ']':
				depth = max(0, depth-1)
			}
		}
	}
	first, last := 0, 0
	for i, line := range code {
		n := i + 1
		t := strings.TrimSpace(line)
		if inDecl[n] || t == "" || t == ";" {
			continue
		}
		if jsImportLn.MatchString(line) || strings.HasPrefix(t, "#!") {
			continue // imports and exports, wherever they are, aren't code that does something
		}
		if first == 0 {
			first = n
		}
		last = n
	}
	if first > 0 {
		f.symAt("module", "(top level)", "", first)
		f.setEnd(last)
	}
}

// jsMethods records the methods directly inside a class body that runs from line start to end.
func jsMethods(f *Facts, code []string, class string, start, end int) {
	depth := 0
	for i := start - 1; i < end && i < len(code); i++ {
		n := i + 1
		if depth == 1 && n > start {
			if m := jsMethodRe.FindStringSubmatch(code[i]); m != nil && !jsNotMethod[m[1]] {
				detail := ""
				if m[1] == "constructor" {
					detail = "constructor"
				}
				mEnd := min(braceEnd(code, n), end)
				f.symAt("method", class+"."+m[1], detail, n)
				f.setEnd(mEnd)
				// Skip the method's body; braceEnd balanced it, so the class depth is unchanged.
				i = mEnd - 1
				continue
			}
		}
		for _, c := range code[i] {
			switch c {
			case '{':
				depth++
			case '}':
				depth--
			}
		}
	}
}

// jsHandlers records the functions a Node gRPC server binds to each rpc: server.addService(X.Service.service,
// {getCart: getCartHandler, convert, charge: Server.ChargeHandler.bind(this)}) gives Service.getCart=getCartHandler,
// Service.convert=convert and Service.charge=ChargeHandler, each on the line of its entry.
func jsHandlers(f *Facts, src string) {
	code := strings.Join(jsCode(src), "\n")
	for _, ix := range jsAddSvcRe.FindAllStringSubmatchIndex(code, -1) {
		svc := code[ix[2]:ix[3]]
		rest := code[ix[1]:]
		open := strings.IndexByte(rest, '{')
		if open < 0 || strings.TrimSpace(strings.Trim(rest[:open], " \t\n,")) != "" {
			continue
		}
		base := ix[1] + open + 1
		depth, from := 0, base
		entry := func(to int) {
			e := code[from:to]
			lead := len(e) - len(strings.TrimLeft(e, " \t\n"))
			e = strings.TrimSpace(e)
			if e == "" {
				return
			}
			line := 1 + strings.Count(code[:from+lead], "\n")
			key, val, ok := strings.Cut(e, ":")
			key = strings.Trim(strings.TrimSpace(key), `'"`)
			if !ok {
				val = key
			}
			if m := jsHandlerRe.FindStringSubmatch(strings.TrimSpace(val)); m != nil && key != "" {
				f.refAt("grpc-handler", svc+"."+key+"="+m[1], line)
			}
		}
		for i := base; i < len(code); i++ {
			switch code[i] {
			case '{', '(', '[':
				depth++
			case ')', ']':
				depth--
			case '}':
				if depth == 0 {
					entry(i)
					i = len(code)
					continue
				}
				depth--
			case ',':
				if depth == 0 {
					entry(i)
					from = i + 1
				}
			}
		}
	}
}

// jsHandlerRe takes the function a handler expression names: its last identifier, before any .bind(…).
var jsHandlerRe = regexp.MustCompile(`([A-Za-z_$][\w$]*)\s*(?:\.bind\s*\([^)]*\))?$`)

// ---- Python ----------------------------------------------------------------------------------------------------

var (
	pyClassRe = regexp.MustCompile(`^(\s*)class\s+([A-Za-z_]\w*)`)
	pyDefRe   = regexp.MustCompile(`^(\s*)(?:async\s+)?def\s+([A-Za-z_]\w*)\s*\(`)
)

// pyDecls records classes, functions and methods, following indentation to know which class a def belongs to and
// where each one ends.
func pyDecls(f *Facts, src string) {
	lines := strings.Split(src, "\n")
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
			f.setEnd(endOf(n, indent))
			classes = append(classes, &open{indent, -1, m[2]})
		} else if m := pyDefRe.FindStringSubmatch(line); m != nil {
			switch {
			case len(classes) > 0 && indent == classes[len(classes)-1].body:
				f.symAt("method", classes[len(classes)-1].name+"."+m[2], "", n)
			case indent == 0:
				f.symAt("func", m[2], "", n)
			default:
				continue
			}
			f.setEnd(endOf(n, indent))
		}
	}
	pyTopLevel(f, lines, endOf, blank)
}

var pyImportLn = regexp.MustCompile(`^(?:import|from)\s`)

// pyTopLevel records the code that runs when the file loads: the if __name__ == "__main__": block as "__main__",
// and the other statements outside the file's classes and functions, from the first to the last that isn't an
// import, as "(top level)".
func pyTopLevel(f *Facts, lines []string, endOf func(int, int) int, blank func(string) bool) {
	taken := make([]bool, len(lines)+2) // lines inside a top-level class or function, or the main block
	for _, s := range f.Symbols {
		if (s.Kind == "class" || s.Kind == "func") && s.End > 0 && !strings.HasPrefix(lines[s.Line-1], " ") && !strings.HasPrefix(lines[s.Line-1], "\t") {
			for j := s.Line; j <= s.End; j++ {
				taken[j] = true
			}
			// Decorators sit just above.
			for j := s.Line - 1; j >= 1 && strings.HasPrefix(strings.TrimSpace(lines[j-1]), "@"); j-- {
				taken[j] = true
			}
		}
	}
	for i, line := range lines {
		if pyMainLn.MatchString(line) {
			n := i + 1
			end := endOf(n, 0)
			f.symAt("module", "__main__", "", n)
			f.setEnd(end)
			for j := n; j <= end; j++ {
				taken[j] = true
			}
		}
	}
	first, last, quote := 0, 0, ""
	for i, line := range lines {
		n := i + 1
		t := strings.TrimSpace(line)
		if quote != "" { // inside a string statement (a docstring)
			if strings.Contains(t, quote) {
				quote = ""
			}
			continue
		}
		if taken[n] || blank(line) {
			continue
		}
		if pyImportLn.MatchString(line) || strings.HasPrefix(t, "__all__") {
			continue // imports, wherever they are, aren't code that does something
		}
		if q := t[:min(3, len(t))]; (q == `"""` || q == "'''") && !strings.HasPrefix(line, " ") {
			if !strings.Contains(t[3:], q) {
				quote = q
			}
			continue
		}
		if first == 0 {
			first = n
		}
		last = n
	}
	if first > 0 {
		f.symAt("module", "(top level)", "", first)
		f.setEnd(last)
	}
}

var pyMainLn = regexp.MustCompile(`^if\s+__name__\s*==\s*['"]__main__['"]\s*:`)

// ---- Java and C# -----------------------------------------------------------------------------------------------

// braceRules describes a C-like language for braceDecls.
type braceRules struct {
	typeRe   *regexp.Regexp // group 1: keyword (class, interface…), group 2: name
	methodRe *regexp.Regexp // group 1: name
}

var (
	javaRules = braceRules{
		typeRe:   regexp.MustCompile(`^\s*(?:@\w+(?:\([^)]*\))?\s+)*(?:(?:public|protected|private|static|final|abstract|sealed|non-sealed|strictfp)\s+)*(class|interface|enum|record|@interface)\s+(\w+)`),
		methodRe: regexp.MustCompile(`^\s*(?:@\w+(?:\([^)]*\))?\s+)*(?:(?:public|protected|private|static|final|abstract|synchronized|native|default)\s+)*(?:<[^>]+>\s+)?[\w.<>\[\]?, ]+?\s+(\w+)\s*\([^;=]*$`),
	}
	csRules = braceRules{
		typeRe:   regexp.MustCompile(`^\s*(?:\[[^\]]*\]\s*)*(?:(?:public|private|protected|internal|static|sealed|abstract|partial|readonly|file|unsafe|new)\s+)*(class|interface|record|struct|enum)\s+(\w+)`),
		methodRe: regexp.MustCompile(`^\s*(?:\[[^\]]*\]\s*)*(?:(?:public|private|protected|internal|static|async|override|virtual|sealed|abstract|extern|unsafe|new|partial)\s+)+[\w.<>\[\]?, ]+?\s+(\w+)\s*(?:<[^>]*>)?\s*\([^;=]*$`),
	}
	// ctorRe matches a Java or C# constructor: modifiers, then the type's own name and its parameters.
	ctorRe     = regexp.MustCompile(`^\s*(?:(?:\[[^\]]*\]|@\w+(?:\([^)]*\))?)\s*)*(?:(?:public|private|protected|internal|static)\s+)*(\w+)\s*\([^;=]*$`)
	notMethods = map[string]bool{"if": true, "for": true, "foreach": true, "while": true, "switch": true, "catch": true, "return": true, "new": true, "using": true, "lock": true, "else": true, "synchronized": true}
)

// braceDecls records types and methods in Java or C#, tracking brace depth to know which type a method is in and
// where each one ends. Methods count only directly inside a type body, which keeps lambdas and local functions out.
// testAttrRe matches the attributes and annotations that make a method a test: xUnit, NUnit and MSTest in C#,
// JUnit 4 and 5 in Java.
var testAttrRe = regexp.MustCompile(`^(?:\[\s*(?:Fact|Theory|Test|TestCase|TestCaseSource|TestMethod|DataTestMethod)\b|@(?:Test|ParameterizedTest|RepeatedTest|TestFactory|TestTemplate)\b)`)

func braceDecls(f *Facts, src string, r braceRules) {
	type open struct {
		depth int
		name  string
		sym   int // index in f.Symbols
	}
	var types []open
	type method struct{ depth, sym int }
	var cur *method // the method whose body is being read
	depth := 0
	pending := -1 // a symbol declared on this line whose body starts at the next "{"
	pendingType := ""
	lines := strings.Split(src, "\n")
	testAttr := false // a test attribute or annotation stands before the next declaration
	for i, line := range lines {
		n := i + 1
		code := stripLineComment(line)
		if cur == nil {
			if t := strings.TrimSpace(code); testAttrRe.MatchString(t) {
				testAttr = true
			} else if t != "" && t[0] != '[' && t[0] != '@' && !r.methodRe.MatchString(code) {
				testAttr = false
			}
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
			} else if len(types) > 0 && depth == types[len(types)-1].depth+1 {
				t := types[len(types)-1].name
				if m := ctorRe.FindStringSubmatch(code); m != nil && m[1] == t {
					f.symAt("method", t+"."+t, "constructor", n)
					cur = &method{depth: depth, sym: len(f.Symbols) - 1}
				} else if m := r.methodRe.FindStringSubmatch(code); m != nil && !notMethods[m[1]] {
					detail := ""
					if testAttr {
						detail = "test" // [Fact], [Test], @Test…: a test the runner finds
					}
					f.symAt("method", types[len(types)-1].name+"."+m[1], detail, n)
					testAttr = false
					cur = &method{depth: depth, sym: len(f.Symbols) - 1}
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
					f.Symbols[cur.sym].End = n
					cur = nil
				}
				for len(types) > 0 && depth <= types[len(types)-1].depth {
					f.Symbols[types[len(types)-1].sym].End = n
					types = types[:len(types)-1]
				}
			case ';':
				// An abstract or interface method ends at its semicolon.
				if cur != nil && depth == cur.depth {
					f.Symbols[cur.sym].End = n
					cur = nil
				}
			}
		}
	}
	if cur != nil {
		f.Symbols[cur.sym].End = len(lines)
	}
	for _, t := range types {
		f.Symbols[t.sym].End = len(lines)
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
