package facts_test

import (
	"path/filepath"
	"testing"

	"github.com/dsypniewski/ortel/internal/facts"
	"github.com/dsypniewski/ortel/internal/gitx"
	"github.com/dsypniewski/ortel/internal/testrepo"
	"github.com/dsypniewski/ortel/internal/validate"
)

func TestSnapshotMatchesSchema(t *testing.T) {
	src := testrepo.New(t, testrepo.Shop)
	cache := t.TempDir()
	repo, _, err := gitx.CloneOrFetch(src.URL(), filepath.Join(cache, "repos", "shop.git"))
	if err != nil {
		t.Fatal(err)
	}
	_, st, err := facts.Build(repo, "shop", "main", facts.Options{CacheDir: cache, Project: "shop"})
	if err != nil {
		t.Fatal(err)
	}
	if r := validate.JSONFile(st.Path, "facts.schema.json"); !r.OK() {
		t.Fatalf("snapshot fails its schema: %v", r.Issues)
	}
}
