package describe

import (
	"strings"
	"testing"

	"github.com/dsypniewski/ortel/internal/facts"
	"github.com/dsypniewski/ortel/internal/model"
)

func fixture() (*model.Map, *facts.Snapshot) {
	m := &model.Map{Elements: []model.Element{
		{ID: "s", Kind: "system", Name: "S", Summary: "x", Paths: []string{"*"}},
		{ID: "s.api", Kind: "container", Parent: "s", Name: "API", Summary: "x", Paths: []string{"api/"}},
		{ID: "s.db", Kind: "datastore", Parent: "s", Name: "DB", Summary: "x"},
	}}
	go1 := &facts.Facts{Lang: "go", Symbols: []facts.Symbol{
		{Kind: "func", Name: "main", Line: 3}, {Kind: "type", Name: "T", Line: 5}, {Kind: "method", Name: "T.Get", Line: 7},
		{Kind: "method", Name: "T.Get", Line: 9}, {Kind: "import", Name: "fmt"},
	}}
	snap := &facts.Snapshot{Files: []facts.File{
		{Path: "README.md", Blob: "b1"},
		{Path: "api/main.go", Blob: "b2", Facts: go1},
		{Path: "api/gen.pb.go", Blob: "b3", Facts: &facts.Facts{Lang: "go", Generated: true}},
	}}
	return m, snap
}

func TestPlanAndCheck(t *testing.T) {
	m, snap := fixture()
	jobs := Plan(m, snap, New("r"), false, 100)
	if len(jobs) != 1 || strings.Join(jobs[0].Files, ",") != "README.md,api/main.go" || strings.Join(jobs[0].Elements, ",") != "s,s.api,s.db" {
		t.Fatalf("plan: %+v", jobs)
	}
	sk := Skeleton(jobs[0], "r", snap, "describe@1")
	got := sk.Files["api/main.go"].Symbols
	if len(got) != 4 || got["T.Get@9"] != "" {
		t.Errorf("declaration keys: %v", got)
	}
	// Small jobs split the work; every text is planned once.
	n := 0
	for _, j := range Plan(m, snap, New("r"), false, 3) {
		n += len(j.Elements) + len(j.Files)
	}
	if n != 5 {
		t.Errorf("split plan covers %d items, want 5", n)
	}

	// An empty skeleton fails the check; a filled one passes; changes outside the skeleton are caught.
	if issues := Check(sk, sk); len(issues) != 9 {
		t.Errorf("empty skeleton: %v", issues)
	}
	out := Skeleton(jobs[0], "r", snap, "describe@1")
	for id := range out.Elements {
		out.Elements[id] = "Text."
	}
	for p, f := range out.Files {
		f.Text = "Text."
		for k := range f.Symbols {
			f.Symbols[k] = "Text."
		}
		out.Files[p] = f
	}
	if issues := Check(out, sk); len(issues) != 0 {
		t.Errorf("filled output: %v", issues)
	}
	bad := Skeleton(jobs[0], "r", snap, "")
	Merge(bad, out)
	bad.Elements["s.other"] = "Text."
	f := bad.Files["api/main.go"]
	f.Blob = "zz"
	f.Symbols = map[string]string{"main": "Line one\nline two", "T": "Text.", "T.Get": "Text.", "T.Get@9": " Text.", "Q": "Text."}
	bad.Files["api/main.go"] = f
	want := []string{"element s.other: not part of this job", "blob changed", "keep it to one paragraph", "starts or ends with spaces", "declaration Q isn't in the skeleton"}
	issues := strings.Join(Check(bad, sk), "\n")
	for _, w := range want {
		if !strings.Contains(issues, w) {
			t.Errorf("check misses %q:\n%s", w, issues)
		}
	}

	// Once described, only a changed file (and its element) is planned again.
	store := New("r")
	Merge(store, out)
	if jobs := Plan(m, snap, store, false, 100); len(jobs) != 0 {
		t.Errorf("nothing changed, yet: %+v", jobs)
	}
	snap.Files[1].Blob = "b2v2"
	jobs = Plan(m, snap, store, false, 100)
	if len(jobs) != 1 || strings.Join(jobs[0].Files, ",") != "api/main.go" || strings.Join(jobs[0].Elements, ",") != "s.api" {
		t.Errorf("after a change: %+v", jobs)
	}
	if jobs := Plan(m, snap, store, true, 100); len(jobs[0].Files) != 2 {
		t.Errorf("all: %+v", jobs)
	}
	// Pruning drops what the map and the commit no longer have.
	store.Files["gone.txt"] = FileText{Blob: "x", Text: "Text."}
	store.Elements["s.gone"] = "Text."
	Prune(store, m, snap)
	if _, ok := store.Files["gone.txt"]; ok {
		t.Error("prune kept a deleted file")
	}
	if _, ok := store.Elements["s.gone"]; ok {
		t.Error("prune kept a retired element")
	}
}
