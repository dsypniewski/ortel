package model

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/dsypniewski/ortel/internal/facts"
	"github.com/dsypniewski/ortel/internal/gitx"
	"github.com/dsypniewski/ortel/internal/testrepo"
)

func TestOwners(t *testing.T) {
	m := &Map{Elements: []Element{
		{ID: "s", Paths: []string{"*", "src/", "docs/"}},
		{ID: "s.cart", Paths: []string{"src/cart/"}},
		{ID: "s.cart.store", Paths: []string{"src/cart/store/"}},
		{ID: "s.k8s", Paths: []string{"deploy/*.yaml", "src/cart/Dockerfile"}},
		{ID: "s.other", Paths: []string{"deploy/*.yaml"}},
	}}
	files := []string{"README.md", "src/x.go", "src/cart/main.go", "src/cart/store/redis.go", "src/cart/Dockerfile", "deploy/a.yaml", "deploy/sub/b.yaml", "docs/a/b.md"}
	owners, ties := Owners(m, files)
	want := map[string]string{
		"README.md": "s", "src/x.go": "s", "src/cart/main.go": "s.cart", "src/cart/store/redis.go": "s.cart.store",
		"src/cart/Dockerfile": "s.k8s", "docs/a/b.md": "s",
	}
	for f, el := range want {
		if owners[f].Element != el {
			t.Errorf("%s: owner %q, want %q", f, owners[f].Element, el)
		}
	}
	if _, ok := owners["deploy/sub/b.yaml"]; ok {
		t.Error("a glob's * must not cross folders")
	}
	if got := ties["deploy/a.yaml"]; strings.Join(got, ",") != "s.k8s,s.other" {
		t.Errorf("ties: %v", ties)
	}
}

func TestCheckPattern(t *testing.T) {
	for p, bad := range map[string]bool{"src/": false, "*": false, "a/*.yaml": false, "a/b.go": false,
		"/": true, "**": true, "src/**/x": true, "./src/": true, "/abs": true, "a\\b": true, "[": true} {
		if got := CheckPattern(p) != ""; got != bad {
			t.Errorf("CheckPattern(%q) bad=%v, want %v (%s)", p, got, bad, CheckPattern(p))
		}
	}
}

// goodMap is a valid map of testrepo.Shop.
func goodMap(commit, tree string) *Proposal {
	return &Proposal{Map: Map{
		Format:   FormatVersion,
		Repos:    []RepoAt{{ID: "shop", Commit: commit, Tree: tree}},
		Analysis: Analysis{Job: "map-shop-1", Brief: "map@1", Tool: "test", Facts: "x"},
		Elements: []Element{
			{ID: "shop", Kind: System, Name: "Shop", Summary: "A shop.", Paths: []string{"*", ".github/", "docs/", "chart/", "terraform/", "skaffold.yaml", "vendor/", "src/big/"}},
			{ID: "shop.frontend", Kind: Container, Parent: "shop", Name: "Frontend", Summary: "Web UI.", Paths: []string{"src/frontend/"},
				Evidence: []Evidence{{Path: "src/frontend/main.go", Fact: "main:true"}}},
			{ID: "shop.cart", Kind: Container, Parent: "shop", Name: "Cart", Summary: "Carts.", Paths: []string{"src/cart/"},
				Evidence: []Evidence{{Path: "src/cart/src/CartService.cs", Fact: "grpc-serves:CartService"}}},
			{ID: "shop.cart.api", Kind: Interface, Parent: "shop.cart", Name: "CartService", Summary: "gRPC API.", Paths: []string{"protos/"},
				Evidence: []Evidence{{Path: "protos/shop.proto", Fact: "proto-service:CartService"}}},
			{ID: "shop.email", Kind: Container, Parent: "shop", Name: "Email", Summary: "Emails.", Paths: []string{"src/email/"},
				Evidence: []Evidence{{Path: "src/email/email_server.py"}}},
			{ID: "shop.currency", Kind: Container, Parent: "shop", Name: "Currency", Summary: "Rates.", Paths: []string{"src/currency/"},
				Evidence: []Evidence{{Path: "src/currency/server.js", Fact: "grpc-serves:CurrencyService"}}},
			{ID: "shop.ads", Kind: Container, Parent: "shop", Name: "Ads", Summary: "Ads.", Paths: []string{"src/ads/"},
				Evidence: []Evidence{{Path: "src/ads/build.gradle"}}},
			{ID: "shop.k8s", Kind: InfraResource, Parent: "shop", Name: "Kubernetes", Summary: "Manifests.", Paths: []string{"kubernetes/"},
				Evidence: []Evidence{{Path: "kubernetes/frontend.yaml", Fact: "k8s-object:Deployment/frontend"}}},
			{ID: "shopper", Kind: Actor, Name: "Shopper", Summary: "Buys things.", Evidence: []Evidence{{Path: "README.md"}}},
		},
		Relations: []Relation{
			{From: "shop.frontend", To: "shop.cart", Kind: "calls", Protocol: "grpc", Evidence: []Evidence{
				{Path: "src/frontend/main.go", Fact: "grpc-calls:CartService"},
				{Path: "kubernetes/frontend.yaml", Fact: "env-set:CART_SERVICE_ADDR=cart:7070"}}},
			{From: "shop.k8s", To: "shop.frontend", Kind: "deploys", Evidence: []Evidence{{Path: "kubernetes/frontend.yaml", Fact: "image:frontend"}}},
			{From: "shopper", To: "shop.frontend", Kind: "uses", Inferred: true},
			{From: "shop.cart", To: "shop.cart.api", Kind: "exposes", Evidence: []Evidence{{Path: "src/cart/src/CartService.cs", Fact: "grpc-serves:CartService"}}},
		},
	}}
}

func shopSnapshot(t *testing.T) *facts.Snapshot {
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
	return snap
}

func messages(issues []Issue) string {
	var b strings.Builder
	for _, i := range issues {
		b.WriteString(i.String() + "\n")
	}
	return b.String()
}

func TestCheckGoodMap(t *testing.T) {
	snap := shopSnapshot(t)
	p := goodMap(snap.Commit, snap.Tree)
	if issues := Check(p, &Registry{}, snap, nil); Errors(issues) > 0 || len(issues) > 0 {
		t.Fatalf("good map has issues:\n%s", messages(issues))
	}
	// A fact that names a declaration says where it is.
	p.Relations[0].Evidence = append(p.Relations[0].Evidence, Evidence{Path: "protos/shop.proto", Fact: "proto-service:CartService"}, Evidence{Path: "terraform/main.tf", Fact: "tf-resource:google_container_cluster.shop"})
	if issues := Check(p, &Registry{}, snap, nil); len(issues) > 0 {
		t.Fatalf("declaration facts:\n%s", messages(issues))
	}
}

func TestCheckFindsMistakes(t *testing.T) {
	snap := shopSnapshot(t)
	cases := []struct {
		name string
		edit func(p *Proposal)
		want string
	}{
		{"bad id", func(p *Proposal) { p.Elements[1].ID = "Shop.Frontend" }, "lowercase dot-separated"},
		{"duplicate id", func(p *Proposal) { p.Elements[2].ID = "shop.frontend" }, "used by two elements"},
		{"unknown kind", func(p *Proposal) { p.Elements[1].Kind = "service" }, `unknown kind "service"`},
		{"missing parent", func(p *Proposal) { p.Elements[1].Parent = "nope" }, `parent "nope" doesn't exist`},
		{"container at top", func(p *Proposal) { p.Elements[1].Parent = "" }, "a container needs a parent"},
		{"wrong parent kind", func(p *Proposal) { p.Elements[3].Parent = "shop.k8s" }, "can't sit inside a infra_resource"},
		{"actor with parent", func(p *Proposal) { p.Elements[8].Parent = "shop" }, "sits at the top level"},
		{"actor owns files", func(p *Proposal) { p.Elements[8].Paths = []string{"docs/"} }, "can't own files"},
		{"no evidence", func(p *Proposal) { p.Elements[1].Evidence = nil }, "needs evidence"},
		{"no summary", func(p *Proposal) { p.Elements[1].Summary = " " }, "needs a summary"},
		{"no system", func(p *Proposal) { p.Elements[0].Kind = Container; p.Elements[0].Parent = "" }, "needs a system element"},
		{"loop", func(p *Proposal) {
			p.Elements[3].Parent = "shop.cart"
			p.Elements = append(p.Elements, Element{ID: "x.a", Kind: Component, Parent: "x.b", Name: "a", Summary: "a", Evidence: []Evidence{{Path: "README.md"}}},
				Element{ID: "x.b", Kind: Component, Parent: "x.a", Name: "b", Summary: "b", Evidence: []Evidence{{Path: "README.md"}}})
		}, "parents form a loop"},
		{"catch-all", func(p *Proposal) { p.Elements[0].Paths = append(p.Elements[0].Paths, "**") }, "catch-all"},
		{"stale path", func(p *Proposal) { p.Elements[1].Paths = append(p.Elements[1].Paths, "src/gone/") }, `"src/gone/" matches no file`},
		{"unplaced files", func(p *Proposal) { p.Elements[6].Paths = nil }, "2 of 27 files have no owner"},
		{"tie", func(p *Proposal) { p.Elements[2].Paths = append(p.Elements[2].Paths, "src/frontend/") }, "claimed by two elements"},
		{"missing evidence file", func(p *Proposal) { p.Elements[1].Evidence[0].Path = "src/frontend/nope.go" }, "no such file"},
		{"fact not in file", func(p *Proposal) { p.Elements[2].Evidence[0].Fact = "grpc-serves:Nope" }, `don't include "grpc-serves:Nope"`},
		{"bad lines", func(p *Proposal) { p.Elements[1].Evidence[0].Lines = "a-b" }, "should look like 12 or 12-40"},
		{"evidence with no place in the code", func(p *Proposal) {
			p.Relations[0].Evidence[0] = Evidence{Path: "src/frontend/main.go", Note: "calls the cart"}
		}, "say where in the code it happens"},
		{"relation to nothing", func(p *Proposal) { p.Relations[0].To = "shop.nope" }, `to "shop.nope" isn't an element`},
		{"relation without evidence", func(p *Proposal) { p.Relations[1].Evidence = nil }, `needs evidence, or "inferred": true`},
		{"duplicate relation", func(p *Proposal) { p.Relations = append(p.Relations, p.Relations[1]) }, "listed twice"},
		{"wrong commit", func(p *Proposal) { p.Repos[0].Commit = strings.Repeat("a", 40) }, "but the facts are for"},
		{"two repos", func(p *Proposal) { p.Repos = append(p.Repos, p.Repos[0]) }, "exactly one repository"},
		{"interface nobody exposes", func(p *Proposal) { p.Relations = p.Relations[:3] }, "an interface nothing exposes"},
		{"unused datastore", func(p *Proposal) {
			p.Elements = append(p.Elements, Element{ID: "shop.redis", Kind: Datastore, Parent: "shop", Name: "Redis", Summary: "r", Evidence: []Evidence{{Path: "README.md"}}})
		}, "a datastore nothing reads"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := goodMap(snap.Commit, snap.Tree)
			c.edit(p)
			issues := Check(p, &Registry{}, snap, nil)
			if !strings.Contains(messages(issues), c.want) {
				t.Errorf("want an issue containing %q, got:\n%s", c.want, messages(issues))
			}
		})
	}
}

func TestPermanentIDs(t *testing.T) {
	snap := shopSnapshot(t)
	first := goodMap(snap.Commit, snap.Tree)
	_, reg := Apply(first, &Registry{Format: FormatVersion})
	if len(reg.Elements) != len(first.Elements) || reg.Elements[0].Since != snap.Commit {
		t.Fatalf("registry: %+v", reg.Elements)
	}

	// Renaming is fine; dropping an id silently isn't.
	p := goodMap(snap.Commit, snap.Tree)
	p.Elements[1].Name = "Storefront"
	if issues := Check(p, reg, snap, nil); Errors(issues) > 0 {
		t.Errorf("rename: %s", messages(issues))
	}
	p.Elements = append(p.Elements[:6], p.Elements[7:]...) // drop shop.ads
	p.Elements = append(p.Elements, Element{ID: "shop.ads2", Kind: Container, Parent: "shop", Name: "Ads", Summary: "Ads.", Paths: []string{"src/ads/"}, Evidence: []Evidence{{Path: "src/ads/build.gradle"}}})
	if got := messages(Check(p, reg, snap, nil)); !strings.Contains(got, "ids from the previous map are missing: shop.ads") {
		t.Errorf("dropped id not caught:\n%s", got)
	}
	p.Retire = []Retirement{{ID: "shop.ads", Reason: "rewritten as ads2"}}
	if issues := Check(p, reg, snap, nil); Errors(issues) > 0 {
		t.Fatalf("retire: %s", messages(issues))
	}
	_, reg2 := Apply(p, reg)
	var retired *Entry
	for i := range reg2.Elements {
		if reg2.Elements[i].ID == "shop.ads" {
			retired = &reg2.Elements[i]
		}
	}
	if retired == nil || retired.Retired == nil || retired.Retired.Reason != "rewritten as ads2" {
		t.Fatalf("retired entry: %+v", retired)
	}

	// A retired id never comes back, and an id keeps its kind.
	back := goodMap(snap.Commit, snap.Tree)
	back.Elements = append(back.Elements, Element{ID: "shop.ads2", Kind: Container, Parent: "shop", Name: "Ads2", Summary: "x", Evidence: []Evidence{{Path: "README.md"}}})
	if got := messages(Check(back, reg2, snap, nil)); !strings.Contains(got, "was retired") {
		t.Errorf("reused retired id not caught:\n%s", got)
	}
	kind := goodMap(snap.Commit, snap.Tree)
	kind.Elements[6].ID = "shop.ads2"
	kind.Elements[6].Kind = Component
	kind.Elements[6].Parent = "shop.frontend"
	kind.Retire = []Retirement{{ID: "shop.ads", Reason: "x"}}
	if got := messages(Check(kind, reg2, snap, nil)); !strings.Contains(got, "can't become a component") && !strings.Contains(got, "was retired") {
		t.Errorf("kind change not caught:\n%s", got)
	}
}

func TestInterfaceMayGroupInterfaces(t *testing.T) {
	snap := shopSnapshot(t)
	p := goodMap(snap.Commit, snap.Tree)
	p.Elements = append(p.Elements, Element{ID: "shop.cart.api.v2", Kind: Interface, Parent: "shop.cart.api", Name: "v2", Summary: "v", Evidence: []Evidence{{Path: "README.md"}}})
	p.Relations = append(p.Relations, Relation{From: "shop.cart", To: "shop.cart.api.v2", Kind: "exposes", Inferred: true})
	if issues := Check(p, &Registry{}, snap, nil); len(issues) > 0 {
		t.Errorf("issues:\n%s", messages(issues))
	}
}
