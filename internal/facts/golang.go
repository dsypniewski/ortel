package facts

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"strconv"
	"strings"
)

var goExtractor = &Extractor{
	ID: "go", Version: 9,
	Match:   func(p string) bool { return ext(p) == ".go" },
	Extract: extractGo,
}

var goGeneratedRe = regexp.MustCompile(`(?m)^// Code generated .* DO NOT EDIT\.$`)

func extractGo(src []byte) Facts {
	f := Facts{Lang: "go"}
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "", src, parser.ParseComments|parser.SkipObjectResolution)
	if file == nil {
		f.Errors = append(f.Errors, "parse: "+firstLine(err))
		return f
	}
	if err != nil {
		f.Errors = append(f.Errors, "parse: "+firstLine(err))
	}
	f.Package = file.Name.Name
	f.Generated = goGeneratedRe.Match(src)
	for _, im := range file.Imports {
		if p, err := strconv.Unquote(im.Path.Value); err == nil {
			f.Imports = append(f.Imports, p)
		}
	}
	if f.Package == "main" {
		for _, d := range file.Decls {
			if fd, ok := d.(*ast.FuncDecl); ok && fd.Recv == nil && fd.Name.Name == "main" {
				f.Main = true
			}
		}
	}
	if f.Generated {
		// Generated stubs define Register…Server and New…Client themselves; they say nothing about who uses them.
		f.normalize()
		return f
	}
	goDecls(&f, fset, file)
	methods := map[*ast.CallExpr][]string{} // r.HandleFunc(…) -> the methods its .Methods(…) names
	assigns := goAssigns(fset, file)
	ast.Inspect(file, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		name := calleeName(call.Fun)
		if sel, ok := call.Fun.(*ast.SelectorExpr); ok && name == "Methods" {
			if inner, ok := sel.X.(*ast.CallExpr); ok {
				for _, a := range call.Args {
					if s, ok := stringLit(a); ok {
						methods[inner] = append(methods[inner], strings.ToUpper(s))
					} else if m, ok := a.(*ast.SelectorExpr); ok && strings.HasPrefix(m.Sel.Name, "Method") {
						methods[inner] = append(methods[inner], strings.ToUpper(strings.TrimPrefix(m.Sel.Name, "Method")))
					}
				}
			}
		}
		switch {
		case name == "Getenv" || name == "LookupEnv" || strings.Contains(strings.ToLower(name), "env"):
			// os.Getenv("X"), os.LookupEnv("X"), and helpers such as mustMapEnv(&v, "X").
			for _, a := range call.Args {
				if s, ok := stringLit(a); ok && envNameRe.MatchString(s) {
					f.refAt("env-read", s, fset.Position(a.Pos()).Line)
				}
			}
		case strings.HasPrefix(name, "Register") && strings.HasSuffix(name, "Server") && len(name) > len("RegisterServer"):
			f.refAt("grpc-serves", strings.TrimSuffix(strings.TrimPrefix(name, "Register"), "Server"), fset.Position(call.Pos()).Line)
		case strings.HasPrefix(name, "New") && strings.HasSuffix(name, "Client") && len(name) > len("NewClient") && isPkgCall(call.Fun):
			// pb.NewCartServiceClient(conn). Requiring a package selector skips local helpers like newHTTPClient.
			f.refAt("grpc-calls", strings.TrimSuffix(strings.TrimPrefix(name, "New"), "Client"), fset.Position(call.Pos()).Line)
		case isHTTPPkg(call.Fun) && (name == "Get" || name == "Head" || name == "Post" || name == "PostForm" || name == "NewRequest" || name == "NewRequestWithContext"):
			// http.Get(url), http.Post(url, …), http.NewRequest(method, url, …): the method and the URL's path.
			args := call.Args
			if name == "NewRequestWithContext" && len(args) > 0 {
				args = args[1:]
			}
			method, i := strings.ToUpper(strings.TrimSuffix(name, "Form")), 0
			if strings.HasPrefix(name, "NewRequest") {
				if len(args) < 2 {
					break
				}
				method, i = "", 1
				if s, ok := stringLit(args[0]); ok {
					method = strings.ToUpper(s)
				} else if m, ok := args[0].(*ast.SelectorExpr); ok && strings.HasPrefix(m.Sel.Name, "Method") {
					method = strings.ToUpper(strings.TrimPrefix(m.Sel.Name, "Method"))
				}
			}
			line := fset.Position(call.Pos()).Line
			if method != "" && i < len(args) {
				if p, ok := urlPath(goURL(args[i], assigns, line, 0)); ok {
					f.refAt("http-calls", method+" "+p, line)
				}
			}
		case name == "HandleFunc" || name == "Handle" || name == "Path" || name == "PathPrefix":
			if len(call.Args) > 0 {
				if s, ok := routeLit(call.Args[0]); ok && strings.HasPrefix(s, "/") {
					line := fset.Position(call.Pos()).Line
					f.refAt("http-route", s, line)
					// The route with its methods, and the function named as its handler (none for a function
					// literal or a wrapped handler).
					handler := ""
					if len(call.Args) > 1 && (name == "HandleFunc" || name == "Handle") {
						handler = calleeName(call.Args[1])
					}
					f.refAt("http-handler", routeKey(methods[call], s)+"="+handler, line)
				}
			}
		}
		return true
	})
	f.normalize()
	return f
}

// envNameRe matches names that look like environment variables: PORT, PRODUCT_CATALOG_SERVICE_ADDR.
var envNameRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]{1,}$`)

// routeLit reads a route path: a string literal, or prefix + "literal" (baseURL+"/cart"), recorded as the literal.
// routeKey names a route by its methods and path, "GET,HEAD /cart", or by its path alone when it takes any method.
func routeKey(methods []string, path string) string {
	if len(methods) == 0 {
		return path
	}
	return strings.Join(methods, ",") + " " + path
}

func routeLit(e ast.Expr) (string, bool) {
	if s, ok := stringLit(e); ok {
		return s, true
	}
	if b, ok := e.(*ast.BinaryExpr); ok && b.Op == token.ADD {
		return stringLit(b.Y)
	}
	return "", false
}

func calleeName(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.SelectorExpr:
		return x.Sel.Name
	}
	return ""
}

func isPkgCall(e ast.Expr) bool {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	_, ok = sel.X.(*ast.Ident)
	return ok
}

func stringLit(e ast.Expr) (string, bool) {
	bl, ok := e.(*ast.BasicLit)
	if !ok || bl.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(bl.Value)
	return s, err == nil
}

func firstLine(err error) string {
	if err == nil {
		return ""
	}
	s, _, _ := strings.Cut(err.Error(), "\n")
	return s
}

var goModExtractor = &Extractor{
	ID: "gomod", Version: 1,
	Match:   func(p string) bool { return base(p) == "go.mod" },
	Extract: extractGoMod,
}

// extractGoMod reads module, go and require directives. It is a small line parser rather than x/mod, which is
// enough for the facts we keep.
func extractGoMod(src []byte) Facts {
	f := Facts{Lang: "go.mod"}
	inBlock := ""
	for _, raw := range bytes.Split(src, []byte("\n")) {
		line := string(raw)
		indirect := strings.Contains(line, "// indirect")
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if inBlock != "" {
			if fields[0] == ")" {
				inBlock = ""
				continue
			}
			if inBlock == "require" {
				addGoReq(&f, fields, indirect)
			}
			continue
		}
		switch fields[0] {
		case "module":
			if len(fields) > 1 {
				f.Name = strings.Trim(fields[1], `"`)
			}
		case "go":
			if len(fields) > 1 {
				f.Deps = append(f.Deps, Dep{Name: "go", Version: fields[1], Scope: "build"})
			}
		case "require", "replace", "exclude", "retract", "tool", "toolchain", "godebug":
			if len(fields) > 1 && fields[1] == "(" {
				inBlock = fields[0]
			} else if fields[0] == "require" {
				addGoReq(&f, fields[1:], indirect)
			}
		}
	}
	f.normalize()
	return f
}

func addGoReq(f *Facts, fields []string, indirect bool) {
	if len(fields) < 2 {
		return
	}
	d := Dep{Name: strings.Trim(fields[0], `"`), Version: fields[1]}
	if indirect {
		d.Scope = "indirect"
	}
	f.Deps = append(f.Deps, d)
}

// isHTTPPkg reports whether a call is to the net/http package's own functions (http.Get, not client.Get).
func isHTTPPkg(e ast.Expr) bool {
	sel, ok := e.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == "http"
}

type goAssign struct {
	line int
	rhs  ast.Expr
}

// goAssigns lists each variable's assignments in the file, by name, in source order.
func goAssigns(fset *token.FileSet, file *ast.File) map[string][]goAssign {
	out := map[string][]goAssign{}
	add := func(lhs []*ast.Ident, rhs []ast.Expr) {
		if len(lhs) != len(rhs) {
			return
		}
		for i, id := range lhs {
			out[id.Name] = append(out[id.Name], goAssign{fset.Position(rhs[i].Pos()).Line, rhs[i]})
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.AssignStmt:
			var ids []*ast.Ident
			for _, l := range x.Lhs {
				id, ok := l.(*ast.Ident)
				if !ok {
					return true
				}
				ids = append(ids, id)
			}
			add(ids, x.Rhs)
		case *ast.ValueSpec:
			add(x.Names, x.Values)
		}
		return true
	})
	return out
}

// goURL reads a URL expression with {} for what the file doesn't tell: literals, +, fmt.Sprintf, and a variable's
// last assignment before line.
func goURL(e ast.Expr, assigns map[string][]goAssign, line, depth int) string {
	switch x := e.(type) {
	case *ast.ParenExpr:
		return goURL(x.X, assigns, line, depth)
	case *ast.BasicLit:
		if s, ok := stringLit(x); ok {
			return s
		}
	case *ast.BinaryExpr:
		if x.Op == token.ADD {
			return goURL(x.X, assigns, line, depth) + goURL(x.Y, assigns, line, depth)
		}
	case *ast.CallExpr:
		if calleeName(x.Fun) == "Sprintf" && len(x.Args) > 0 {
			if s, ok := stringLit(x.Args[0]); ok {
				return formatVerbRe.ReplaceAllString(s, "{}")
			}
		}
	case *ast.Ident:
		var last *goAssign
		for i, a := range assigns[x.Name] {
			if a.line <= line {
				last = &assigns[x.Name][i]
			}
		}
		if last != nil && depth < 3 {
			return goURL(last.rhs, assigns, last.line, depth+1)
		}
	}
	return "{}"
}
