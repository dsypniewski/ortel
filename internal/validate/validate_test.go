package validate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dsypniewski/ortel/internal/semver"
	"github.com/dsypniewski/ortel/internal/workspace"
)

var tool = semver.Version{Minor: 1}

func newWorkspace(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	w, _, err := workspace.Init(dir, tool)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := workspace.RepoFromURL("https://git.example.com/acme/shop-api", "core")
	if _, err := w.AddProject("acme", "Acme Shop", []workspace.Repo{r}, tool); err != nil {
		t.Fatal(err)
	}
	return dir
}

func messages(r *Report) string {
	var s []string
	for _, i := range r.Issues {
		s = append(s, i.String())
	}
	return strings.Join(s, "\n")
}

func TestFreshWorkspaceIsValid(t *testing.T) {
	dir := newWorkspace(t)
	r, err := Workspace(dir, tool)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Issues) != 0 {
		t.Errorf("fresh workspace should have no issues:\n%s", messages(r))
	}
}

func TestSchemaErrors(t *testing.T) {
	dir := newWorkspace(t)
	os.WriteFile(filepath.Join(dir, "acme", "project.json"),
		[]byte(`{"name":"acme","repos":[{"id":"Bad Id","url":""}],"color":"red"}`), 0o644)
	r, _ := Workspace(dir, tool)
	if r.OK() {
		t.Fatal("expected errors")
	}
	m := messages(r)
	for _, want := range []string{"/repos/0/id", "/repos/0/url", "color"} {
		if !strings.Contains(m, want) {
			t.Errorf("missing an issue about %s in:\n%s", want, m)
		}
	}
}

func TestSemanticErrors(t *testing.T) {
	dir := newWorkspace(t)
	os.WriteFile(filepath.Join(dir, "acme", "project.json"), []byte(`{"name":"other","repos":[
		{"id":"a","url":"https://x/a"},{"id":"a","url":"https://x/b"},{"id":"c","url":"https://x/b.git"}]}`), 0o644)
	os.MkdirAll(filepath.Join(dir, "stray", "data"), 0o755)
	os.WriteFile(filepath.Join(dir, "stray", "project.json"), []byte(`{"name":"stray","repos":[]}`), 0o644)
	r, _ := Workspace(dir, tool)
	m := messages(r)
	for _, want := range []string{`name is "other" but the folder is "acme"`, `id "a" is used twice`, "listed twice", "stray: has a project.json but isn't listed"} {
		if !strings.Contains(m, want) {
			t.Errorf("missing %q in:\n%s", want, m)
		}
	}
	if r.OK() {
		t.Error("name mismatch and duplicate ids are errors")
	}
}

func TestMissingPiecesAndVersions(t *testing.T) {
	dir := newWorkspace(t)
	os.Remove(filepath.Join(dir, "acme", "data", "meta.json"))
	os.Remove(filepath.Join(dir, ".gitignore"))
	r, _ := Workspace(dir, tool)
	m := messages(r)
	if !strings.Contains(m, "meta.json: missing") || !strings.Contains(m, "should ignore .cache/") {
		t.Errorf("unexpected issues:\n%s", m)
	}

	dir = newWorkspace(t)
	r, _ = Workspace(dir, semver.Version{Minor: 3})
	if !r.OK() || !strings.Contains(messages(r), "won't write to it") {
		t.Errorf("another version should get a warning only:\n%s", messages(r))
	}

	dir = newWorkspace(t)
	os.WriteFile(filepath.Join(dir, workspace.FileName), []byte(`{"ortel":"^0.1","schema":99,"projects":[]}`), 0o644)
	r, _ = Workspace(dir, tool)
	if r.OK() || !strings.Contains(messages(r), "upgrade ortel") {
		t.Errorf("newer layout should fail:\n%s", messages(r))
	}
}

func TestEmbeddedSchemasCompile(t *testing.T) {
	for _, n := range []string{"workspace.schema.json", "project.schema.json", "meta.schema.json"} {
		if _, err := Schema(n); err != nil {
			t.Errorf("%s: %v", n, err)
		}
	}
}
