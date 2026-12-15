package view_test

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dsypniewski/ortel/internal/describe"
	"github.com/dsypniewski/ortel/internal/facts"
	"github.com/dsypniewski/ortel/internal/gitx"
	"github.com/dsypniewski/ortel/internal/index"
	"github.com/dsypniewski/ortel/internal/jsonout"
	"github.com/dsypniewski/ortel/internal/model"
	"github.com/dsypniewski/ortel/internal/testrepo"
	"github.com/dsypniewski/ortel/internal/validate"
	"github.com/dsypniewski/ortel/internal/view"
)

func shop(t *testing.T) (*model.Map, *facts.Snapshot) {
	t.Helper()
	src := testrepo.New(t, testrepo.Shop)
	cache := t.TempDir()
	repo, _, err := gitx.CloneOrFetch(src.URL(), filepath.Join(cache, "shop.git"))
	if err != nil {
		t.Fatal(err)
	}
	snap, _, err := facts.Build(repo, "shop", "main", facts.Options{CacheDir: cache, Project: "shop"})
	if err != nil {
		t.Fatal(err)
	}
	ev := []model.Evidence{{Path: "README.md"}}
	m := &model.Map{
		Format:   model.FormatVersion,
		Repos:    []model.RepoAt{{ID: "shop", Commit: snap.Commit, Tree: snap.Tree}},
		Analysis: model.Analysis{Job: "map-shop-1", Brief: "map@2", Tool: "test", Facts: "x"},
		Elements: []model.Element{
			{ID: "shop", Kind: model.System, Name: "Shop", Summary: "A shop.", Paths: []string{"*"}},
			{ID: "shop.frontend", Kind: model.Container, Parent: "shop", Name: "Frontend", Summary: "Web UI.", Paths: []string{"src/frontend/"}, Evidence: ev},
			{ID: "shop.cart", Kind: model.Container, Parent: "shop", Name: "Cart", Summary: "Carts.", Paths: []string{"src/cart/"}, Evidence: ev},
			{ID: "shop.cart.api", Kind: model.Interface, Parent: "shop.cart", Name: "CartService", Summary: "gRPC API.", Paths: []string{"protos/"}, Evidence: ev},
			{ID: "shopper", Kind: model.Actor, Name: "Shopper", Summary: "Buys things.", Evidence: ev},
		},
		Relations: []model.Relation{{From: "shop.frontend", To: "shop.cart", Kind: "calls", Protocol: "grpc", Evidence: ev}},
	}
	return m, snap
}

func TestBuild(t *testing.T) {
	m, snap := shop(t)
	v := view.Build(m, snap, view.Project{Name: "shop", Title: "Shop"}, "https://github.com/acme/shop.git", nil, nil)

	if v.Repo.Web != "https://github.com/acme/shop/blob/"+snap.Commit+"/" || v.Repo.LineStyle != "github" {
		t.Errorf("web link: %q %q", v.Repo.Web, v.Repo.LineStyle)
	}
	el := map[string]view.Element{}
	for _, e := range v.Elements {
		el[e.ID] = e
	}
	// A relation lists where its evidence points inside each end: the declaration holding cited lines, else the
	// cited file; files elsewhere (README.md here) are left out.
	m2 := *m
	m2.Relations = []model.Relation{{From: "shop.frontend", To: "shop.cart", Kind: "calls", Evidence: []model.Evidence{
		{Path: "src/frontend/main.go"}, {Path: "src/cart/src/CartService.cs", Lines: "6"}, {Path: "protos/shop.proto"}, {Path: "README.md"}, {Path: "src/frontend/main.go", Lines: "19-20"}}}}
	r := view.Build(&m2, snap, view.Project{Name: "shop"}, "", nil, nil).Relations[0]
	if !reflect.DeepEqual(r.FromCode, []string{"s:src/frontend/main.go#mustMapEnv"}) || !reflect.DeepEqual(r.ToCode, []string{"f:protos/shop.proto", "s:src/cart/src/CartService.cs#CartService"}) {
		t.Errorf("relation ends: from %v, to %v", r.FromCode, r.ToCode)
	}
	// A cited fact the facts place on a line starts the arrow at the declaration holding it (env-read:REDIS_ADDR
	// is read inside CartService), and cited lines outside every function land on the top-level code.
	snap2 := *snap
	snap2.Files = append(slices.Clone(snap.Files), facts.File{Path: "src/frontend/boot.py", Facts: &facts.Facts{Lang: "python", Symbols: []facts.Symbol{
		{Kind: "module", Name: "(top level)", Line: 2, End: 3}, {Kind: "func", Name: "run", Line: 5, End: 7}}}})
	m2.Relations = []model.Relation{{From: "shop.frontend", To: "shop.cart", Kind: "calls", Evidence: []model.Evidence{
		{Path: "src/frontend/boot.py", Lines: "3"}, {Path: "src/cart/src/CartService.cs", Fact: "env-read:REDIS_ADDR"}}}}
	r = view.Build(&m2, &snap2, view.Project{Name: "shop"}, "", nil, nil).Relations[0]
	if !reflect.DeepEqual(r.FromCode, []string{"s:src/frontend/boot.py#(top level)"}) || !reflect.DeepEqual(r.ToCode, []string{"s:src/cart/src/CartService.cs#CartService"}) {
		t.Errorf("relation ends from fact lines: from %v, to %v", r.FromCode, r.ToCode)
	}
	// A shared definition: the gRPC service sits in the element the map says exposes it (with its rpcs inside),
	// not in its .proto file, and the relations into that element end at it. Services nothing exposes get no card.
	if slices.ContainsFunc(v.Code, func(c view.Code) bool { return c.Decl == "proto-service" }) {
		t.Error("a gRPC service card with no exposes relation")
	}
	m3 := *m
	m3.Elements = slices.Clone(m.Elements)
	m3.Elements[0].Paths = []string{"*", "protos/"} // protos/ belongs to the system, not the API
	m3.Elements[3].Paths = nil
	m3.Relations = []model.Relation{
		{From: "shop.cart", To: "shop.cart.api", Kind: "exposes", Evidence: []model.Evidence{{Path: "src/cart/src/CartService.cs", Fact: "grpc-serves:CartService"}}},
		{From: "shop.frontend", To: "shop.cart.api", Kind: "calls", Evidence: []model.Evidence{{Path: "src/frontend/main.go", Fact: "grpc-calls:CartService"}}},
	}
	v3 := view.Build(&m3, snap, view.Project{Name: "shop"}, "", nil, nil)
	if rs := v3.Relations; !reflect.DeepEqual(rs[0].ToCode, []string{"s:protos/shop.proto#CartService"}) || !reflect.DeepEqual(rs[1].ToCode, []string{"s:protos/shop.proto#CartService"}) {
		t.Errorf("relation ends at a gRPC service: %v, %v", rs[0].ToCode, rs[1].ToCode)
	}
	code := map[string]view.Code{}
	for _, c := range v3.Code {
		code[c.ID] = c
	}
	if c := code["s:protos/shop.proto#CartService"]; c.Parent != "shop.cart.api" || c.Element != "shop.cart.api" || c.Path != "protos/shop.proto" || c.Line != 5 {
		t.Errorf("service card: %+v", c)
	}
	if c := code["s:protos/shop.proto#CartService.AddItem"]; c.Parent != "s:protos/shop.proto#CartService" || c.Name != "AddItem" || c.Decl != "proto-rpc" || c.Element != "shop.cart.api" {
		t.Errorf("rpc card: %+v", c)
	}
	if r := code["s:protos/shop.proto#CartService.GetCart"].RPC; r == nil || !reflect.DeepEqual(*r, view.RPC{
		Request:  view.Message{Type: "GetCartRequest", Fields: []string{"string user_id = 1"}, Found: true},
		Response: view.Message{Type: "Cart", Stream: true, Fields: []string{"repeated string items = 1"}, Found: true},
	}) {
		t.Errorf("an rpc's messages: %+v", r)
	}
	if r := code["s:protos/shop.proto#CartService.AddItem"].RPC; r == nil || r.Response.Type != "Empty" || !r.Response.Found {
		t.Errorf("an rpc returning an empty message: %+v", r)
	}
	if !slices.ContainsFunc(v3.CodeLinks, func(l view.CodeLink) bool {
		return l.Kind == "grpc" && l.From == "s:src/frontend/main.go#main" && l.To == "s:protos/shop.proto#CartService"
	}) {
		t.Errorf("a gRPC client from facts ends at the service's card: %+v", v3.CodeLinks)
	}
	if c := code["f:protos/shop.proto"]; c.Parent != "o:shop" {
		t.Errorf("a .proto file is one of the other files: %+v", c)
	}
	// HTTP routes: a card for each route in the interface the frontend exposes over HTTP, and a call to a path from
	// another element ends at the route that takes it.
	m4 := *m
	m4.Elements = append(slices.Clone(m.Elements), model.Element{ID: "shop.frontend.web", Kind: model.Interface, Parent: "shop.frontend", Name: "Web", Summary: "Pages.", Evidence: []model.Evidence{{Path: "README.md"}}})
	m4.Relations = []model.Relation{{From: "shop.frontend", To: "shop.frontend.web", Kind: "exposes", Protocol: "http", Evidence: []model.Evidence{{Path: "src/frontend/main.go", Fact: "http-route:/cart"}}}}
	snap4 := *snap
	snap4.Files = append(slices.Clone(snap.Files), facts.File{Path: "src/cart/load.py", Facts: &facts.Facts{Lang: "python",
		Symbols: []facts.Symbol{{Kind: "func", Name: "task", Line: 1, End: 3}}, Refs: []facts.Ref{{Kind: "http-calls", Value: "GET /cart", Lines: []int{2}}}}})
	v4 := view.Build(&m4, &snap4, view.Project{Name: "shop"}, "", nil, nil)
	var routes []string
	for _, c := range v4.Code {
		if c.Decl == "http-route" && c.Parent == "shop.frontend.web" {
			routes = append(routes, c.ID)
		}
	}
	if !reflect.DeepEqual(routes, []string{"s:src/frontend/main.go#/cart", "s:src/frontend/main.go#/product"}) {
		t.Errorf("route cards: %v", routes)
	}
	if !slices.ContainsFunc(v4.CodeLinks, func(l view.CodeLink) bool {
		return l.Kind == "http" && l.From == "s:src/cart/load.py#task" && l.To == "s:src/frontend/main.go#/cart"
	}) {
		t.Errorf("HTTP call to a route: %+v", v4.CodeLinks)
	}
	if r := v4.Relations[0]; !reflect.DeepEqual(r.ToCode, []string{"s:src/frontend/main.go#/cart"}) {
		t.Errorf("exposes over HTTP ends at the cited route: %v", r.ToCode)
	}
	// Configuration: a variable the deployed object sets goes to the code reading it in the element it deploys,
	// as part of the deploys relation.
	m5 := *m
	m5.Elements = append(slices.Clone(m.Elements), model.Element{ID: "shop.k8s", Kind: model.InfraResource, Parent: "shop", Name: "Manifests", Summary: "K8s.", Paths: []string{"kubernetes/"}, Evidence: []model.Evidence{{Path: "README.md"}}})
	m5.Relations = []model.Relation{{From: "shop.k8s", To: "shop.frontend", Kind: "deploys", Evidence: []model.Evidence{{Path: "kubernetes/frontend.yaml", Fact: "image:frontend"}}}}
	v5 := view.Build(&m5, snap, view.Project{Name: "shop"}, "", nil, nil)
	if r := v5.Relations[0]; !reflect.DeepEqual(r.FromCode, []string{"s:kubernetes/frontend.yaml#Deployment/frontend"}) || len(r.Links) != 1 {
		t.Errorf("deploys relation: from %v, links %v", r.FromCode, r.Links)
	} else if l := v5.CodeLinks[r.Links[0]]; l.Kind != "config" || l.To != "s:src/frontend/main.go#main" || !reflect.DeepEqual(l.Labels, []string{"CART_SERVICE_ADDR"}) {
		t.Errorf("config link: %+v", l)
	}
	fe := el["shop.frontend"]
	if fe.Files != 5 || fe.Langs["go"] == 0 || !strings.Contains(strings.Join(fe.Calls, ","), "CartService") || len(fe.Routes) == 0 || len(fe.Env) == 0 {
		t.Errorf("frontend: %+v", fe)
	}
	if el["shop"].FilesTotal != len(snap.Files)-countUnowned(v) {
		t.Errorf("system total %d, files %d", el["shop"].FilesTotal, len(snap.Files))
	}
	if el["shop.cart"].FilesTotal != el["shop.cart"].Files+el["shop.cart.api"].Files {
		t.Errorf("cart totals: %+v", el["shop.cart"])
	}
	if !strings.Contains(strings.Join(el["shop.cart"].Serves, ","), "CartService") {
		t.Errorf("cart serves: %v", el["shop.cart"].Serves)
	}
	// gRPC clients from facts start at the declaration that creates the client (or the file, outside any) and end
	// at the type that serves the service.
	links := map[string]view.CodeLink{}
	for _, l := range v.CodeLinks {
		links[l.Kind+" "+l.From+" "+l.To] = l
		if l.From == l.To {
			t.Errorf("self link: %+v", l)
		}
	}
	for _, k := range []string{
		"grpc s:src/frontend/main.go#main s:src/cart/src/CartService.cs#CartService",
	} {
		if l, ok := links[k]; !ok || l.By != "facts" || l.Labels[0] != "CartService" {
			t.Errorf("no link %q: %+v", k, v.CodeLinks)
		}
	}
	// A relation stands for the code links between its ends.
	var back []string
	for _, i := range view.Build(&m2, snap, view.Project{Name: "shop"}, "", nil, nil).Relations[0].Links {
		back = append(back, v.CodeLinks[i].From)
	}
	if !reflect.DeepEqual(back, []string{"s:src/frontend/main.go#main"}) {
		t.Errorf("relation links: %v", back)
	}

	// Deterministic, and valid against its schema.
	a, _ := jsonout.Marshal(v)
	b, _ := jsonout.Marshal(view.Build(m, snap, view.Project{Name: "shop", Title: "Shop"}, "https://github.com/acme/shop.git", nil, nil))
	if !bytes.Equal(a, b) {
		t.Error("two builds differ")
	}
	f := filepath.Join(t.TempDir(), "view.json")
	os.WriteFile(f, a, 0o644)
	if r := validate.JSONFile(f, "view.schema.json"); !r.OK() {
		t.Errorf("view fails its schema: %v", r.Issues)
	}
}

func countUnowned(v *view.View) int {
	n := 0
	for _, f := range v.Files {
		if f.Owner == "" {
			n++
		}
	}
	return n
}

func TestWriteSite(t *testing.T) {
	m, snap := shop(t)
	v := view.Build(m, snap, view.Project{Name: "shop"}, "file:///x", nil, nil)
	if v.Repo.Web != "" {
		t.Errorf("unknown host got a web link: %q", v.Repo.Web)
	}
	dir := filepath.Join(t.TempDir(), "site")
	files, err := view.WriteSite(dir, v)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(files, ",") != "app.js,index.html,style.css,vendor/README.md,vendor/elk-LICENSE.md,vendor/elk.bundled.js,data.js" {
		t.Errorf("files: %v", files)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "data.js"))
	if !bytes.HasPrefix(data, []byte("window.ORTEL_DATA = {")) || !bytes.HasSuffix(data, []byte("};\n")) {
		t.Errorf("data.js shape: %.60s … %q", data, data[len(data)-5:])
	}
	idx, _ := os.ReadFile(filepath.Join(dir, "index.html"))
	// Links carry a hash of the file they name, so browsers don't keep an old copy after a rebuild.
	for _, s := range []string{`src="data.js?v=`, `src="app.js?v=`, `href="style.css?v=`, `src="vendor/elk.bundled.js?v=`} {
		if !bytes.Contains(idx, []byte(s)) {
			t.Errorf("index.html lacks %s", s)
		}
	}
	again := view.Fingerprint([]byte(`<script src="app.js"></script>`), map[string][]byte{"app.js": []byte("x")})
	if string(again) != string(view.Fingerprint([]byte(`<script src="app.js"></script>`), map[string][]byte{"app.js": []byte("x")})) ||
		string(again) == string(view.Fingerprint([]byte(`<script src="app.js"></script>`), map[string][]byte{"app.js": []byte("y")})) {
		t.Errorf("fingerprint should follow the contents only: %s", again)
	}
}

func TestWebLinks(t *testing.T) {
	for url, want := range map[string]string{
		"https://github.com/a/b":         "https://github.com/a/b/blob/c/",
		"git@github.com:a/b.git":         "https://github.com/a/b/blob/c/",
		"https://gitlab.com/g/sub/r.git": "https://gitlab.com/g/sub/r/-/blob/c/",
		"https://example.com/r.git":      "",
	} {
		m := &model.Map{Repos: []model.RepoAt{{ID: "r", Commit: "c"}}}
		if got := view.Build(m, &facts.Snapshot{}, view.Project{Name: "p"}, url, nil, nil).Repo.Web; got != want {
			t.Errorf("%s: got %q, want %q", url, got, want)
		}
	}
}

func TestCodeLevel(t *testing.T) {
	m, snap := shop(t)
	snap.Files = append(snap.Files, facts.File{Path: "src/frontend/main_test.go", Facts: &facts.Facts{Lang: "go",
		Symbols: []facts.Symbol{{Kind: "func", Name: "TestMain", Line: 5, End: 5}}}})
	v := view.Build(m, snap, view.Project{Name: "shop"}, "", nil, nil)
	code := map[string]view.Code{}
	for _, c := range v.Code {
		if _, dup := code[c.ID]; dup {
			t.Errorf("duplicate code id %s", c.ID)
		}
		code[c.ID] = c
	}
	// Every code node hangs off an element or another code node.
	for _, c := range v.Code {
		if _, ok := code[c.Parent]; !ok && m.ElementByID(c.Parent) == nil {
			t.Errorf("%s: parent %s doesn't exist", c.ID, c.Parent)
		}
	}
	// Source files sit straight inside their element, named by their path below the element's folder; the rest go
	// in one flat "Other files" section.
	if c, ok := code["f:src/frontend/main.go"]; !ok || c.Parent != "shop.frontend" || c.Name != "main.go" {
		t.Errorf("frontend main.go: %+v", c)
	} else if !hasSymbol(c.Symbols, "func", "main") {
		t.Errorf("main.go declarations: %+v", c.Symbols)
	}
	if c := code["f:src/frontend/main_test.go"]; !c.Test || c.Parent != "shop.frontend" || code["s:src/frontend/main_test.go#TestMain"].Test != true {
		t.Errorf("test file and its declarations aren't marked: %+v", c)
	}
	if code["f:src/frontend/main.go"].Test || code["s:src/frontend/main.go#main"].Test {
		t.Error("main.go marked as a test")
	}
	if c, ok := code["f:src/frontend/genproto/shop.pb.go"]; !ok || c.Parent != "shop.frontend" || c.Name != "genproto/shop.pb.go" || !c.Gen {
		t.Errorf("generated file: %+v", c)
	}
	if c, ok := code["o:shop.frontend"]; !ok || c.Name != "Other files" || c.Kind != "folder" || c.Parent != "shop.frontend" {
		t.Errorf("frontend other files: %+v", c)
	}
	if c := code["f:src/frontend/Dockerfile"]; c.Parent != "o:shop.frontend" {
		t.Errorf("Dockerfile: %+v", c)
	}
	// Cart has map children; its own source files still sit straight inside it, next to them.
	if c := code["f:src/cart/src/CartService.cs"]; c.Parent != "shop.cart" || !hasSymbol(c.Symbols, "class", "CartService") {
		t.Errorf("CartService.cs: %+v", c)
	}
	for id, c := range code {
		if c.Kind == "folder" && !strings.HasPrefix(id, "o:") {
			t.Errorf("folder node %s", id)
		}
	}
	// Go imports land on the files of the imported package.
	found := false
	for _, l := range v.CodeLinks {
		if l.From == "f:src/frontend/main.go" && l.To == "f:src/frontend/genproto/shop.pb.go" && l.Kind == "import" {
			found = true
		}
	}
	if !found {
		t.Errorf("no import link main.go -> genproto: %+v", v.CodeLinks)
	}
	// The frontend's gRPC client links to the type that serves the service.
	found = false
	for _, l := range v.CodeLinks {
		if l.From == "s:src/frontend/main.go#main" && l.To == "s:src/cart/src/CartService.cs#CartService" && l.Kind == "grpc" {
			found = true
		}
	}
	if !found {
		t.Errorf("no code link main.go -> CartService.cs: %+v", v.CodeLinks)
	}

	// Declarations are nodes under their file, and calls between them are links.
	if c, ok := code["s:src/frontend/main.go#mustMapEnv"]; !ok || c.Kind != "symbol" || c.Parent != "f:src/frontend/main.go" || c.Decl != "func" || c.Line != 19 {
		t.Errorf("mustMapEnv declaration: %+v", c)
	}
	for _, l := range v.CodeLinks {
		if l.Kind == "call" || l.Kind == "rpc" {
			t.Errorf("call link without an index: %+v", l)
		}
	}
	if v.Index != nil {
		t.Errorf("index status without an index: %+v", v.Index)
	}
}

func hasSymbol(syms []view.CodeSymbol, kind, name string) bool {
	for _, s := range syms {
		if s.Kind == kind && s.Name == name && s.Line > 0 {
			return true
		}
	}
	return false
}

// TestIndexLinks checks how the calls an index found become links: each end lands on the declaration node of
// its line (or a few lines above it, where attributes go), calls to declarations Ortel doesn't show are dropped, a call
// through an interface keeps that mark unless the same call is also made directly, and units that weren't
// indexed say where to read how to set their tool up.
func TestIndexLinks(t *testing.T) {
	m, snap := shop(t)
	line := func(id string) int {
		for _, c := range view.Build(m, snap, view.Project{Name: "shop"}, "", nil, nil).Code {
			if c.ID == id {
				return c.Line
			}
		}
		t.Fatalf("no node %s", id)
		return 0
	}
	main, env := line("s:src/frontend/main.go#main"), line("s:src/frontend/main.go#mustMapEnv")
	// Two types in a file of the cart, for the class hierarchy.
	snap.Files = append(snap.Files, facts.File{Path: "src/cart/src/Store.cs", Facts: &facts.Facts{Lang: "csharp", Symbols: []facts.Symbol{
		{Kind: "interface", Name: "IStore", Line: 3, End: 5}, {Kind: "class", Name: "RedisStore", Line: 7, End: 10},
		{Kind: "method", Name: "RedisStore.GetCart", Line: 8, End: 9}}}},
		facts.File{Path: "src/frontend/cart_test.go", Facts: &facts.Facts{Lang: "go", Package: "main", Symbols: []facts.Symbol{{Kind: "func", Name: "TestCart", Line: 3, End: 5}}}})
	sub := view.Code{ID: "s:src/cart/src/Store.cs#RedisStore", Path: "src/cart/src/Store.cs", Line: 7, Decl: "class"}
	sup := view.Code{ID: "s:src/cart/src/Store.cs#IStore", Path: "src/cart/src/Store.cs", Line: 3, Decl: "interface"}
	subAt, supAt := index.Loc{File: sub.Path, Line: sub.Line}, index.Loc{File: sup.Path, Line: sup.Line}
	at := func(l int) index.Loc { return index.Loc{File: "src/frontend/main.go", Line: l} }
	g := &index.Graph{
		Manifest: &index.Manifest{Units: []index.UnitResult{
			{Unit: index.Unit{Lang: "go", Path: "src/frontend"}, Tool: "scip-go", Status: index.StatusOK, Index: "go-src-frontend.scip"},
			{Unit: index.Unit{Lang: "csharp", Path: "src/cart"}, Tool: "scip-dotnet", Status: index.StatusNoTool, Message: "dotnet is not installed"},
		}},
		Links: []index.Link{
			{From: at(main), To: at(env), Kind: "call", Via: "interface", Label: "mustMapEnv"},
			{From: at(main), To: at(env), Kind: "call", Label: "mustMapEnv"},
			{From: at(env), To: index.Loc{File: "src/frontend/genproto/shop.pb.go", Line: 3}, Kind: "call", Label: "X"},
			{From: at(main), To: index.Loc{File: "src/cart/src/Store.cs", Line: 8}, Kind: "rpc", Label: "CartService.GetCart"},
			{From: index.Loc{File: "src/frontend/cart_test.go", Line: 3}, To: index.Loc{File: "src/cart/src/Store.cs", Line: 8}, Kind: "rpc", Label: "CartService.GetCart"},
		},
		Supers: []index.Super{{From: subAt, To: &supAt, Label: "Base"}, {From: subAt, Label: "io.Writer"}},
		Uses:   []index.Use{{At: at(env), Lib: "cloud.google.com/go/profiler", Names: []string{"cloud.google.com/go", "cloud.google.com/go/profiler"}}},
	}
	// A relation whose evidence cites an import starts at the declarations that use the library.
	m.Relations = append(m.Relations, model.Relation{From: "shop.frontend", To: "shop.cart", Kind: "uses",
		Evidence: []model.Evidence{{Path: "src/frontend/main.go", Fact: "import:cloud.google.com/go/profiler"}}})
	// A relation whose evidence cites a gRPC server starts at the type whose methods serve the service, wherever
	// the index found it.
	m.Relations = append(m.Relations, model.Relation{From: "shop.cart", To: "shop.frontend", Kind: "exposes",
		Evidence: []model.Evidence{{Path: "src/cart/src/CartService.cs", Fact: "grpc-serves:CartService"}}})
	v := view.Build(m, snap, view.Project{Name: "shop"}, "", g, nil)
	if r := v.Relations[len(v.Relations)-2]; !reflect.DeepEqual(r.FromCode, []string{"s:src/frontend/main.go#mustMapEnv"}) {
		t.Errorf("relation from an import: %v", r.FromCode)
	}
	if r := v.Relations[len(v.Relations)-1]; !reflect.DeepEqual(r.FromCode, []string{"s:src/cart/src/Store.cs#RedisStore"}) {
		t.Errorf("relation from a gRPC server: %v", r.FromCode)
	}
	// The facts' gRPC client in main.go adds nothing: the index already follows main.go's calls to CartService.
	for _, l := range v.CodeLinks {
		if l.Kind == "grpc" && strings.HasPrefix(l.From, "s:src/frontend/main.go") {
			t.Errorf("facts gRPC link repeats an rpc link: %+v", l)
		}
	}
	for _, c := range v.Code {
		if c.ID == "s:src/frontend/main.go#mustMapEnv" && !reflect.DeepEqual(c.Libs, []string{"cloud.google.com/go/profiler"}) {
			t.Errorf("libraries used: %v", c.Libs)
		}
	}
	// A call over gRPC goes to the rpc card of the service shown in the element exposing it, and the rpc to the
	// method handling it; the exposes relation stands for that, drawn from the rpc to the method.
	card := "s:protos/shop.proto#CartService.GetCart"
	links := map[string]int{}
	for i, l := range v.CodeLinks {
		links[l.Kind+" "+l.From+" "+l.To] = i
	}
	rpc, okR := links["rpc s:src/frontend/main.go#main "+card]
	handles, okH := links["handles "+card+" s:src/cart/src/Store.cs#RedisStore.GetCart"]
	if !okR || !okH {
		t.Fatalf("gRPC links through the rpc card: %+v", v.CodeLinks)
	}
	if exp := v.Relations[len(v.Relations)-1]; !slices.Contains(exp.Links, handles) || slices.Contains(exp.Links, rpc) {
		t.Errorf("exposes relation links: %v (rpc %d, handles %d)", exp.Links, rpc, handles)
	}
	// A test calling the rpc tests the rpc and the method handling it.
	for _, c := range v.Code {
		if (c.ID == card || c.ID == "s:src/cart/src/Store.cs#RedisStore.GetCart") && !reflect.DeepEqual(c.TestedBy, []string{"s:src/frontend/cart_test.go#TestCart"}) {
			t.Errorf("%s tested by %v", c.ID, c.TestedBy)
		}
	}
	// A request to the rpc goes to the method handling it.
	for _, c := range v.Code {
		if c.ID == card && (c.Trace == nil || !reflect.DeepEqual(*c.Trace, view.Trace{Links: []int{handles}, Relations: []int{}, Nodes: []string{card, "s:src/cart/src/Store.cs#RedisStore.GetCart"}})) {
			t.Errorf("trace from the rpc: %+v", c.Trace)
		}
	}
	var calls []view.CodeLink
	for _, l := range v.CodeLinks {
		if l.Kind == "call" {
			calls = append(calls, l)
		}
	}
	want := view.CodeLink{From: "s:src/frontend/main.go#main", To: "s:src/frontend/main.go#mustMapEnv", Kind: "call", Labels: []string{"mustMapEnv"}, By: "index"}
	if len(calls) != 1 || !reflect.DeepEqual(calls[0], want) {
		t.Errorf("call links: %+v", calls)
	}
	var hier []view.CodeLink
	for _, l := range v.CodeLinks {
		if l.Kind == "extends" || l.Kind == "implements" {
			hier = append(hier, l)
		}
	}
	if len(hier) != 1 || hier[0].From != sub.ID || hier[0].To != sup.ID || hier[0].Kind != "implements" {
		t.Errorf("hierarchy links: %+v", hier)
	}
	for _, c := range v.Code {
		if c.ID == sub.ID && !reflect.DeepEqual(c.Supers, []string{"Base", "io.Writer"}) {
			t.Errorf("supertypes of %s: %v", c.ID, c.Supers)
		}
	}
	if v.Index == nil || len(v.Index.Units) != 2 {
		t.Fatalf("index status: %+v", v.Index)
	}
	if u := v.Index.Units[1]; u.Status != "no-tool" || !strings.HasSuffix(u.Docs, "docs/indexing.md#c-and-net") {
		t.Errorf("missing tool: %+v", u)
	}
	if u := v.Index.Units[0]; u.Docs != "" {
		t.Errorf("indexed unit has docs: %+v", u)
	}
	for _, c := range v.Code {
		switch c.ID {
		case "f:src/frontend/main.go":
			if c.NoIndex != nil {
				t.Errorf("indexed file marked: %+v", c.NoIndex)
			}
		case "f:src/cart/src/CartService.cs":
			if c.NoIndex == nil || c.NoIndex.Reason != "dotnet is not installed" || !strings.HasSuffix(c.NoIndex.Docs, "#c-and-net") {
				t.Errorf("unindexed file: %+v", c.NoIndex)
			}
		}
	}
	a, _ := jsonout.Marshal(v)
	f := filepath.Join(t.TempDir(), "view.json")
	os.WriteFile(f, a, 0o644)
	if r := validate.JSONFile(f, "view.schema.json"); !r.OK() {
		t.Errorf("view fails its schema: %v", r.Issues)
	}
}

func TestRole(t *testing.T) {
	goMain := &facts.Facts{Lang: "go", Package: "main", Main: true}
	goLib := &facts.Facts{Lang: "go", Package: "money"}
	pyScript := &facts.Facts{Lang: "python", Main: true}
	pyLib := &facts.Facts{Lang: "python"}
	java := &facts.Facts{Lang: "java", Main: true}
	cs := &facts.Facts{Lang: "csharp"}
	for _, c := range []struct {
		kind, name string
		fa         *facts.Facts
		test       bool
		want       string
	}{
		{"func", "main", goMain, false, "entry"},
		{"func", "main", goLib, false, ""},
		{"func", "init", goLib, false, "init"},
		{"method", "server.init", goLib, false, ""},
		{"func", "TestSum", goLib, true, "test"},
		{"func", "Test", goLib, true, "test"},
		{"func", "Testify", goLib, true, ""},
		{"func", "TestSum", goLib, false, ""},
		{"func", "BenchmarkSum", goLib, true, "test"},
		{"func", "main", pyScript, false, "entry"},
		{"func", "main", pyLib, false, ""},
		{"method", "EmailService.__init__", pyLib, false, "constructor"},
		{"func", "test_send", pyLib, true, "test"},
		{"method", "AdService.main", java, false, "entry"},
		{"method", "Program.Main", cs, false, "entry"},
		{"type", "main", goMain, false, ""},
	} {
		if got := view.Role(facts.Symbol{Kind: c.kind, Name: c.name}, c.fa, c.test); got != c.want {
			t.Errorf("Role(%s %s, %s, test=%v) = %q, want %q", c.kind, c.name, c.fa.Lang, c.test, got, c.want)
		}
	}
}

// Descriptions land on their elements, files and declarations; a file's are left out once the file has changed.
func TestTexts(t *testing.T) {
	m, snap := shop(t)
	blob := map[string]string{}
	for _, f := range snap.Files {
		blob[f.Path] = f.Blob
	}
	d := describe.New("shop")
	d.Elements["shop.frontend"] = "Serves the shop's web pages."
	d.Files["src/frontend/main.go"] = describe.FileText{Blob: blob["src/frontend/main.go"], Text: "Starts the server.", Symbols: map[string]string{"main": "Entry point."}}
	d.Files["src/cart/src/CartService.cs"] = describe.FileText{Blob: "old", Text: "Stale."}
	v := view.Build(m, snap, view.Project{Name: "shop"}, "", nil, d)
	texts := map[string]string{}
	for _, e := range v.Elements {
		texts[e.ID] = e.Text
	}
	for _, c := range v.Code {
		texts[c.ID] = c.Text
	}
	for id, want := range map[string]string{
		"shop.frontend": "Serves the shop's web pages.", "f:src/frontend/main.go": "Starts the server.",
		"s:src/frontend/main.go#main": "Entry point.", "f:src/cart/src/CartService.cs": "", "shop.cart": "",
	} {
		if texts[id] != want {
			t.Errorf("%s: %q, want %q", id, texts[id], want)
		}
	}
}

func TestTestedBy(t *testing.T) {
	m, snap := shop(t)
	snap.Files = append(snap.Files, facts.File{Path: "src/frontend/main_test.go", Facts: &facts.Facts{Lang: "go", Package: "main", Symbols: []facts.Symbol{
		{Kind: "func", Name: "TestRun", Line: 3, End: 6}, {Kind: "func", Name: "setup", Line: 8, End: 10}, {Kind: "func", Name: "helper", Line: 12, End: 14}}}},
		// A JavaScript test case: its callback's calls are loose in the index, and belong to it.
		facts.File{Path: "src/frontend/app.test.js", Facts: &facts.Facts{Lang: "js", Symbols: []facts.Symbol{{Kind: "func", Name: "converts USD", Detail: "test", Line: 2, End: 4}}}})
	var main, env int
	for _, c := range view.Build(m, snap, view.Project{Name: "shop"}, "", nil, nil).Code {
		switch c.ID {
		case "s:src/frontend/main.go#main":
			main = c.Line
		case "s:src/frontend/main.go#mustMapEnv":
			env = c.Line
		}
	}
	src := func(l int) index.Loc { return index.Loc{File: "src/frontend/main.go", Line: l} }
	tst := func(l int) index.Loc { return index.Loc{File: "src/frontend/main_test.go", Line: l} }
	g := &index.Graph{Manifest: &index.Manifest{}, Links: []index.Link{
		{From: tst(3), To: tst(8), Kind: "call", Label: "setup"},    // TestRun -> setup
		{From: tst(8), To: src(env), Kind: "call", Label: "env"},    // setup -> mustMapEnv
		{From: tst(3), To: src(main), Kind: "call", Label: "main"},  // TestRun -> main
		{From: tst(12), To: src(env), Kind: "call", Label: "env"},   // helper, which no test calls -> mustMapEnv
		{From: src(main), To: src(env), Kind: "call", Label: "env"}, // not from test code
		{From: index.Loc{File: "src/frontend/app.test.js", Line: 3}, To: src(main), Kind: "call", Label: "main", Loose: true},
		{From: index.Loc{File: "src/frontend/app.test.js", Line: 9}, To: src(env), Kind: "call", Label: "env", Loose: true}, // in no test
	}}
	tested := map[string][]string{}
	for _, c := range view.Build(m, snap, view.Project{Name: "shop"}, "", g, nil).Code {
		if c.TestedBy != nil {
			tested[c.ID] = c.TestedBy
		}
	}
	run, helper, js := "s:src/frontend/main_test.go#TestRun", "s:src/frontend/main_test.go#helper", "s:src/frontend/app.test.js#converts USD"
	want := map[string][]string{"s:src/frontend/main.go#main": {js, run}, "s:src/frontend/main.go#mustMapEnv": {run, helper}}
	if !reflect.DeepEqual(tested, want) {
		t.Errorf("tested by: %v", tested)
	}
}

func TestBuildLinks(t *testing.T) {
	// The fixture's skaffold file builds frontend and cart; only frontend's image is run by a manifest it can read.
	m, snap := shop(t)
	m.Elements[0].Paths = []string{"*", "kubernetes/"}
	v := view.Build(m, snap, view.Project{Name: "shop"}, "", nil, nil)
	var got []string
	for _, l := range v.CodeLinks {
		if l.Kind == "build" || l.Kind == "image" {
			got = append(got, l.Kind+" "+l.From+" "+l.To+" "+strings.Join(l.Labels, ","))
		}
	}
	want := []string{
		"build s:skaffold.yaml#cart f:src/cart/src/Dockerfile Dockerfile",
		"build s:skaffold.yaml#frontend f:src/frontend/Dockerfile Dockerfile",
		"image s:skaffold.yaml#frontend s:kubernetes/frontend.yaml#Deployment/frontend frontend",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("build links: %q", got)
	}
}
