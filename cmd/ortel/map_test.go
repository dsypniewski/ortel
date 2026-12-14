package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dsypniewski/ortel/internal/describe"
	"github.com/dsypniewski/ortel/internal/mapjob"
	"github.com/dsypniewski/ortel/internal/model"
	"github.com/dsypniewski/ortel/internal/testrepo"
	"github.com/dsypniewski/ortel/internal/validate"
)

func TestMapFlow(t *testing.T) {
	src := testrepo.New(t, testrepo.Shop)
	dir := t.TempDir()
	if out, code := ortelIn(t, dir, "init", "--repo", src.URL(), "shop"); code != 0 {
		t.Fatalf("init: %s", out)
	}
	ortelIn(t, dir, "ingest")
	if out, code := ortelIn(t, dir, "map", "show"); code != 1 || !strings.Contains(out, "no map yet") {
		t.Errorf("show before a map (%d): %s", code, out)
	}
	out, code := ortelIn(t, dir, "map", "prepare")
	if code != 0 || !strings.Contains(out, "Prepared job map-") {
		t.Fatalf("prepare (%d): %s", code, out)
	}
	jobs, _ := filepath.Glob(filepath.Join(dir, ".cache", "jobs", "shop", "*", "job.json"))
	if len(jobs) != 1 {
		t.Fatalf("job manifests: %v", jobs)
	}
	if r := validate.JSONFile(jobs[0], "job.schema.json"); !r.OK() {
		t.Errorf("job.json fails its schema: %v", r.Issues)
	}
	var job mapjob.Job
	b, _ := os.ReadFile(jobs[0])
	if err := json.Unmarshal(b, &job); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{job.Inputs.Brief, job.Inputs.Digest, job.Inputs.Snapshot, job.Inputs.Source + "/src/frontend/main.go"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("job input missing: %v", err)
		}
	}
	if digest, _ := os.ReadFile(filepath.Join(dir, job.Inputs.Digest)); !strings.Contains(string(digest), "service **CartService**") {
		t.Errorf("digest lacks the proto service:\n%s", digest)
	}
	// Preparing again gives the same job.
	if out2, _ := ortelIn(t, dir, "map", "prepare"); !strings.Contains(out2, job.ID) {
		t.Errorf("second prepare made a different job:\n%s", out2)
	}

	ev := func(p, fact string) []model.Evidence { return []model.Evidence{{Path: p, Fact: fact}} }
	prop := model.Proposal{Map: model.Map{
		Format:   model.FormatVersion,
		Repos:    []model.RepoAt{{ID: job.Repo.ID, Commit: job.Repo.Commit, Tree: job.Repo.Tree}},
		Analysis: model.Analysis{Job: job.ID, Brief: job.Brief, Tool: job.Tool, Facts: job.Facts, Model: "test"},
		Elements: []model.Element{
			{ID: "shop", Kind: "system", Name: "Shop", Summary: "A shop.", Paths: []string{"*", ".github/", "docs/", "chart/", "terraform/", "skaffold.yaml", "vendor/", "src/big/", "protos/", "kubernetes/"}},
			{ID: "shop.frontend", Kind: "container", Parent: "shop", Name: "Frontend", Summary: "Web UI.", Paths: []string{"src/frontend/"}, Evidence: ev("src/frontend/main.go", "main:true")},
			{ID: "shop.cart", Kind: "container", Parent: "shop", Name: "Cart", Summary: "Carts.", Paths: []string{"src/cart/"}, Evidence: ev("src/cart/src/CartService.cs", "grpc-serves:CartService")},
			{ID: "shop.email", Kind: "container", Parent: "shop", Name: "Email", Summary: "Emails.", Paths: []string{"src/email/"}, Evidence: ev("src/email/email_server.py", "")},
			{ID: "shop.currency", Kind: "container", Parent: "shop", Name: "Currency", Summary: "Rates.", Paths: []string{"src/currency/"}, Evidence: ev("src/currency/server.js", "")},
			{ID: "shop.ads", Kind: "container", Parent: "shop", Name: "Ads", Summary: "Ads.", Paths: []string{"src/ads/"}, Evidence: ev("src/ads/build.gradle", "")},
		},
		Relations: []model.Relation{{From: "shop.frontend", To: "shop.cart", Kind: "calls", Protocol: "grpc", Evidence: ev("src/frontend/main.go", "grpc-calls:CartService")}},
	}}
	write := func(p model.Proposal) {
		b, _ := json.MarshalIndent(p, "", "  ")
		if err := os.WriteFile(filepath.Join(dir, job.Output), b, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// A broken proposal is refused and nothing is written.
	bad := prop
	bad.Elements = append([]model.Element{}, prop.Elements...)
	bad.Elements[5].Paths = nil
	write(bad)
	out, code = ortelIn(t, dir, "map", "apply", job.Output)
	if code != 1 || !strings.Contains(out, "have no owner") {
		t.Errorf("bad apply (%d): %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "shop", "data", "model", "map.json")); err == nil {
		t.Error("a failed apply wrote the map")
	}

	write(prop)
	if out, code = ortelIn(t, dir, "map", "check", job.Output); code != 0 || !strings.Contains(out, "0 errors") {
		t.Fatalf("check (%d): %s", code, out)
	}
	if out, code = ortelIn(t, dir, "map", "apply", job.Output); code != 0 || !strings.Contains(out, "6 new ids") {
		t.Fatalf("apply (%d): %s", code, out)
	}
	out, code = ortelIn(t, dir, "map", "show", "--paths")
	for _, want := range []string{"Shop  shop (system", "  Frontend  shop.frontend (container, 5 files)", "owns: src/frontend/", "shop.frontend calls shop.cart (grpc)"} {
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("show is missing %q:\n%s", want, out)
		}
	}
	if out, code = ortelIn(t, dir, "validate"); code != 0 {
		t.Errorf("validate after apply (%d): %s", code, out)
	}
	// A hand edit that adds an unregistered id is caught by validate.
	mapFile := filepath.Join(dir, "shop", "data", "model", "map.json")
	saved, _ := os.ReadFile(mapFile)
	os.WriteFile(mapFile, []byte(strings.Replace(string(saved), `"id": "shop.ads"`, `"id": "shop.adverts"`, 1)), 0o644)
	if out, code = ortelIn(t, dir, "validate"); code != 1 || !strings.Contains(out, "shop.adverts: not in elements.json") || !strings.Contains(out, "missing: shop.ads") {
		t.Errorf("validate after a hand edit (%d): %s", code, out)
	}
	os.WriteFile(mapFile, saved, 0o644)

	// The viewer: a static site, and the same files served with fresh data.
	if out, code = ortelIn(t, dir, "build-site"); code != 0 || !strings.Contains(out, "6 elements, 1 relations") {
		t.Errorf("build-site (%d): %s", code, out)
	}
	for _, f := range []string{"index.html", "app.js", "style.css", "data.js"} {
		if _, err := os.Stat(filepath.Join(dir, ".cache", "site", "shop", f)); err != nil {
			t.Errorf("site file: %v", err)
		}
	}
	checkSiteHandler(t, dir)

	// The next job starts from the current map.
	out, _ = ortelIn(t, dir, "map", "prepare")
	if !strings.Contains(out, "Previous: shop/data/model/map.json") || strings.Contains(out, job.ID) {
		t.Errorf("prepare with a map:\n%s", out)
	}

	testDescribe(t, dir)
}

// testDescribe runs describe jobs on the applied map: prepare, a refused empty output, filled outputs applied,
// then nothing left to do.
func testDescribe(t *testing.T, dir string) {
	out, code := ortelIn(t, dir, "describe", "prepare", "-max", "12")
	if code != 0 || !strings.Contains(out, "describe jobs") {
		t.Fatalf("describe prepare (%d): %s", code, out)
	}
	outputs, _ := filepath.Glob(filepath.Join(dir, ".cache", "jobs", "shop", "describe-*", describe.File))
	if len(outputs) < 2 {
		t.Fatalf("expected several jobs: %v\n%s", outputs, out)
	}
	if out, code := ortelIn(t, dir, "describe", "check", outputs[0]); code != 1 || !strings.Contains(out, "no text yet") {
		t.Errorf("check of an empty output (%d): %s", code, out)
	}
	for i, o := range outputs {
		if r := validate.JSONFile(filepath.Join(filepath.Dir(o), "job.json"), "job.schema.json"); !r.OK() {
			t.Errorf("describe job.json fails its schema: %v", r.Issues)
		}
		s, err := describe.Read(o)
		if err != nil {
			t.Fatal(err)
		}
		for id := range s.Elements {
			s.Elements[id] = "Owns " + id + "."
		}
		for p, f := range s.Files {
			f.Text = "The file " + p + "."
			for k := range f.Symbols {
				f.Symbols[k] = "Does " + k + "."
			}
			s.Files[p] = f
		}
		b, _ := json.Marshal(s)
		os.WriteFile(o, b, 0o644)
		out, code := ortelIn(t, dir, "describe", "apply", o)
		if code != 0 {
			t.Fatalf("describe apply (%d): %s", code, out)
		}
		if last := i == len(outputs)-1; last != strings.Contains(out, "everything is described") {
			t.Errorf("apply %d of %d: %s", i+1, len(outputs), out)
		}
	}
	if out, _ := ortelIn(t, dir, "describe", "prepare"); !strings.Contains(out, "is described") {
		t.Errorf("prepare with nothing to do: %s", out)
	}
	if out, code := ortelIn(t, dir, "validate"); code != 0 {
		t.Errorf("validate with descriptions (%d): %s", code, out)
	}
	ortelIn(t, dir, "build-site")
	data, _ := os.ReadFile(filepath.Join(dir, ".cache", "site", "shop", "data.js"))
	for _, want := range []string{"Owns shop.frontend.", "The file src/frontend/main.go.", "Does main."} {
		if !strings.Contains(string(data), want) {
			t.Errorf("site data lacks %s", want)
		}
	}
}
