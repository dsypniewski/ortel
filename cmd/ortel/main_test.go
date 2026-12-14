package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func ortelIn(t *testing.T, dir string, args ...string) (string, int) {
	t.Helper()
	old, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(old)
	var out bytes.Buffer
	code := run(args, &out, &out)
	return out.String(), code
}

func TestInitValidateWorkspace(t *testing.T) {
	dir := t.TempDir()
	out, code := ortelIn(t, dir, "init", "--title", "Acme Shop",
		"--repo", "https://git.example.com/acme/shop-api",
		"--supporting", "https://git.example.com/acme/shop-docs", "acme")
	if code != 0 || !strings.Contains(out, "Created workspace") || !strings.Contains(out, "Created project acme with 2 repositories") {
		t.Fatalf("init failed (%d):\n%s", code, out)
	}

	// commands work from a subfolder
	sub := filepath.Join(dir, "acme", "notes")
	out, code = ortelIn(t, sub, "validate")
	if code != 0 || !strings.Contains(out, "1 projects, 0 errors, 0 warnings") {
		t.Fatalf("validate (%d):\n%s", code, out)
	}
	out, code = ortelIn(t, sub, "workspace")
	if code != 0 || !strings.Contains(out, "acme: Acme Shop, 2 repositories") {
		t.Fatalf("workspace (%d):\n%s", code, out)
	}

	// a second project goes into the same workspace
	out, code = ortelIn(t, sub, "init", "second")
	if code != 0 || !strings.Contains(out, "Using workspace "+dir) {
		t.Fatalf("second init (%d):\n%s", code, out)
	}

	// a broken project fails validation with exit code 1
	os.WriteFile(filepath.Join(dir, "second", "project.json"), []byte(`{"name":"nope","repos":[]}`), 0o644)
	out, code = ortelIn(t, dir, "validate")
	if code != 1 || !strings.Contains(out, "1 errors") {
		t.Fatalf("broken validate should exit 1 (%d):\n%s", code, out)
	}
}

func TestErrors(t *testing.T) {
	dir := t.TempDir()
	if out, code := ortelIn(t, dir, "validate"); code != 1 || !strings.Contains(out, "ortel init") {
		t.Errorf("validate outside a workspace (%d):\n%s", code, out)
	}
	if out, code := ortelIn(t, dir, "frobnicate"); code != 2 || !strings.Contains(out, "unknown command") {
		t.Errorf("unknown command (%d):\n%s", code, out)
	}
	if out, code := ortelIn(t, dir, "init", "--repo", "https://x/y"); code != 1 || !strings.Contains(out, "need a project name") {
		t.Errorf("--repo without project (%d):\n%s", code, out)
	}
	if out, code := ortelIn(t, dir, "version"); code != 0 || !strings.HasPrefix(out, "ortel ") {
		t.Errorf("version (%d):\n%s", code, out)
	}
}
