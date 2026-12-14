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
	ID: "go", Version: 8,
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
