package view_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dsypniewski/ortel/internal/facts"
	"github.com/dsypniewski/ortel/internal/gitx"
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
	v := view.Build(m, snap, view.Project{Name: "shop", Title: "Shop"}, "https://github.com/acme/shop.git")

	if v.Repo.Web != "https://github.com/acme/shop/blob/"+snap.Commit+"/" || v.Repo.LineStyle != "github" {
		t.Errorf("web link: %q %q", v.Repo.Web, v.Repo.LineStyle)
	}
	el := map[string]view.Element{}
	for _, e := range v.Elements {
		el[e.ID] = e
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
	found := false
	for _, d := range v.Derived {
		if d.From == "shop.frontend" && d.To == "shop.cart" && d.Kind == "grpc" {
			found = true
			if len(d.Evidence) == 0 || d.Evidence[0].Path != "src/frontend/main.go" {
				t.Errorf("derived evidence: %+v", d.Evidence)
			}
		}
		if d.From == d.To {
			t.Errorf("self arrow: %+v", d)
		}
	}
	if !found {
		t.Errorf("no derived gRPC arrow frontend -> cart: %+v", v.Derived)
	}

	// Deterministic, and valid against its schema.
	a, _ := jsonout.Marshal(v)
	b, _ := jsonout.Marshal(view.Build(m, snap, view.Project{Name: "shop", Title: "Shop"}, "https://github.com/acme/shop.git"))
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
	v := view.Build(m, snap, view.Project{Name: "shop"}, "file:///x")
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
		if got := view.Build(m, &facts.Snapshot{}, view.Project{Name: "p"}, url).Repo.Web; got != want {
			t.Errorf("%s: got %q, want %q", url, got, want)
		}
	}
}

func TestCodeLevel(t *testing.T) {
	m, snap := shop(t)
	v := view.Build(m, snap, view.Project{Name: "shop"}, "")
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
	// The frontend's gRPC client links to the file that serves the service.
	found = false
	for _, l := range v.CodeLinks {
		if l.From == "f:src/frontend/main.go" && l.To == "f:src/cart/src/CartService.cs" && l.Kind == "grpc" {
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
	found = false
	for _, l := range v.CodeLinks {
		if l.Kind == "call" && l.From == "s:src/frontend/main.go#main" && l.To == "s:src/frontend/main.go#mustMapEnv" {
			found = true
		}
		if l.Kind == "call" && l.From == l.To {
			t.Errorf("self call link: %+v", l)
		}
	}
	if !found {
		t.Errorf("no call link main -> mustMapEnv: %+v", v.CodeLinks)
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

// TestCallLinks checks the call matching that goes past one name: a gRPC method called on a client reaches the
// method that serves it in another element, even when the service is registered in a different file, and a
// method name that fits a few declarations gets a link to each, marked maybe.
func TestCallLinks(t *testing.T) {
	src := testrepo.New(t, map[string]string{
		"protos/shop.proto": "syntax = \"proto3\";\npackage shop;\nservice CartService {\n  rpc GetCart(Req) returns (Cart) {}\n}\nmessage Req {}\nmessage Cart {}\n",
		"web/go.mod":        "module example.com/web\n\ngo 1.22\n",
		"web/main.go": `package main

import (
	pb "example.com/web/genproto"
	"example.com/web/check"
)

func show(p check.Payload) {
	c := pb.NewCartServiceClient(nil)
	c.GetCart(nil)
	p.Validate()
}
`,
		"web/check/check.go": "package check\n\ntype Payload interface{ Validate() error }\ntype A struct{}\ntype B struct{}\n\nfunc (A) Validate() error { return nil }\nfunc (B) Validate() error { return nil }\n",
		"cart/go.mod":        "module example.com/cart\n\ngo 1.22\n",
		"cart/main.go":       "package main\n\nfunc main() {\n\tpb.RegisterCartServiceServer(nil, &server{})\n}\n",
		"cart/handlers.go":   "package main\n\ntype server struct{}\n\nfunc (s *server) GetCart(ctx any, r any) (any, error) { return nil, nil }\n",
	})
	cache := t.TempDir()
	repo, _, err := gitx.CloneOrFetch(src.URL(), filepath.Join(cache, "x.git"))
	if err != nil {
		t.Fatal(err)
	}
	snap, _, err := facts.Build(repo, "x", "main", facts.Options{CacheDir: cache, Project: "x"})
	if err != nil {
		t.Fatal(err)
	}
	ev := []model.Evidence{{Path: "web/main.go"}}
	m := &model.Map{
		Format:   model.FormatVersion,
		Repos:    []model.RepoAt{{ID: "x", Commit: snap.Commit, Tree: snap.Tree}},
		Analysis: model.Analysis{Job: "map-x-1", Brief: "map@2", Tool: "test", Facts: "x"},
		Elements: []model.Element{
			{ID: "x", Kind: model.System, Name: "X", Summary: "X.", Paths: []string{"*"}},
			{ID: "x.web", Kind: model.Container, Parent: "x", Name: "Web", Summary: "Web.", Paths: []string{"web/"}, Evidence: ev},
			{ID: "x.cart", Kind: model.Container, Parent: "x", Name: "Cart", Summary: "Cart.", Paths: []string{"cart/"}, Evidence: ev},
		},
	}
	v := view.Build(m, snap, view.Project{Name: "x"}, "")
	got := map[string]view.CodeLink{}
	for _, l := range v.CodeLinks {
		got[l.From+" "+l.To] = l
	}
	if l, ok := got["s:web/main.go#show s:cart/handlers.go#server.GetCart"]; !ok || l.Kind != "rpc" || l.Maybe {
		t.Errorf("rpc link: %+v (all: %+v)", l, v.CodeLinks)
	}
	for _, to := range []string{"s:web/check/check.go#A.Validate", "s:web/check/check.go#B.Validate"} {
		if l, ok := got["s:web/main.go#show "+to]; !ok || l.Kind != "call" || !l.Maybe {
			t.Errorf("maybe link to %s: %+v (all: %+v)", to, l, v.CodeLinks)
		}
	}
}
