package facts

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dsypniewski/ortel/internal/gitx"
	"github.com/dsypniewski/ortel/internal/jsonout"
)

// FormatVersion is the version of the snapshot format (schemas/facts.schema.json). Raise it when the shape
// changes; old cached snapshots are then ignored and rebuilt.
const FormatVersion = 1

// Snapshot is every fact about one repository at one commit.
type Snapshot struct {
	Format     int      `json:"format"`
	Repo       string   `json:"repo"`
	Commit     string   `json:"commit"`
	Tree       string   `json:"tree"`
	Extractors []string `json:"extractors"` // id@version of every extractor that ran
	Exclude    []string `json:"exclude,omitempty"`
	Summary    Summary  `json:"summary"`
	Units      []Unit   `json:"units"`
	Files      []File   `json:"files"`
}

// Summary counts what the snapshot holds.
type Summary struct {
	Files     int            `json:"files"`
	WithFacts int            `json:"withFacts"`
	Generated int            `json:"generated"`
	Excluded  int            `json:"excluded"`
	Languages map[string]int `json:"languages"` // files per Facts.Lang
	Units     map[string]int `json:"units"`     // units per kind
}

// File is one file of the tree. Files no extractor reads are listed with their blob only, so every path is known.
type File struct {
	Path      string `json:"path"`
	Blob      string `json:"blob"`
	Extractor string `json:"extractor,omitempty"`
	Facts     *Facts `json:"facts,omitempty"`
	Skipped   string `json:"skipped,omitempty"` // why an extractor's file wasn't read (too large, excluded…)
}

// Options control a Build.
type Options struct {
	CacheDir    string   // workspace .cache folder; facts go under facts/, snapshots under snapshots/
	Project     string   // project name, for the snapshot cache path
	Exclude     []string // path patterns to leave out (see Excluded)
	MaxBlobSize int64    // files larger than this are listed but not read (default 1 MiB)
}

// Stats says how a Build went.
type Stats struct {
	Commit, Tree string
	Files        int
	Read         int // files an extractor read
	FromCache    int // of those, facts found in the blob cache
	Fetched      int // blobs downloaded
	SnapshotHit  bool
	Path         string // where the snapshot was written
}

// Build extracts facts for repo at rev, reusing cached facts by blob sha and cached snapshots by tree sha.
func Build(repo *gitx.Repo, repoID, rev string, opt Options) (*Snapshot, Stats, error) {
	if opt.MaxBlobSize == 0 {
		opt.MaxBlobSize = 1 << 20
	}
	var st Stats
	commit, tree, err := repo.Resolve(rev)
	if err != nil {
		return nil, st, err
	}
	st.Commit, st.Tree = commit, tree
	exclude := sortedUnique(slices.Clone(opt.Exclude))
	snapPath := filepath.Join(opt.CacheDir, "snapshots", opt.Project, repoID, tree+"-"+setHash(exclude)+".json")
	st.Path = snapPath
	if s, err := readSnapshot(snapPath); err == nil && s.Commit == commit {
		st.SnapshotHit, st.Files = true, s.Summary.Files
		return s, st, nil
	}
	entries, err := repo.ListBlobs(tree)
	if err != nil {
		return nil, st, err
	}
	st.Files = len(entries)

	snap := &Snapshot{Format: FormatVersion, Repo: repoID, Commit: commit, Tree: tree, Exclude: exclude,
		Summary: Summary{Files: len(entries), Languages: map[string]int{}, Units: map[string]int{}}}
	for _, e := range Extractors {
		snap.Extractors = append(snap.Extractors, e.Key())
	}
	slices.Sort(snap.Extractors)

	// Decide what to read, and look for cached facts first.
	type job struct {
		i int
		e *Extractor
	}
	var todo []job
	snap.Files = make([]File, len(entries))
	for i, en := range entries {
		f := File{Path: en.Path, Blob: en.Sha}
		snap.Files[i] = f
		if en.Mode == "120000" || en.Mode == "160000" { // symlink or submodule
			continue
		}
		e := Pick(en.Path)
		if e == nil {
			continue
		}
		snap.Files[i].Extractor = e.Key()
		if Excluded(en.Path, exclude) {
			snap.Files[i].Skipped = "excluded"
			snap.Summary.Excluded++
			continue
		}
		st.Read++
		if fa, ok := cacheGet(opt.CacheDir, e, en.Sha); ok {
			snap.Files[i].Facts = fa
			st.FromCache++
			continue
		}
		todo = append(todo, job{i, e})
	}

	if len(todo) > 0 {
		shas := make([]string, len(todo))
		for k, j := range todo {
			shas[k] = entries[j.i].Sha
		}
		if st.Fetched, err = repo.Prefetch(tree, shas); err != nil {
			return nil, st, fmt.Errorf("fetching file contents: %w", err)
		}
		blobs, err := repo.ReadBlobs(shas, opt.MaxBlobSize)
		if err != nil {
			return nil, st, err
		}
		for _, j := range todo {
			sha := entries[j.i].Sha
			b := blobs[sha]
			if b.Err != nil {
				if errors.Is(b.Err, gitx.ErrTooLarge) {
					snap.Files[j.i].Skipped = fmt.Sprintf("too large (%d bytes)", b.Size)
				} else {
					snap.Files[j.i].Skipped = b.Err.Error()
				}
				continue
			}
			fa := j.e.Extract(b.Data)
			fa.normalize()
			if err := cachePut(opt.CacheDir, j.e, sha, &fa); err != nil {
				return nil, st, err
			}
			snap.Files[j.i].Facts = &fa
		}
	}

	for _, f := range snap.Files {
		if f.Facts != nil {
			snap.Summary.WithFacts++
			snap.Summary.Languages[f.Facts.Lang]++
			if f.Facts.Generated {
				snap.Summary.Generated++
			}
		}
	}
	snap.Units = DeriveUnits(snap.Files)
	for _, u := range snap.Units {
		snap.Summary.Units[u.Kind]++
	}
	if err := jsonout.WriteFile(snapPath, snap); err != nil {
		return nil, st, err
	}
	return snap, st, nil
}

// Excluded reports whether p matches one of the patterns. A pattern ending in "/" or "/**" matches everything
// under that folder; any other pattern is a path.Match glob tried against the whole path and against the file name.
func Excluded(p string, patterns []string) bool {
	for _, pat := range patterns {
		if dir, ok := strings.CutSuffix(pat, "/**"); ok {
			pat = dir + "/"
		}
		if strings.HasSuffix(pat, "/") {
			if strings.HasPrefix(p, pat) || strings.Contains("/"+p, "/"+pat) && !strings.Contains(pat[:len(pat)-1], "/") {
				return true
			}
			continue
		}
		if ok, _ := path.Match(pat, p); ok {
			return true
		}
		if ok, _ := path.Match(pat, path.Base(p)); ok {
			return true
		}
	}
	return false
}

// setHash names the combination of extractor versions, format and exclusions a snapshot was built with.
func setHash(exclude []string) string {
	h := sha256.New()
	fmt.Fprintf(h, "format %d\n", FormatVersion)
	for _, e := range Extractors {
		fmt.Fprintln(h, e.Key())
	}
	for _, x := range exclude {
		fmt.Fprintln(h, "exclude", x)
	}
	return hex.EncodeToString(h.Sum(nil))[:12]
}

func readSnapshot(p string) (*Snapshot, error) {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, err
	}
	var s Snapshot
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, err
	}
	if s.Format != FormatVersion {
		return nil, errors.New("old format")
	}
	return &s, nil
}

// ---------- blob cache ----------

func cachePath(dir string, e *Extractor, sha string) string {
	return filepath.Join(dir, "facts", e.Key(), sha[:2], sha+".json")
}

func cacheGet(dir string, e *Extractor, sha string) (*Facts, bool) {
	b, err := os.ReadFile(cachePath(dir, e, sha))
	if err != nil {
		return nil, false
	}
	var f Facts
	if json.Unmarshal(b, &f) != nil {
		return nil, false
	}
	return &f, true
}

func cachePut(dir string, e *Extractor, sha string, f *Facts) error {
	return jsonout.WriteFile(cachePath(dir, e, sha), f)
}
