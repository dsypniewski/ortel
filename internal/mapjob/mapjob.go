// Package mapjob plans map jobs: the work order an agent follows to map a repository (design section 6). It
// writes the job manifest, a digest of the facts, the brief, and a checkout of the source, all under
// .cache/jobs/<id>/. The agent's output comes back through `ortel map check` and `ortel map apply`.
package mapjob

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/dsypniewski/ortel"
	"github.com/dsypniewski/ortel/internal/facts"
	"github.com/dsypniewski/ortel/internal/gitx"
	"github.com/dsypniewski/ortel/internal/jsonout"
	"github.com/dsypniewski/ortel/internal/model"
)

// Job is the manifest of one agent job (schemas/job.schema.json): a map job, or a describe job (internal/describe). Paths are relative to the workspace.
type Job struct {
	ID      string   `json:"id"`
	Kind    string   `json:"kind"`
	Brief   string   `json:"brief"`
	Tool    string   `json:"tool"`
	Project string   `json:"project"`
	Repo    JobRepo  `json:"repo"`
	Facts   string   `json:"facts"` // snapshot name: <tree>-<extractor set>
	Inputs  JobFiles `json:"inputs"`
	Output  string   `json:"output"`
	Schema  string   `json:"schema"`
}

// JobRepo is the repository the job reads, at a fixed commit.
type JobRepo struct {
	ID     string `json:"id"`
	URL    string `json:"url"`
	Commit string `json:"commit"`
	Tree   string `json:"tree"`
}

// JobFiles are the files the agent reads.
type JobFiles struct {
	Brief       string `json:"brief"`
	Digest      string `json:"digest,omitempty"` // map jobs
	Snapshot    string `json:"snapshot"`
	Source      string `json:"source"`
	PreviousMap string `json:"previousMap,omitempty"`
	Map         string `json:"map,omitempty"`      // describe jobs
	Skeleton    string `json:"skeleton,omitempty"` // describe jobs
}

// Brief returns the embedded brief for a job kind and its id@version, read from the brief's front matter.
func Brief(kind string) (text []byte, id string, err error) {
	text, err = fs.ReadFile(ortel.Briefs, "briefs/"+kind+".md")
	if err != nil {
		return nil, "", fmt.Errorf("no brief for %q", kind)
	}
	m := regexp.MustCompile(`(?m)^brief:\s*(\S+@\d+)\s*$`).FindSubmatch(text)
	if m == nil {
		return nil, "", fmt.Errorf("brief %s has no \"brief: id@version\" line", kind)
	}
	return text, string(m[1]), nil
}

// Params describe a job to prepare.
type Params struct {
	WorkspaceDir string
	CacheDir     string
	Project      string
	ProjectDir   string
	Repo         JobRepo
	Clone        *gitx.Repo
	Snapshot     *facts.Snapshot
	SnapshotPath string
}

// Prepare writes a map job for the snapshot's commit and returns its manifest. Preparing the same job twice
// reuses it: its id is a hash of everything it depends on.
func Prepare(p Params) (*Job, error) {
	brief, briefID, err := Brief("map")
	if err != nil {
		return nil, err
	}
	snapName := strings.TrimSuffix(filepath.Base(p.SnapshotPath), ".json")
	prevMap := filepath.Join(model.Dir(p.ProjectDir), model.MapFile)
	prev, err := os.ReadFile(prevMap)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		prev, prevMap = nil, ""
	}
	h := sha256.New()
	fmt.Fprintf(h, "map\n%s\n%s\n%s\n%s\n", briefID, p.Repo.ID, p.Repo.Commit, snapName)
	h.Write(prev)
	id := "map-" + p.Repo.ID + "-" + hex.EncodeToString(h.Sum(nil))[:10]

	dir := filepath.Join(p.CacheDir, "jobs", p.Project, id)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	rel := func(path string) string {
		r, err := filepath.Rel(p.WorkspaceDir, path)
		if err != nil {
			return path
		}
		return filepath.ToSlash(r)
	}
	job := &Job{
		ID: id, Kind: "map", Brief: briefID, Tool: ortel.Version, Project: p.Project, Repo: p.Repo, Facts: snapName,
		Inputs: JobFiles{
			Brief:    rel(filepath.Join(dir, "brief.md")),
			Digest:   rel(filepath.Join(dir, "facts.md")),
			Snapshot: rel(p.SnapshotPath),
			Source:   rel(filepath.Join(dir, "src")),
		},
		Output: rel(filepath.Join(dir, "proposal.json")),
		Schema: "map.schema.json",
	}
	if prevMap != "" {
		job.Inputs.PreviousMap = rel(prevMap)
	}
	if err := os.WriteFile(filepath.Join(dir, "brief.md"), brief, 0o644); err != nil {
		return nil, err
	}
	var d bytes.Buffer
	Digest(&d, p.Snapshot)
	if err := os.WriteFile(filepath.Join(dir, "facts.md"), d.Bytes(), 0o644); err != nil {
		return nil, err
	}
	if err := checkout(p.Clone, filepath.Join(dir, "src"), p.Repo.Commit); err != nil {
		return nil, fmt.Errorf("checking out the source: %w", err)
	}
	if err := jsonout.WriteFile(filepath.Join(dir, "job.json"), job); err != nil {
		return nil, err
	}
	return job, nil
}

// checkout puts the files of commit into dir, as a detached worktree of the blobless clone. git fetches the
// missing contents in one batch.
func checkout(clone *gitx.Repo, dir, commit string) error {
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		out, err := gitx.Run(dir, nil, "rev-parse", "HEAD")
		if err == nil && strings.TrimSpace(string(out)) == commit {
			return nil
		}
		gitx.Run(clone.Dir, nil, "worktree", "remove", "--force", dir)
	}
	os.RemoveAll(dir)
	gitx.Run(clone.Dir, nil, "worktree", "prune")
	_, err := gitx.Run(clone.Dir, nil, "worktree", "add", "--quiet", "--detach", dir, commit)
	return err
}

// Load reads the manifest of a job by id.
func Load(cacheDir, project, id string) (*Job, error) {
	b, err := os.ReadFile(filepath.Join(cacheDir, "jobs", project, id, "job.json"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("no job %s in this workspace; run `ortel map prepare` again", id)
		}
		return nil, err
	}
	var j Job
	if err := json.Unmarshal(b, &j); err != nil {
		return nil, err
	}
	return &j, nil
}
