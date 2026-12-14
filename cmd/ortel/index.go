package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/dsypniewski/ortel/internal/facts"
	"github.com/dsypniewski/ortel/internal/index"
	"github.com/dsypniewski/ortel/internal/model"
	"github.com/dsypniewski/ortel/internal/semver"
	"github.com/dsypniewski/ortel/internal/workspace"
)

func cmdIndex(args []string, tool semver.Version, out io.Writer) error {
	fs, wsFlag := newFlags("index", "[PROJECT]", out)
	at := fs.String("at", "", "commit, tag or branch to index (default: the commit the map describes, else the repository's branch)")
	timeout := fs.Duration("timeout", 30*time.Minute, "how long one indexer may run")
	force := fs.Bool("force", false, "index again what an earlier run already indexed")
	if err := fs.Parse(args); err != nil {
		return err
	}
	w, err := openWorkspace(*wsFlag)
	if err != nil {
		return err
	}
	if err := w.CheckCompat(tool, false); err != nil {
		return err
	}
	p, err := pickProject(w, fs.Args())
	if err != nil {
		return err
	}
	r, err := soleRepo(p)
	if err != nil {
		return err
	}
	rev := *at
	if rev == "" {
		if m, _, err := model.Load(w.ProjectDir(p.Name)); err == nil && len(m.Repos) == 1 && m.Repos[0].ID == r.ID {
			rev = m.Repos[0].Commit
		}
	}
	snap, _, g, err := snapshotAt(w, p, r, rev)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Indexing %s at %s\n", r.ID, short(snap.Commit))
	m, err := index.Run(index.Options{
		Repo:     g,
		Snapshot: snap,
		Checkout: filepath.Join(w.CacheDir(), "checkouts", p.Name, r.ID),
		Envs:     filepath.Join(w.CacheDir(), "envs", p.Name, r.ID),
		Dir:      index.Dir(w.CacheDir(), p.Name, r.ID, snap.Tree),
		Timeout:  *timeout,
		Force:    *force,
		Log:      out,
	})
	if err != nil {
		return err
	}
	ok, failed := 0, 0
	for _, u := range m.Units {
		switch u.Status {
		case index.StatusOK:
			ok++
		case index.StatusFailed:
			failed++
		}
	}
	if len(m.Units) == 0 {
		fmt.Fprintln(out, "Found no code to index.")
		return nil
	}
	fmt.Fprintf(out, "Indexed %d of %d units.\n", ok, len(m.Units))
	for _, warn := range index.Warnings(m) {
		fmt.Fprintf(out, "\nWarning: %s\n", warn)
	}
	if failed > 0 {
		fmt.Fprintf(out, "\n%d units failed to index; their logs are in %s\n", failed, filepath.Join(index.Dir(w.CacheDir(), p.Name, r.ID, snap.Tree), "logs"))
	}
	fmt.Fprintf(out, "\nThe viewer shows the calls next time you run `ortel serve` or `ortel build-site`.\n")
	return nil
}

// loadIndex reads what the indexes of the snapshot's commit say, or nil when it hasn't been indexed.
func loadIndex(w *workspace.Workspace, p *workspace.Project, snap *facts.Snapshot) (*index.Graph, error) {
	dir := index.Dir(w.CacheDir(), p.Name, snap.Repo, snap.Tree)
	if _, err := os.Stat(filepath.Join(dir, index.ManifestFile)); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return index.Load(dir, snap)
}

func short(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}
