package facts

import (
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dsypniewski/ortel/internal/gitx"
	"github.com/dsypniewski/ortel/internal/testrepo"
)

func extract(t *testing.T, path string) Facts {
	t.Helper()
	e := Pick(path)
	if e == nil {
		t.Fatalf("no extractor for %s", path)
	}
	f := e.Extract([]byte(testrepo.Shop[path]))
	f.normalize()
	if len(f.Errors) > 0 {
		t.Errorf("%s: errors %v", path, f.Errors)
	}
	return f
}

func refs(f Facts, kind string) []string {
	var out []string
	for _, r := range f.Refs {
		if r.Kind == kind {
			out = append(out, r.Value)
		}
	}
	return out
}

func syms(f Facts, kind string) []string {
	var out []string
	for _, s := range f.Symbols {
		if s.Kind == kind {
			out = append(out, s.Name+tern(s.Detail != "", " "+s.Detail, ""))
		}
	}
	return out
}

func deps(f Facts) []string {
	var out []string
	for _, d := range f.Deps {
		out = append(out, strings.TrimSpace(strings.TrimSpace(d.Name+" "+d.Version)+tern(d.Scope != "", " ("+d.Scope+")", "")))
	}
	return out
}

func tern(c bool, a, b string) string {
	if c {
		return a
	}
	return b
}

func eq(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s:\n got  %q\n want %q", what, got, want)
	}
}

func TestGo(t *testing.T) {
	f := extract(t, "src/frontend/main.go")
	if f.Package != "main" || !f.Main || f.Generated {
		t.Errorf("package/main/generated: %+v", f)
	}
	eq(t, "imports", f.Imports, []string{"example.com/shop/frontend/genproto", "net/http", "os"})
	eq(t, "env", refs(f, "env-read"), []string{"CART_SERVICE_ADDR", "CHECKOUT_SERVICE_ADDR", "PORT"})
	eq(t, "calls", refs(f, "grpc-calls"), []string{"CartService"})
	for _, r := range f.Refs {
		if r.Kind == "grpc-calls" && !slices.Equal(r.Lines, []int{13}) {
			t.Errorf("gRPC client line: %+v", r)
		}
	}
	eq(t, "routes", refs(f, "http-route"), []string{"/cart", "/product"})

	g := extract(t, "src/frontend/genproto/shop.pb.go")
	if !g.Generated || len(g.Refs) != 0 {
		t.Errorf("generated stub: %+v", g)
	}
	m := extract(t, "src/frontend/go.mod")
	if m.Name != "example.com/shop/frontend" {
		t.Errorf("module %q", m.Name)
	}
	eq(t, "go.mod deps", deps(m), []string{"go 1.22 (build)", "golang.org/x/net v0.20.0 (indirect)", "google.golang.org/grpc v1.60.0"})
}

func TestProto(t *testing.T) {
	f := extract(t, "protos/shop.proto")
	if f.Package != "shop" {
		t.Errorf("package %q", f.Package)
	}
	eq(t, "imports", f.Imports, []string{"google/protobuf/empty.proto"})
	eq(t, "services", syms(f, "proto-service"), []string{"CartService"})
	eq(t, "rpcs", syms(f, "proto-rpc"), []string{"CartService.AddItem AddItemRequest -> Empty", "CartService.GetCart GetCartRequest -> stream Cart"})
	eq(t, "messages", syms(f, "proto-message"), []string{"AddItemRequest string user_id = 1; Item item = 2", "AddItemRequest.Item string id = 1", "Cart repeated string items = 1", "Empty", "GetCartRequest string user_id = 1"})
	// Fields of a oneof belong to its message; map types, options and reserved numbers are read as written.
	odd := extractProto([]byte("message M { map<string, int32> counts = 1 [deprecated = true]; reserved 2; oneof x { int32 a = 3; } option (o) = true; }"))
	eq(t, "message fields", syms(odd, "proto-message"), []string{"M map<string, int32> counts = 1; int32 a = 3"})
	eq(t, "enums", syms(f, "proto-enum"), []string{"Color"})
}

func TestTerraform(t *testing.T) {
	f := extract(t, "terraform/main.tf")
	eq(t, "resources", syms(f, "tf-resource"), []string{"google_container_cluster.shop"})
	eq(t, "data", syms(f, "tf-data"), []string{"google_project.p"})
	eq(t, "modules", syms(f, "tf-module"), []string{"redis ./modules/redis"})
	eq(t, "vars", append(syms(f, "tf-variable"), syms(f, "tf-output")...), []string{"env", "cluster"})
	eq(t, "deps", deps(f), []string{"hashicorp/google ~> 5.0 (provider)", "terraform >= 1.5 (build)"})
}

func TestOtherLanguages(t *testing.T) {
	py := extract(t, "src/email/email_server.py")
	if !py.Main {
		t.Error("python main not found")
	}
	eq(t, "py imports", py.Imports, []string{"concurrent", "grpc", "os", "shop_pb2_grpc"})
	eq(t, "py env", refs(py, "env-read"), []string{"PORT"})
	eq(t, "py serves", refs(py, "grpc-serves"), []string{"EmailService"})
	eq(t, "py calls", refs(py, "grpc-calls"), []string{"CartService"})
	if py.Refs[0].Kind != "env-read" || len(py.Refs) < 3 {
		t.Errorf("python refs: %+v", py.Refs)
	}
	for _, r := range py.Refs {
		if r.Kind == "grpc-calls" && !slices.Equal(r.Lines, []int{7}) || r.Kind == "grpc-serves" && !slices.Equal(r.Lines, []int{6}) {
			t.Errorf("python gRPC line: %+v", r)
		}
	}
	if g := extract(t, "src/email/shop_pb2_grpc.py"); !g.Generated || len(g.Refs) != 0 {
		t.Errorf("generated python: %+v", g)
	}
	eq(t, "requirements", deps(extract(t, "src/email/requirements.txt")), []string{"grpcio ==1.60.0", "jinja2 >=3.0"})

	js := extract(t, "src/currency/server.js")
	eq(t, "js imports", js.Imports, []string{"./x", "@grpc/grpc-js"})
	eq(t, "js env", refs(js, "env-read"), []string{"PORT"})
	eq(t, "js serves", refs(js, "grpc-serves"), []string{"CurrencyService"})
	pj := extract(t, "src/currency/package.json")
	if pj.Name != "currency" || !pj.Main {
		t.Errorf("package.json: %+v", pj)
	}
	eq(t, "npm deps", deps(pj), []string{"@grpc/grpc-js ^1.9.0", "mocha 10 (dev)"})

	java := extract(t, "src/ads/src/main/java/shop/AdService.java")
	if java.Package != "shop" || !java.Main {
		t.Errorf("java: %+v", java)
	}
	eq(t, "java env", refs(java, "env-read"), []string{"PORT"})
	eq(t, "java serves", refs(java, "grpc-serves"), []string{"AdService"})
	gr := extract(t, "src/ads/build.gradle")
	eq(t, "gradle deps", deps(gr), []string{"com.google.guava:guava 33.0", "com.google.protobuf 0.9.4 (build)", "io.grpc:grpc-stub 1.60.0", "junit:junit 4.13 (test)"})

	cs := extract(t, "src/cart/src/CartService.cs")
	if cs.Package != "cart.services" {
		t.Errorf("namespace %q", cs.Package)
	}
	eq(t, "cs env", refs(cs, "env-read"), []string{"REDIS_ADDR"})
	eq(t, "cs serves", refs(cs, "grpc-serves"), []string{"CartService"})
	pr := extract(t, "src/cart/src/cart.csproj")
	if !pr.Main {
		t.Error("web project should be an entry point")
	}
	eq(t, "csproj deps", deps(pr), []string{"Grpc.AspNetCore 2.60.0", "Microsoft.NET.Sdk.Web (build)", "dotnet net8.0 (build)"})
	eq(t, "csproj protos", refs(pr, "resource"), []string{"protos/Cart.proto"})
}

func TestDeploy(t *testing.T) {
	d := extract(t, "src/frontend/Dockerfile")
	eq(t, "base images", refs(d, "base-image"), []string{"gcr.io/distroless/static", "golang:1.22"})
	eq(t, "stages", syms(d, "docker-stage"), []string{"builder golang:1.22"})
	eq(t, "expose", refs(d, "port"), []string{"8080"})

	k := extract(t, "kubernetes/frontend.yaml")
	if k.Lang != "kubernetes" {
		t.Errorf("lang %q", k.Lang)
	}
	eq(t, "objects", syms(k, "k8s-object"), []string{"Deployment/frontend", "Service/frontend"})
	eq(t, "images", refs(k, "image"), []string{"frontend"})
	eq(t, "env", refs(k, "env-set"), []string{"CART_SERVICE_ADDR=cart:7070", "SECRET="})
	eq(t, "ports", refs(k, "port"), []string{"8080", "frontend:80"})

	ku := extract(t, "kubernetes/kustomization.yaml")
	eq(t, "kustomize", append([]string{ku.Lang}, refs(ku, "resource")...), []string{"kustomize", "frontend.yaml"})
	eq(t, "kustomize patch", append(syms(ku, "k8s-patch"), refs(ku, "env-set")...), []string{"Deployment/frontend", "REDIS_ADDR=memorystore:6379"})

	sk := extract(t, "skaffold.yaml")
	eq(t, "skaffold", syms(sk, "build-artifact"), []string{"cart src/cart/src/Dockerfile", "frontend src/frontend/Dockerfile"})
	eq(t, "skaffold manifests", refs(sk, "resource"), []string{"kubernetes"})

	h := extract(t, "chart/templates/cart.yaml")
	if h.Lang != "yaml-template" {
		t.Errorf("lang %q", h.Lang)
	}
	eq(t, "helm objects", syms(h, "k8s-object"), []string{"Deployment/{{ .Values.cart.name }}"})
	eq(t, "helm images", refs(h, "image"), []string{"{{ .Values.images.repository }}/cart"})
	if c := extract(t, "chart/Chart.yaml"); c.Lang != "helm-chart" || c.Name != "shop" {
		t.Errorf("chart: %+v", c)
	}
	w := extract(t, ".github/workflows/ci.yaml")
	eq(t, "workflow", append(syms(w, "workflow-job"), refs(w, "action")...), []string{"test", "actions/checkout@v4"})
}

func TestPickSkipsVendoredAndUnknown(t *testing.T) {
	for _, p := range []string{"vendor/x/x.go", "a/node_modules/b/index.js", "README.md", "docs/logo.png", "x.d.ts"} {
		if e := Pick(p); e != nil {
			t.Errorf("%s: picked %s", p, e.ID)
		}
	}
}

func TestExcluded(t *testing.T) {
	pats := []string{"docs/", "*.pb.go", "src/big/**", "generated/"}
	for p, want := range map[string]bool{
		"docs/a.md": true, "x/docs/a.md": true, "src/a/demo.pb.go": true, "src/big/x.go": true,
		"src/bigger/x.go": false, "a/generated/b.go": true, "main.go": false,
	} {
		if got := Excluded(p, pats); got != want {
			t.Errorf("Excluded(%s) = %v, want %v", p, got, want)
		}
	}
}

func TestBuild(t *testing.T) {
	files := maps.Clone(testrepo.Shop)
	files["src/gen/big.go"] = "package gen\n\n// " + strings.Repeat("x", 3000) + "\n"
	src := testrepo.New(t, files)
	cache := t.TempDir()
	repo, cloned, err := gitx.CloneOrFetch(src.URL(), filepath.Join(cache, "repos", "shop", "shop.git"))
	if err != nil || !cloned {
		t.Fatalf("clone: %v %v", cloned, err)
	}
	opt := Options{CacheDir: cache, Project: "shop", Exclude: []string{"src/big/"}, MaxBlobSize: 2000}
	snap, st, err := Build(repo, "shop", "main", opt)
	if err != nil {
		t.Fatal(err)
	}
	if st.Fetched == 0 || st.FromCache != 0 || st.SnapshotHit {
		t.Errorf("first build stats: %+v", st)
	}
	if snap.Summary.Files != len(files) || snap.Summary.Excluded != 1 {
		t.Errorf("summary: %+v", snap.Summary)
	}
	byPath := map[string]File{}
	for _, f := range snap.Files {
		byPath[f.Path] = f
	}
	if f := byPath["src/gen/big.go"]; !strings.HasPrefix(f.Skipped, "too large") {
		t.Errorf("big.go should be over the 2000-byte test limit: %+v", f)
	}
	if f := byPath["README.md"]; f.Extractor != "" || f.Facts != nil || f.Blob == "" {
		t.Errorf("README: %+v", f)
	}
	if f := byPath["src/big/big.go"]; f.Skipped != "excluded" {
		t.Errorf("excluded file: %+v", f)
	}

	var units []string
	for _, u := range snap.Units {
		units = append(units, u.Kind+" "+u.Name+" "+u.Path)
	}
	eq(t, "units", units, []string{
		"container-image cart src/cart/src/Dockerfile",
		"container-image frontend src/frontend/Dockerfile",
		"dotnet-project cart src/cart/src",
		"go-binary frontend src/frontend",
		"go-module example.com/shop/frontend src/frontend",
		"gradle-project ads src/ads",
		"helm-chart shop chart",
		"k8s-workload {{ .Values.cart.name }} chart/templates/cart.yaml",
		"k8s-workload frontend kubernetes/frontend.yaml",
		"kustomization kubernetes kubernetes",
		"node-package currency src/currency",
		"python-app email src/email",
		"terraform-module terraform terraform",
	})

	first, _ := os.ReadFile(st.Path)

	// Same tree again: the snapshot is reused as is.
	if _, st2, err := Build(repo, "shop", "main", opt); err != nil || !st2.SnapshotHit {
		t.Errorf("second build: %+v %v", st2, err)
	}
	// Without the snapshot, every file comes from the blob cache and the bytes are identical.
	os.Remove(st.Path)
	_, st3, err := Build(repo, "shop", "main", opt)
	if err != nil || st3.FromCache != st3.Read-1 || st3.Fetched != 0 { // big.go is never cached
		t.Errorf("rebuild from blob cache: %+v %v", st3, err)
	}
	again, _ := os.ReadFile(st.Path)
	if !bytes.Equal(first, again) {
		t.Error("rebuilding gave different bytes")
	}

	// A new commit: only the changed file is read; the old commit stays readable.
	src.Commit("add redis", map[string]string{"src/frontend/main.go": strings.Replace(testrepo.Shop["src/frontend/main.go"], `"PORT"`, `"HTTP_PORT"`, 1)})
	if _, _, err := gitx.CloneOrFetch(src.URL(), repo.Dir); err != nil {
		t.Fatal(err)
	}
	snap4, st4, err := Build(repo, "shop", "main", opt)
	if err != nil {
		t.Fatal(err)
	}
	if st4.Read-st4.FromCache != 2 || st4.Fetched != 1 { // main.go, plus big.go which is never cached
		t.Errorf("incremental build: %+v", st4)
	}
	for _, f := range snap4.Files {
		if f.Path == "src/frontend/main.go" && !slices.Contains(refs(*f.Facts, "env-read"), "HTTP_PORT") {
			t.Errorf("new facts not picked up: %+v", f.Facts)
		}
	}
	if old, _, err := Build(repo, "shop", "main~1", opt); err != nil || old.Commit == snap4.Commit {
		t.Errorf("old commit: %v", err)
	}
}

func TestIsTestFile(t *testing.T) {
	for p, want := range map[string]bool{
		"svc/main.go": false, "svc/main_test.go": true, "svc/testdata/in.json": true,
		"app/test_views.py": true, "app/views_test.py": true, "app/conftest.py": true, "app/views.py": false,
		"web/cart.test.ts": true, "web/cart.spec.js": true, "web/__tests__/x.js": true, "web/cart.ts": false,
		"ads/src/test/java/AdTest.java": true, "ads/src/main/java/AdServiceTests.java": true, "ads/src/main/java/Ad.java": false,
		"cart/tests/CartTests.cs": true, "cart/Cart.Tests/Fixture.cs": true, "cart/src/Contest.cs": false,
		"e2e/run.sh": true, "docs/testing.md": false,
	} {
		if got := IsTestFile(p); got != want {
			t.Errorf("IsTestFile(%q) = %v, want %v", p, got, want)
		}
	}
}
