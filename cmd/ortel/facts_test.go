package main

import (
	"strings"
	"testing"

	"github.com/dsypniewski/ortel/internal/testrepo"
)

func TestIngestFacts(t *testing.T) {
	src := testrepo.New(t, testrepo.Shop)
	dir := t.TempDir()
	if out, code := ortelIn(t, dir, "init", "--repo", src.URL(), "shop"); code != 0 {
		t.Fatalf("init: %s", out)
	}
	if out, code := ortelIn(t, dir, "facts"); code != 1 || !strings.Contains(out, "run `ortel ingest` first") {
		t.Errorf("facts before ingest (%d): %s", code, out)
	}
	out, code := ortelIn(t, dir, "ingest")
	if code != 0 || !strings.Contains(out, "Cloned") || !strings.Contains(out, "main at ") {
		t.Fatalf("ingest (%d): %s", code, out)
	}
	out, code = ortelIn(t, dir, "facts", "-v", "shop")
	for _, want := range []string{"Files:     27", "1 gRPC services, 2 rpcs", "go-binary", "frontend", "Written:   .cache/snapshots/shop/"} {
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("facts (%d) is missing %q:\n%s", code, want, out)
		}
	}
	if out, _ = ortelIn(t, dir, "facts"); !strings.Contains(out, "unchanged since the last run") {
		t.Errorf("second facts run:\n%s", out)
	}
	if out, _ = ortelIn(t, dir, "ingest"); !strings.Contains(out, "Updated") {
		t.Errorf("second ingest:\n%s", out)
	}
	if out, code = ortelIn(t, dir, "facts", "--repo", "nope"); code != 1 || !strings.Contains(out, `no repository "nope"`) {
		t.Errorf("unknown repo (%d): %s", code, out)
	}
	if out, code = ortelIn(t, dir, "facts", "--at", "does-not-exist"); code != 1 || !strings.Contains(out, "can't find revision") {
		t.Errorf("bad --at (%d): %s", code, out)
	}
}
