package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"github.com/dsypniewski/ortel"
	"github.com/dsypniewski/ortel/internal/describe"
	"github.com/dsypniewski/ortel/internal/index"
	"github.com/dsypniewski/ortel/internal/jsonout"
	"github.com/dsypniewski/ortel/internal/mapjob"
	"github.com/dsypniewski/ortel/internal/model"
	"github.com/dsypniewski/ortel/internal/semver"
	"github.com/dsypniewski/ortel/internal/validate"
	"github.com/dsypniewski/ortel/internal/workspace"
)

const describeUsage = `Usage: ortel describe COMMAND [flags]

  prepare [PROJECT]   plan describe jobs for what has no description yet or has changed since it was described
  check FILE          check a job's output: every text written, nothing else changed
  apply FILE          check a job's output and, if it passes, add it to the project's descriptions

Describing needs judgment, so agents write the texts, one job each, by following the brief. Jobs are
independent: run them side by side.
`

func cmdDescribe(args []string, tool semver.Version, out io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(out, describeUsage)
		return nil
	}
	switch args[0] {
	case "prepare":
		return cmdDescribePrepare(args[1:], tool, out)
	case "check":
		return cmdDescribeCheck(args[1:], tool, out, false)
	case "apply":
		return cmdDescribeCheck(args[1:], tool, out, true)
	}
	return fmt.Errorf("unknown describe command %q\n\n%s", args[0], describeUsage)
}

// mapOf loads a project's map, which must describe its sole repository.
func mapOf(w *workspace.Workspace, p *workspace.Project) (*model.Map, workspace.Repo, error) {
	m, _, err := model.Load(w.ProjectDir(p.Name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, workspace.Repo{}, fmt.Errorf("project %s has no map yet; run `ortel map prepare` and have an agent follow the brief", p.Name)
	}
	if err != nil {
		return nil, workspace.Repo{}, err
	}
	r, err := soleRepo(p)
	if err != nil {
		return nil, r, err
	}
	if len(m.Repos) != 1 || m.Repos[0].ID != r.ID {
		return nil, r, fmt.Errorf("the map of %s doesn't describe repository %s; map it again with `ortel map prepare`", p.Name, r.ID)
	}
	return m, r, nil
}

func cmdDescribePrepare(args []string, tool semver.Version, out io.Writer) error {
	fs, wsFlag := newFlags("describe prepare", "[PROJECT]", out)
	all := fs.Bool("all", false, "describe everything again, not only what is missing or changed")
	max := fs.Int("max", 150, "most texts in one job (an element, a file and each declaration count one)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	w, err := openWorkspace(*wsFlag)
	if err != nil {
		return err
	}
	if err := w.CheckCompat(tool, true); err != nil {
		return err
	}
	p, err := pickProject(w, fs.Args())
	if err != nil {
		return err
	}
	m, r, err := mapOf(w, p)
	if err != nil {
		return err
	}
	snap, st, g, err := snapshotAt(w, p, r, m.Repos[0].Commit)
	if err != nil {
		return err
	}
	pdir := w.ProjectDir(p.Name)
	have, err := describe.Load(pdir, r.ID)
	if err != nil {
		return err
	}
	brief, briefID, err := mapjob.Brief("describe")
	if err != nil {
		return err
	}
	jobs := describe.Plan(m, snap, have, *all, *max)
	if len(jobs) == 0 {
		fmt.Fprintf(out, "Everything in %s's map is described. Run with -all to describe it again.\n", p.Name)
		return nil
	}
	src := filepath.Join(w.CacheDir(), "checkouts", p.Name, r.ID)
	if err := index.Checkout(g, src, snap.Commit); err != nil {
		return fmt.Errorf("checking out the source: %w", err)
	}
	rel := func(path string) string {
		r, err := filepath.Rel(w.Dir, path)
		if err != nil {
			return path
		}
		return filepath.ToSlash(r)
	}
	texts := 0
	fmt.Fprintf(out, "Prepared %d describe jobs for %s at %s:\n", len(jobs), r.ID, short(snap.Commit))
	for _, j := range jobs {
		skel := describe.Skeleton(j, r.ID, snap, briefID)
		b, err := jsonout.Marshal(skel)
		if err != nil {
			return err
		}
		h := sha256.New()
		fmt.Fprintf(h, "describe\n%s\n%s\n", briefID, snap.Commit)
		h.Write(b)
		id := "describe-" + r.ID + "-" + hex.EncodeToString(h.Sum(nil))[:10]
		dir := filepath.Join(w.CacheDir(), "jobs", p.Name, id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		job := &mapjob.Job{
			ID: id, Kind: "describe", Brief: briefID, Tool: ortel.Version, Project: p.Name,
			Repo:  mapjob.JobRepo{ID: r.ID, URL: r.URL, Commit: snap.Commit, Tree: snap.Tree},
			Facts: filepath.Base(st.Path[:len(st.Path)-len(filepath.Ext(st.Path))]),
			Inputs: mapjob.JobFiles{
				Brief: rel(filepath.Join(dir, "brief.md")), Snapshot: rel(st.Path), Source: rel(src),
				Map: rel(filepath.Join(model.Dir(pdir), model.MapFile)), Skeleton: rel(filepath.Join(dir, "skeleton.json")),
			},
			Output: rel(filepath.Join(dir, describe.File)),
			Schema: "descriptions.schema.json",
		}
		if err := os.WriteFile(filepath.Join(dir, "brief.md"), brief, 0o644); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, "skeleton.json"), b, 0o644); err != nil {
			return err
		}
		// An output already started for the same job is kept, so an agent can pick up where it left off.
		if _, err := os.Stat(filepath.Join(dir, describe.File)); err != nil {
			if err := os.WriteFile(filepath.Join(dir, describe.File), b, 0o644); err != nil {
				return err
			}
		}
		if err := jsonout.WriteFile(filepath.Join(dir, "job.json"), job); err != nil {
			return err
		}
		n := count(skel)
		texts += n
		fmt.Fprintf(out, "  %s  %d texts: %s\n", job.Output, n, scope(j))
	}
	fmt.Fprintf(out, "\n%d texts in all. For each job an agent follows the brief next to its output, fills the output in, then runs\n  ortel describe apply OUTPUT\n", texts)
	return nil
}

func count(s *describe.Store) int {
	n := len(s.Elements)
	for _, f := range s.Files {
		n += 1 + len(f.Symbols)
	}
	return n
}

// scope names what a job covers, briefly.
func scope(j describe.Job) string {
	els := append([]string(nil), j.Elements...)
	sort.Strings(els)
	s := ""
	for i, e := range els {
		if i == 3 {
			s += fmt.Sprintf(" and %d more", len(els)-3)
			break
		}
		if i > 0 {
			s += ", "
		}
		s += e
	}
	if len(j.Files) > 0 {
		s += fmt.Sprintf(" (%d files)", len(j.Files))
	}
	return s
}

func cmdDescribeCheck(args []string, tool semver.Version, out io.Writer, apply bool) error {
	name := "describe check"
	if apply {
		name = "describe apply"
	}
	fs, wsFlag := newFlags(name, "FILE", out)
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("expected one job output file, got %d", fs.NArg())
	}
	file := fs.Arg(0)
	var job mapjob.Job
	b, err := os.ReadFile(filepath.Join(filepath.Dir(file), "job.json"))
	if err != nil {
		return fmt.Errorf("%s isn't in a describe job's folder (no job.json next to it); run `ortel describe prepare`", file)
	}
	if err := json.Unmarshal(b, &job); err != nil {
		return err
	}
	if job.Kind != "describe" {
		return fmt.Errorf("%s belongs to a %s job, not a describe job", file, job.Kind)
	}
	w, err := openWorkspace(*wsFlag)
	if err != nil {
		return err
	}
	if err := w.CheckCompat(tool, apply); err != nil {
		return err
	}
	if rep := validate.JSONFile(file, "descriptions.schema.json"); !rep.OK() {
		for _, i := range rep.Issues {
			fmt.Fprintln(out, i)
		}
		fmt.Fprintf(out, "%s: doesn't match the descriptions format; fix it and check again\n", file)
		return exitError(1)
	}
	got, err := describe.Read(file)
	if err != nil {
		return err
	}
	skel, err := describe.Read(filepath.Join(w.Dir, filepath.FromSlash(job.Inputs.Skeleton)))
	if err != nil {
		return err
	}
	issues := describe.Check(got, skel)
	for _, i := range issues {
		fmt.Fprintln(out, i)
	}
	if len(issues) > 0 {
		fmt.Fprintf(out, "%s: %d problems; fix them and check again\n", file, len(issues))
		return exitError(1)
	}
	if !apply {
		fmt.Fprintf(out, "%s: all %d texts written.\n\nNext: ortel describe apply %s\n", file, count(got), file)
		return nil
	}
	p, err := w.LoadProject(job.Project)
	if err != nil {
		return err
	}
	m, r, err := mapOf(w, p)
	if err != nil {
		return err
	}
	if m.Repos[0].Commit != job.Repo.Commit {
		return fmt.Errorf("this job describes %s, but the map is now at %s; run `ortel describe prepare` again", short(job.Repo.Commit), short(m.Repos[0].Commit))
	}
	snap, _, _, err := snapshotAt(w, p, r, m.Repos[0].Commit)
	if err != nil {
		return err
	}
	pdir := w.ProjectDir(p.Name)
	store, err := describe.Load(pdir, r.ID)
	if err != nil {
		return err
	}
	describe.Merge(store, got)
	describe.Prune(store, m, snap)
	if err := describe.Save(pdir, store); err != nil {
		return err
	}
	left := describe.Plan(m, snap, store, false, 1<<30)
	msg := "everything is described"
	if len(left) > 0 {
		n := 0
		for _, j := range left {
			n += count(describe.Skeleton(j, r.ID, snap, ""))
		}
		msg = fmt.Sprintf("%d texts still to write", n)
	}
	fmt.Fprintf(out, "Added %d texts to %s/data/model/%s; %s.\n", count(got), p.Name, describe.File, msg)
	return nil
}
