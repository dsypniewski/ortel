package facts

import (
	"go/ast"
	"go/token"
	"regexp"
	"strings"
)

// Declarations: the types, classes, functions and methods a source file defines, with their line, so the viewer can
// show how a component is built down to its files. Generated files are skipped: their declarations are the
// contract's, which the contract file already lists.

// goDecls records a Go file's top-level types, functions and methods.
func goDecls(f *Facts, fset *token.FileSet, file *ast.File) {
	for _, d := range file.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			line := fset.Position(d.Pos()).Line
			if d.Recv != nil && len(d.Recv.List) > 0 {
				f.symAt("method", recvName(d.Recv.List[0].Type)+"."+d.Name.Name, "", line)
			} else {
				f.symAt("func", d.Name.Name, "", line)
			}
		case *ast.GenDecl:
			if d.Tok != token.TYPE {
				continue
			}
			for _, s := range d.Specs {
				ts := s.(*ast.TypeSpec)
				line := fset.Position(ts.Pos()).Line
				switch ts.Type.(type) {
				case *ast.InterfaceType:
					f.symAt("interface", ts.Name.Name, "", line)
				case *ast.StructType:
					f.symAt("type", ts.Name.Name, "struct", line)
				default:
					f.symAt("type", ts.Name.Name, "", line)
				}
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

var (
	jsFuncRe  = regexp.MustCompile(`^(?:export\s+)?(?:default\s+)?(?:async\s+)?function\s*\*?\s*([A-Za-z_$][\w$]*)\s*\(`)
	jsClassRe = regexp.MustCompile(`^(?:export\s+)?(?:default\s+)?(?:abstract\s+)?class\s+([A-Za-z_$][\w$]*)`)
	jsArrowRe = regexp.MustCompile(`^(?:export\s+)?(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*(?::[^=]+)?=\s*(?:async\s+)?(?:function\b|\([^)]*\)\s*(?::[^=]+)?=>|[A-Za-z_$][\w$]*\s*=>)`)
	tsIfaceRe = regexp.MustCompile(`^(?:export\s+)?(?:declare\s+)?interface\s+([A-Za-z_$][\w$]*)`)
	tsTypeRe  = regexp.MustCompile(`^(?:export\s+)?(?:declare\s+)?type\s+([A-Za-z_$][\w$]*)\s*(?:<[^=]*>)?\s*=`)
)

// jsDecls records top-level functions, classes, function-valued constants and (TypeScript) interfaces and types.
func jsDecls(f *Facts, src string) {
	for i, line := range strings.Split(src, "\n") {
		n := i + 1
		if m := jsFuncRe.FindStringSubmatch(line); m != nil {
			f.symAt("func", m[1], "", n)
		} else if m := jsClassRe.FindStringSubmatch(line); m != nil {
			f.symAt("class", m[1], "", n)
		} else if m := jsArrowRe.FindStringSubmatch(line); m != nil {
			f.symAt("func", m[1], "", n)
		} else if m := tsIfaceRe.FindStringSubmatch(line); m != nil {
			f.symAt("interface", m[1], "", n)
		} else if m := tsTypeRe.FindStringSubmatch(line); m != nil {
			f.symAt("type", m[1], "", n)
		}
	}
}

var (
	pyClassRe = regexp.MustCompile(`^(\s*)class\s+([A-Za-z_]\w*)`)
	pyDefRe   = regexp.MustCompile(`^(\s*)(?:async\s+)?def\s+([A-Za-z_]\w*)\s*\(`)
)

// pyDecls records classes, functions and methods, following indentation to know which class a def belongs to.
func pyDecls(f *Facts, src string) {
	type open struct {
		indent, body int // the class line's indentation, and its body's (-1 until the first body line)
		name         string
	}
	var classes []*open
	for i, line := range strings.Split(src, "\n") {
		n := i + 1
		if strings.TrimSpace(line) == "" || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		indent := len(line) - len(strings.TrimLeft(line, " \t"))
		for len(classes) > 0 && indent <= classes[len(classes)-1].indent {
			classes = classes[:len(classes)-1]
		}
		if len(classes) > 0 && classes[len(classes)-1].body < 0 {
			classes[len(classes)-1].body = indent
		}
		if m := pyClassRe.FindStringSubmatch(line); m != nil {
			f.symAt("class", m[2], "", n)
			classes = append(classes, &open{indent, -1, m[2]})
		} else if m := pyDefRe.FindStringSubmatch(line); m != nil {
			switch {
			case len(classes) > 0 && indent == classes[len(classes)-1].body:
				f.symAt("method", classes[len(classes)-1].name+"."+m[2], "", n)
			case indent == 0:
				f.symAt("func", m[2], "", n)
			}
		}
	}
}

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
	notMethods = map[string]bool{"if": true, "for": true, "foreach": true, "while": true, "switch": true, "catch": true, "return": true, "new": true, "using": true, "lock": true, "else": true, "synchronized": true}
)

// braceDecls records types and methods in Java or C#, tracking brace depth to know which type a method is in.
// Methods count only directly inside a type body, which keeps local calls and lambdas out.
func braceDecls(f *Facts, src string, r braceRules) {
	type open struct {
		depth int
		name  string
	}
	var types []open
	depth := 0
	pending := "" // a type declared on this line whose body starts at the next "{"
	for i, line := range strings.Split(src, "\n") {
		n := i + 1
		code := stripLineComment(line)
		if m := r.typeRe.FindStringSubmatch(code); m != nil {
			kind := "class"
			switch m[1] {
			case "interface", "@interface":
				kind = "interface"
			case "enum", "struct", "record":
				kind = "type"
			}
			f.symAt(kind, m[2], m[1], n)
			pending = m[2]
		} else if len(types) > 0 && depth == types[len(types)-1].depth+1 {
			if m := r.methodRe.FindStringSubmatch(code); m != nil && !notMethods[m[1]] {
				f.symAt("method", types[len(types)-1].name+"."+m[1], "", n)
			}
		}
		for _, c := range code {
			switch c {
			case '{':
				if pending != "" {
					types = append(types, open{depth, pending})
					pending = ""
				}
				depth++
			case '}':
				depth--
				for len(types) > 0 && depth <= types[len(types)-1].depth {
					types = types[:len(types)-1]
				}
			}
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
