package index_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/scip-code/scip/bindings/go/scip"
	"google.golang.org/protobuf/proto"

	"github.com/dsypniewski/ortel/internal/facts"
	"github.com/dsypniewski/ortel/internal/gitx"
	"github.com/dsypniewski/ortel/internal/index"
	"github.com/dsypniewski/ortel/internal/jsonout"
	"github.com/dsypniewski/ortel/internal/testrepo"
	"github.com/dsypniewski/ortel/internal/validate"
)

func file(path, lang string, syms ...facts.Symbol) facts.File {
	f := facts.File{Path: path}
	if lang != "" {
		f.Facts = &facts.Facts{Lang: lang, Symbols: syms}
	}
	return f
}

func TestUnits(t *testing.T) {
	gen := file("api/genproto/x.pb.go", "go")
	gen.Facts.Generated = true
	snap := &facts.Snapshot{Files: []facts.File{
		file("go.work", ""),
		file("api/go.mod", "gomod"), gen,
		file("tools/go.mod", "gomod"), // no Go code below: no unit
		file("web/package.json", "npm"), file("web/src/app.ts", "typescript"), file("web/src/sub/package.json", "npm"),
		file("web/node_modules/x/package.json", "npm"), file("web/node_modules/x/i.js", "javascript"),
		file("scripts/build.js", "javascript"), file("scripts/lib/util.js", "javascript"),
		file("ml/pyproject.toml", ""), file("ml/pkg/model.py", "python"), file("ops/check.py", "python"),
		file("cart/cart.sln", ""), file("cart/src/cart.csproj", "csproj"), file("cart/src/Cart.cs", "csharp"),
		file("tools/gen/gen.csproj", "csproj"), file("tools/gen/Gen.cs", "csharp"),
		file("ads/build.gradle", "gradle"), file("ads/sub/build.gradle", "gradle"), file("ads/src/Ad.java", "java"),
		file("docs/pom.xml", "maven"), // no Java below: no unit
	}}
	var got []string
	for _, u := range index.Units(snap) {
		got = append(got, u.Lang+" "+u.Path+" "+u.Slug())
	}
	want := []string{
		"java ads java-ads",
		"go api go-api",
		"csharp cart csharp-cart",
		"python ml python-ml",
		"python ops python-ops",
		"javascript scripts javascript-scripts",
		"csharp tools/gen csharp-tools-gen",
		"typescript web typescript-web",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("units:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if s := (index.Unit{Lang: "go"}).Slug(); s != "go-root" {
		t.Errorf("root slug %q", s)
	}
}

// rng is a SCIP range on one line, 0-based.
func rng(line, from, to int32) []int32 { return []int32{line, from, to} }

func occ(sym string, at []int32, def bool, encl []int32) *scip.Occurrence {
	o := &scip.Occurrence{Symbol: sym, Range: at, EnclosingRange: encl}
	if def {
		o.SymbolRoles = int32(scip.SymbolRole_Definition)
	}
	return o
}

func writeIndex(t *testing.T, file string, idx *scip.Index) {
	t.Helper()
	b, err := proto.Marshal(idx)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestLoad reads a hand-made index: a direct call, a call through an interface, a gRPC client call that reaches
// the methods serving it (one implementing the generated server, one on a type that embeds its base), a declaration whose body comes from the facts because the index gives none, and calls
// into generated code and dependencies, which are dropped; and a type's supertypes, in the repository or not.
func TestLoad(t *testing.T) {
	const (
		pkg     = "scip-go gomod example.com/web 0.1 `example.com/web`/"
		gen     = "scip-go gomod example.com/web 0.1 `example.com/web/genproto`/"
		main    = pkg + "main()."
		helper  = pkg + "helper()."
		iface   = pkg + "Checker#Check." // scip-go names interface methods as terms
		implA   = pkg + "A#Check()."
		late    = pkg + "late()."
		stub    = gen + "CartServiceClient#GetCart()."
		srvIf   = gen + "CartServiceServer#GetCart()."
		srv     = pkg + "server#GetCart()."
		dep     = "scip-go gomod fmt go1.22 fmt/Println()."
		prof    = "scip-go gomod cloud.google.com/go/profiler v0.4 `cloud.google.com/go/profiler`/Start()."
		base    = gen + "UnimplementedCartServiceServer#"
		cart    = pkg + "cart#"
		cartGet = pkg + "cart#GetCart()."
		cartNo  = pkg + "cart#helper()."
	)
	dir := t.TempDir()
	writeIndex(t, filepath.Join(dir, "go-web.scip"), &scip.Index{
		Metadata: &scip.Metadata{ToolInfo: &scip.ToolInfo{Name: "scip-go", Version: "9.9"}},
		Documents: []*scip.Document{
			{RelativePath: "main.go", Occurrences: []*scip.Occurrence{
				occ(main, rng(2, 5, 9), true, []int32{2, 0, 9, 1}), // main: lines 3-10
				occ(helper, rng(3, 1, 7), false, nil),
				occ(iface, rng(4, 3, 8), false, nil),
				occ(stub, rng(5, 3, 10), false, nil),
				occ(dep, rng(6, 5, 12), false, nil),
				occ(helper, rng(11, 5, 11), true, []int32{11, 0, 13, 1}), // helper: lines 12-14
				occ(late, rng(12, 1, 5), false, nil),
				occ(prof, rng(12, 8, 13), false, nil),
				occ(iface, rng(33, 1, 6), true, nil),
				occ(pkg+"A#", rng(14, 5, 6), true, []int32{14, 0, 14, 20}),
				occ(pkg+"Checker#", rng(32, 5, 12), true, []int32{32, 0, 34, 1}),
				occ(implA, rng(15, 10, 15), true, []int32{15, 0, 15, 40}),
				occ(late, rng(17, 5, 9), true, nil), // body from the facts: lines 17-19 (name one line below, past an attribute)
				occ(helper, rng(18, 1, 7), false, nil),
				occ(srv, rng(21, 18, 25), true, []int32{21, 0, 23, 1}),
				occ(cart, rng(25, 5, 9), true, []int32{25, 0, 27, 1}), // type cart struct { pb.UnimplementedCartServiceServer }
				occ(base, rng(26, 4, 34), false, nil),
				occ(cartGet, rng(29, 15, 22), true, []int32{29, 0, 29, 60}),
				occ(cartNo, rng(30, 15, 21), true, []int32{30, 0, 30, 60}),
				// Outside every declaration (a test framework's callback): kept as loose, with their lines. C#'s
				// generated clients name the rpc's Async variant.
				occ(gen+"CartServiceClient#GetCartAsync().", rng(39, 3, 15), false, nil),
				occ(helper, rng(40, 1, 7), false, nil),
			}, Symbols: []*scip.SymbolInformation{
				{Symbol: implA, Relationships: []*scip.Relationship{{Symbol: iface, IsImplementation: true}}},
				{Symbol: pkg + "A#", Relationships: []*scip.Relationship{
					{Symbol: pkg + "Checker#", IsImplementation: true},
					{Symbol: "scip-go gomod std go1.22 io/Writer#", IsImplementation: true},
				}},
				{Symbol: srv, Relationships: []*scip.Relationship{{Symbol: srvIf, IsImplementation: true}}},
			}},
			{RelativePath: "genproto/x.pb.go", Occurrences: []*scip.Occurrence{
				occ(stub, rng(5, 5, 12), true, []int32{5, 0, 7, 1}),
				occ(base, rng(9, 5, 12), true, nil),
				occ(helper, rng(6, 1, 7), false, nil), // generated code calling in: dropped
			}},
		},
	})
	m := &index.Manifest{Format: index.FormatVersion, Repo: "x", Commit: "c1", Tree: "t1", Units: []index.UnitResult{
		{Unit: index.Unit{Lang: "go", Path: "web"}, Tool: "scip-go", Status: index.StatusOK, Index: "go-web.scip"},
	}}
	if err := jsonout.WriteFile(filepath.Join(dir, index.ManifestFile), m); err != nil {
		t.Fatal(err)
	}
	gp := file("web/genproto/x.pb.go", "go")
	gp.Facts.Generated = true
	snap := &facts.Snapshot{Commit: "c1", Files: []facts.File{
		file("web/main.go", "go", facts.Symbol{Kind: "func", Name: "late", Line: 17, End: 19}),
		gp,
		file("protos/shop.proto", "proto", facts.Symbol{Kind: "proto-rpc", Name: "CartService.GetCart"}),
	}}
	g, err := index.Load(dir, snap)
	if err != nil {
		t.Fatal(err)
	}
	at := func(l int) index.Loc { return index.Loc{File: "web/main.go", Line: l} }
	want := []index.Link{
		{From: at(3), To: at(12), Kind: "call", Label: "helper"},
		{From: at(3), To: at(16), Kind: "call", Via: "interface", Label: "Check"},
		{From: at(3), To: at(22), Kind: "rpc", Label: "CartService.GetCart"},
		{From: at(3), To: at(30), Kind: "rpc", Label: "CartService.GetCart"},
		{From: at(12), To: at(18), Kind: "call", Label: "late"},
		{From: at(18), To: at(12), Kind: "call", Label: "helper"},
		{From: at(40), To: at(22), Kind: "rpc", Label: "CartService.GetCart", Loose: true},
		{From: at(40), To: at(30), Kind: "rpc", Label: "CartService.GetCart", Loose: true},
		{From: at(41), To: at(12), Kind: "call", Label: "helper", Loose: true},
	}
	if !reflect.DeepEqual(g.Links, want) {
		t.Errorf("links:\n%+v\nwant:\n%+v", g.Links, want)
	}
	checker := at(33)
	wantSupers := []index.Super{{From: at(15), Label: "io.Writer"}, {From: at(15), To: &checker, Label: "web.Checker"}}
	if !reflect.DeepEqual(g.Supers, wantSupers) {
		t.Errorf("supertypes: %+v", g.Supers)
	}
	// Uses of code from outside the repository, by the declaration holding them; the repository's own and
	// generated code don't count.
	wantUses := []index.Use{
		{At: at(3), Lib: "fmt", Names: []string{"fmt"}},
		{At: at(12), Lib: "cloud.google.com/go/profiler", Names: []string{"cloud.google.com/go/profiler"}},
	}
	if !reflect.DeepEqual(g.Uses, wantUses) {
		t.Errorf("uses: %+v", g.Uses)
	}

	snap.Commit = "c2"
	if _, err := index.Load(dir, snap); err == nil || !strings.Contains(err.Error(), "ortel index") {
		t.Errorf("index of another commit: %v", err)
	}
}

// TestNodeHandlers follows a gRPC call to a Node server, which binds its handlers by name in addService (the facts
// record which name serves which rpc, the index resolves the name), and keeps a library use in code that runs when
// the file loads.
func TestNodeHandlers(t *testing.T) {
	const (
		js      = "scip-typescript npm shop 0.1 `server.js`/"
		convert = js + "convert()."
		jsMain  = js + "main()."
		goMain  = "scip-go gomod example.com/web 0.1 `example.com/web`/main()."
		stub    = "scip-go gomod example.com/web 0.1 `example.com/web/genproto`/CurrencyServiceClient#Convert()."
		pino    = "scip-typescript npm pino 10.4.0 `pino.d.ts`/pino()."
	)
	dir := t.TempDir()
	writeIndex(t, filepath.Join(dir, "all.scip"), &scip.Index{Documents: []*scip.Document{
		{RelativePath: "main.go", Occurrences: []*scip.Occurrence{
			occ(goMain, rng(0, 5, 9), true, []int32{0, 0, 4, 1}), // lines 1-5
			occ(stub, rng(2, 3, 10), false, nil),
		}},
		{RelativePath: "server.js", Occurrences: []*scip.Occurrence{
			occ(pino, rng(1, 15, 19), false, nil),                   // line 2, outside every declaration
			occ(convert, rng(9, 9, 16), true, []int32{9, 0, 11, 1}), // lines 10-12
			occ(jsMain, rng(13, 9, 13), true, []int32{13, 0, 15, 1}),
			occ(convert, rng(14, 60, 67), false, nil), // server.addService(X.CurrencyService.service, {convert}) on line 15
		}},
	}})
	m := &index.Manifest{Format: index.FormatVersion, Repo: "x", Commit: "c1", Tree: "t1", Units: []index.UnitResult{
		{Unit: index.Unit{Lang: "javascript", Path: "app"}, Tool: "scip-typescript", Status: index.StatusOK, Index: "all.scip"},
	}}
	if err := jsonout.WriteFile(filepath.Join(dir, index.ManifestFile), m); err != nil {
		t.Fatal(err)
	}
	srv := file("app/server.js", "javascript")
	srv.Facts.Refs = []facts.Ref{{Kind: "grpc-handler", Value: "CurrencyService.convert=convert", Lines: []int{15}},
		// An HTTP route naming its handler on its line, and a decorated one defining it just below.
		{Kind: "http-handler", Value: "GET /x=convert", Lines: []int{15}}, {Kind: "http-handler", Value: "POST /=main", Lines: []int{12}},
		{Kind: "http-handler", Value: "GET /y=nothing", Lines: []int{15}}}
	snap := &facts.Snapshot{Commit: "c1", Files: []facts.File{
		file("app/main.go", "go"), srv,
		file("protos/shop.proto", "proto", facts.Symbol{Kind: "proto-rpc", Name: "CurrencyService.Convert"}),
	}}
	g, err := index.Load(dir, snap)
	if err != nil {
		t.Fatal(err)
	}
	var rpc []index.Link
	for _, l := range g.Links {
		if l.Kind == "rpc" {
			rpc = append(rpc, l)
		}
	}
	want := []index.Link{{From: index.Loc{File: "app/main.go", Line: 1}, To: index.Loc{File: "app/server.js", Line: 10}, Kind: "rpc", Label: "CurrencyService.Convert"}}
	if !reflect.DeepEqual(rpc, want) {
		t.Errorf("rpc links: %+v", rpc)
	}
	wantRoutes := []index.Route{
		{At: index.Loc{File: "app/server.js", Line: 12}, Key: "POST /", Handler: index.Loc{File: "app/server.js", Line: 14}},
		{At: index.Loc{File: "app/server.js", Line: 15}, Key: "GET /x", Handler: index.Loc{File: "app/server.js", Line: 10}},
	}
	if !reflect.DeepEqual(g.Routes, wantRoutes) {
		t.Errorf("routes: %+v", g.Routes)
	}
	if len(g.Uses) != 1 || g.Uses[0].Lib != "pino" || !g.Uses[0].Top || g.Uses[0].At != (index.Loc{File: "app/server.js", Line: 2}) {
		t.Errorf("uses: %+v", g.Uses)
	}
}

// fakeTool writes a script named name into dir.
func fakeTool(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// TestRun indexes a repository with stand-in indexers: Go works, JavaScript's indexer fails, and Python's isn't
// installed, which gives a warning that says where to read how to set it up. A second run keeps what the first
// indexed.
func TestRun(t *testing.T) {
	src := testrepo.New(t, map[string]string{
		"svc/go.mod":       "module example.com/svc\n\ngo 1.22\n",
		"svc/main.go":      "package main\n\nfunc main() {}\n",
		"web/package.json": "{}\n",
		"web/index.js":     "function f() {}\n",
		"ml/app.py":        "def f():\n    pass\n",
	})
	cache := t.TempDir()
	repo, _, err := gitx.CloneOrFetch(src.URL(), filepath.Join(cache, "x.git"))
	if err != nil {
		t.Fatal(err)
	}
	snap, _, err := facts.Build(repo, "x", "main", facts.Options{CacheDir: cache, Project: "p"})
	if err != nil {
		t.Fatal(err)
	}

	bin := t.TempDir()
	fixture := filepath.Join(bin, "fixture.scip")
	writeIndex(t, fixture, &scip.Index{Metadata: &scip.Metadata{ToolInfo: &scip.ToolInfo{Name: "scip-go", Version: "1.2.3"}}})
	// scip-go copies the fixture to --output, but only when run in the module with its source checked out.
	fakeTool(t, bin, "scip-go", `test -f go.mod && test -f main.go || exit 3
while [ $# -gt 0 ]; do [ "$1" = --output ] && cp `+fixture+` "$2"; shift; done`)
	fakeTool(t, bin, "go", "exit 0")
	fakeTool(t, bin, "node", "exit 0")
	fakeTool(t, bin, "scip-typescript", "echo cannot parse tsconfig; exit 1")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+filepath.Dir(gitPath(t)))

	dir := index.Dir(cache, "p", "x", snap.Tree)
	var log bytes.Buffer
	opts := index.Options{Repo: repo, Snapshot: snap, Checkout: filepath.Join(cache, "checkouts", "p", "x"), Dir: dir, Log: &log}
	m, err := index.Run(opts)
	if err != nil {
		t.Fatal(err, log.String())
	}
	got := map[string]index.UnitResult{}
	for _, u := range m.Units {
		got[u.Lang] = u
	}
	if u := got["go"]; u.Status != index.StatusOK || u.Index != "go-svc.scip" || u.ToolVersion != "1.2.3" {
		t.Errorf("go: %+v\n%s", u, log.String())
	}
	if u := got["javascript"]; u.Status != index.StatusFailed || !strings.Contains(u.Message, "logs/javascript-web.log") || strings.Contains(u.Message, cache) {
		t.Errorf("javascript: %+v", u)
	}
	if !strings.Contains(log.String(), "cannot parse tsconfig") {
		t.Errorf("the log doesn't show the end of the failed tool's output:\n%s", log.String())
	}
	if u := got["python"]; u.Status != index.StatusNoTool || u.Message != "scip-python is not installed" {
		t.Errorf("python: %+v", u)
	}
	warns := index.Warnings(m)
	if len(warns) != 1 || !strings.Contains(warns[0], "Python code in ml/") || !strings.HasSuffix(warns[0], "docs/indexing.md#python") {
		t.Errorf("warnings: %q", warns)
	}
	if r := validate.JSONFile(filepath.Join(dir, index.ManifestFile), "index.schema.json"); !r.OK() {
		t.Errorf("manifest fails its schema: %v", r.Issues)
	}

	// Again: Go is kept, the rest is tried again.
	log.Reset()
	before, _ := os.ReadFile(filepath.Join(dir, index.ManifestFile))
	if _, err := index.Run(opts); err != nil {
		t.Fatal(err)
	}
	after, _ := os.ReadFile(filepath.Join(dir, index.ManifestFile))
	if !strings.Contains(log.String(), "already indexed") || !bytes.Equal(before, after) {
		t.Errorf("second run:\n%s\n%s\n%s", log.String(), before, after)
	}
}

func gitPath(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	return p
}

// Dependencies are installed before indexing: npm packages in the unit, Python packages in a virtual environment
// of the unit's own that the indexer runs in. A JavaScript unit without a tsconfig.json gets one.
func TestDeps(t *testing.T) {
	src := testrepo.New(t, map[string]string{
		"web/package.json":      "{}\n",
		"web/package-lock.json": "{}\n",
		"web/index.js":          "function f() {}\n",
		"ml/requirements.txt":   "flask==3.0\n",
		"ml/app.py":             "def f():\n    pass\n",
	})
	cache := t.TempDir()
	repo, _, err := gitx.CloneOrFetch(src.URL(), filepath.Join(cache, "x.git"))
	if err != nil {
		t.Fatal(err)
	}
	snap, _, err := facts.Build(repo, "x", "main", facts.Options{CacheDir: cache, Project: "p"})
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	fixture := filepath.Join(bin, "fixture.scip")
	writeIndex(t, fixture, &scip.Index{Metadata: &scip.Metadata{ToolInfo: &scip.ToolInfo{Name: "x", Version: "1"}}})
	copyOut := `while [ $# -gt 0 ]; do [ "$1" = --output ] && cp ` + fixture + ` "$2"; shift; done`
	fakeTool(t, bin, "node", "exit 0")
	fakeTool(t, bin, "npm", `echo "$@" > npm-args; mkdir -p node_modules`)
	fakeTool(t, bin, "scip-typescript", `grep -q allowJs tsconfig.json && test -d node_modules || exit 4
`+copyOut)
	// python3 -m venv DIR makes DIR/bin/python, which records what pip is asked to do.
	fakeTool(t, bin, "python3", `[ "$2" = venv ] || exit 6
mkdir -p "$3/bin"; printf '#!/bin/sh\necho "$@" >> "$VIRTUAL_ENV/pip-args"\n' > "$3/bin/python"; chmod +x "$3/bin/python"`)
	fakeTool(t, bin, "scip-python", `[ "$(command -v python)" = "$VIRTUAL_ENV/bin/python" ] || exit 5
`+copyOut)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+filepath.Dir(gitPath(t)))

	envs := filepath.Join(cache, "envs")
	var log bytes.Buffer
	m, err := index.Run(index.Options{Repo: repo, Snapshot: snap, Checkout: filepath.Join(cache, "co"), Dir: index.Dir(cache, "p", "x", snap.Tree), Envs: envs, Log: &log})
	if err != nil {
		t.Fatal(err, log.String())
	}
	for _, u := range m.Units {
		if u.Status != index.StatusOK || u.Deps != index.DepsInstalled {
			t.Errorf("%s: %+v\n%s", u.Lang, u, log.String())
		}
	}
	if b, _ := os.ReadFile(filepath.Join(cache, "co", "web", "npm-args")); !strings.HasPrefix(string(b), "ci --ignore-scripts") {
		t.Errorf("npm was run as: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(envs, "python-ml", "pip-args")); !strings.Contains(string(b), "-m pip install --quiet --prefer-binary -r requirements.txt") {
		t.Errorf("pip was run as: %q", b)
	}
}
