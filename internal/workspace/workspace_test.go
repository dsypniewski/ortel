package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dsypniewski/ortel"
	"github.com/dsypniewski/ortel/internal/semver"
)

var tool = semver.Version{Minor: 1}

func TestInitFindAddProject(t *testing.T) {
	dir := t.TempDir()
	w, created, err := Init(dir, tool)
	if err != nil || !created {
		t.Fatalf("Init: %v created=%v", err, created)
	}
	if w.File.Ortel != "^0.1" || w.File.Schema != ortel.SchemaVersion || w.File.Remote != "local" {
		t.Errorf("unexpected workspace file %+v", w.File)
	}
	if _, created, _ := Init(dir, tool); created {
		t.Error("second Init should reuse the workspace")
	}

	core, _ := RepoFromURL("https://git.example.com/acme/shop-api.git", "core")
	docs, _ := RepoFromURL("git@git.example.com:acme/shop-docs.git", "supporting")
	if core.ID != "shop-api" || docs.ID != "shop-docs" {
		t.Fatalf("ids: %q %q", core.ID, docs.ID)
	}
	if _, err := w.AddProject("acme", "Acme Shop", []Repo{core, docs}, tool); err != nil {
		t.Fatal(err)
	}
	if _, err := w.AddProject("acme", "", nil, tool); err == nil {
		t.Error("adding the same project twice should fail")
	}
	if _, err := w.AddProject("Bad Name", "", nil, tool); err == nil {
		t.Error("invalid project name should fail")
	}
	if _, err := w.AddProject("dup", "", []Repo{core, core}, tool); err == nil {
		t.Error("duplicate repo ids should fail")
	}

	// found from a subfolder
	sub := filepath.Join(dir, "acme", "notes")
	found, err := Find(sub)
	if err != nil || found != dir {
		t.Fatalf("Find(%s) = %s, %v; want %s", sub, found, err, dir)
	}
	w2, err := Load(found)
	if err != nil {
		t.Fatal(err)
	}
	p, err := w2.LoadProject("acme")
	if err != nil || len(p.Repos) != 2 || p.Repos[1].Role != "supporting" {
		t.Fatalf("LoadProject: %+v, %v", p, err)
	}
	for _, f := range []string{".gitignore", "README.md", "acme/README.md", "acme/data/meta.json", "acme/notes/.gitkeep", "acme/overrides/.gitkeep"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	if _, err := Find(t.TempDir()); err != ErrNotFound {
		t.Errorf("Find outside a workspace: %v", err)
	}
}

func TestInitDeterministic(t *testing.T) {
	read := func() string {
		dir := t.TempDir()
		w, _, _ := Init(dir, tool)
		r, _ := RepoFromURL("https://example.com/a/b.git", "core")
		w.AddProject("zeta", "", []Repo{r}, tool)
		w.AddProject("alpha", "", nil, tool)
		var all []string
		for _, f := range []string{FileName, "zeta/project.json", "zeta/data/meta.json", "alpha/project.json"} {
			b, err := os.ReadFile(filepath.Join(dir, f))
			if err != nil {
				t.Fatal(err)
			}
			all = append(all, string(b))
		}
		return strings.Join(all, "\x00")
	}
	a, b := read(), read()
	if a != b {
		t.Error("init output differs between runs")
	}
	if !strings.Contains(a, `"projects": [`+"\n"+`    "alpha",`) {
		t.Errorf("projects should be sorted:\n%s", a)
	}
}

func TestGitignoreAppend(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("node_modules"), 0o644)
	if _, _, err := Init(dir, tool); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if !strings.HasPrefix(string(b), "node_modules\n") || !strings.Contains(string(b), ".cache/") {
		t.Errorf("gitignore not appended correctly:\n%s", b)
	}
}

func TestRemoteDetection(t *testing.T) {
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, ".git"), 0o755)
	w, _, err := Init(filepath.Join(dir, "ws"), tool)
	if err != nil || w.File.Remote != "git" {
		t.Errorf("inside a git repo the workspace should be remote=git: %+v %v", w, err)
	}
}

func TestCheckCompat(t *testing.T) {
	w := &Workspace{File: File{Ortel: "^0.1", Schema: ortel.SchemaVersion}}
	if err := w.CheckCompat(semver.Version{Minor: 1, Patch: 4}, true); err != nil {
		t.Errorf("0.1.4 should satisfy ^0.1: %v", err)
	}
	if err := w.CheckCompat(semver.Version{Minor: 2}, true); err == nil {
		t.Error("0.2.0 shouldn't write to a ^0.1 workspace")
	}
	if err := w.CheckCompat(semver.Version{Minor: 2}, false); err != nil {
		t.Errorf("0.2.0 may still read it: %v", err)
	}
	w.File.Schema = ortel.SchemaVersion + 1
	if err := w.CheckCompat(semver.Version{Minor: 1}, false); err == nil || !strings.Contains(err.Error(), "upgrade ortel") {
		t.Errorf("newer layout should ask to upgrade: %v", err)
	}
}
