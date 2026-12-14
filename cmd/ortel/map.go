package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dsypniewski/ortel"
	"github.com/dsypniewski/ortel/internal/facts"
	"github.com/dsypniewski/ortel/internal/gitx"
	"github.com/dsypniewski/ortel/internal/jsonout"
	"github.com/dsypniewski/ortel/internal/mapjob"
	"github.com/dsypniewski/ortel/internal/model"
	"github.com/dsypniewski/ortel/internal/semver"
	"github.com/dsypniewski/ortel/internal/validate"
	"github.com/dsypniewski/ortel/internal/workspace"
)

const mapUsage = `Usage: ortel map COMMAND [flags]

  prepare [PROJECT]   plan a map job for an agent: brief, facts digest and source checkout under .cache/jobs/
  check FILE          check a map proposal against the rules and the facts, without changing anything ("-": stdin)
  apply FILE          check a proposal and, if it passes, write it as the project's map (data/model/)
  show [PROJECT]      print the project's map as a tree

Mapping needs judgment, so an agent writes the proposal by following the brief. In Claude Code, "/ortel map" does
all of it.
`

func cmdMap(args []string, tool semver.Version, out io.Writer) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Fprint(out, mapUsage)
		return nil
	}
	switch args[0] {
	case "prepare":
		return cmdMapPrepare(args[1:], tool, out)
	case "check":
		return cmdMapCheck(args[1:], tool, out, false)
	case "apply":
		return cmdMapCheck(args[1:], tool, out, true)
	case "show":
		return cmdMapShow(args[1:], tool, out)
	}
	return fmt.Errorf("unknown map command %q\n\n%s", args[0], mapUsage)
}

// soleRepo returns the project's only repository; maps cover one repository until Phase D.
func soleRepo(p *workspace.Project) (workspace.Repo, error) {
	if len(p.Repos) != 1 {
		return workspace.Repo{}, fmt.Errorf("project %s has %d repositories; maps cover exactly one until multi-repo support (design Phase D)", p.Name, len(p.Repos))
	}
	return p.Repos[0], nil
}

// snapshotAt builds (or reads from the cache) the facts snapshot of a repository at a commit.
func snapshotAt(w *workspace.Workspace, p *workspace.Project, r workspace.Repo, rev string) (*facts.Snapshot, facts.Stats, *gitx.Repo, error) {
	g, err := gitx.Open(w.CloneDir(p.Name, r.ID))
	if err != nil {
		return nil, facts.Stats{}, nil, fmt.Errorf("%s isn't cloned yet; run `ortel ingest` first", r.ID)
	}
	if rev == "" {
		if rev = r.Branch; rev == "" {
			if rev, err = g.DefaultBranch(); err != nil {
				return nil, facts.Stats{}, nil, err
			}
		}
	}
	s, st, err := facts.Build(g, r.ID, rev, facts.Options{
		CacheDir: w.CacheDir(), Project: p.Name, Exclude: append(slices.Clone(p.Exclude), r.Exclude...),
	})
	return s, st, g, err
}

func cmdMapPrepare(args []string, tool semver.Version, out io.Writer) error {
	fs, wsFlag := newFlags("map prepare", "[PROJECT]", out)
	at := fs.String("at", "", "commit, tag or branch to map (default: the repository's branch)")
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
	r, err := soleRepo(p)
	if err != nil {
		return err
	}
	snap, st, g, err := snapshotAt(w, p, r, *at)
	if err != nil {
		return err
	}
	job, err := mapjob.Prepare(mapjob.Params{
		WorkspaceDir: w.Dir, CacheDir: w.CacheDir(), Project: p.Name, ProjectDir: w.ProjectDir(p.Name),
		Repo:  mapjob.JobRepo{ID: r.ID, URL: r.URL, Commit: snap.Commit, Tree: snap.Tree},
		Clone: g, Snapshot: snap, SnapshotPath: st.Path,
	})
	if err != nil {
		return err
	}
	jobDir := filepath.Dir(job.Output)
	fmt.Fprintf(out, "Prepared job %s: map %s at %s\n", job.ID, r.ID, snap.Commit[:12])
	fmt.Fprintf(out, "  Brief:    %s\n  Facts:    %s\n  Source:   %s\n  Output:   %s\n", job.Inputs.Brief, job.Inputs.Digest, job.Inputs.Source, job.Output)
	if job.Inputs.PreviousMap != "" {
		fmt.Fprintf(out, "  Previous: %s (keep its ids)\n", job.Inputs.PreviousMap)
	}
	fmt.Fprintf(out, "\nAn agent now follows %s/brief.md, writes %s, then runs\n  ortel map check %s\n  ortel map apply %s\n", jobDir, job.Output, job.Output, job.Output)
	return nil
}

func cmdMapCheck(args []string, tool semver.Version, out io.Writer, apply bool) error {
	name := "map check"
	if apply {
		name = "map apply"
	}
	fs, wsFlag := newFlags(name, "FILE", out)
	project := fs.String("project", "", "project the map is for (default: the workspace's only project)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("expected one proposal file, got %d", fs.NArg())
	}
	file := fs.Arg(0)
	if file == "-" {
		// Read the proposal from standard input, for quick what-if checks.
		tmp, err := os.CreateTemp("", "ortel-proposal-*.json")
		if err != nil {
			return err
		}
		defer os.Remove(tmp.Name())
		if _, err := io.Copy(tmp, os.Stdin); err != nil {
			return err
		}
		tmp.Close()
		file = tmp.Name()
	}
	w, err := openWorkspace(*wsFlag)
	if err != nil {
		return err
	}
	if err := w.CheckCompat(tool, apply); err != nil {
		return err
	}
	var pargs []string
	if *project != "" {
		pargs = []string{*project}
	}
	p, err := pickProject(w, pargs)
	if err != nil {
		return err
	}

	if rep := validate.JSONFile(file, "map.schema.json"); !rep.OK() {
		for _, i := range rep.Issues {
			fmt.Fprintln(out, i)
		}
		fmt.Fprintf(out, "%s: doesn't match the map format; fix it and check again\n", file)
		return exitError(1)
	}
	prop, err := model.LoadProposal(file)
	if err != nil {
		return err
	}
	_, reg, err := model.Load(w.ProjectDir(p.Name))
	if errors.Is(err, os.ErrNotExist) {
		reg, err = &model.Registry{Format: model.FormatVersion}, nil
	}
	if err != nil {
		return err
	}
	var snap *facts.Snapshot
	var exclude []string
	if len(prop.Repos) == 1 {
		r, err := soleRepo(p)
		if err != nil {
			return err
		}
		if r.ID != prop.Repos[0].ID {
			return fmt.Errorf("the proposal maps repository %q but project %s has %q", prop.Repos[0].ID, p.Name, r.ID)
		}
		if snap, _, _, err = snapshotAt(w, p, r, prop.Repos[0].Commit); err != nil {
			return err
		}
		exclude = append(slices.Clone(p.Exclude), r.Exclude...)
	}
	issues := model.Check(prop, reg, snap, exclude)
	for _, i := range issues {
		fmt.Fprintln(out, i)
	}
	nerr := model.Errors(issues)
	counts := kindCounts(&prop.Map)
	fmt.Fprintf(out, "%s: %s, %d relations; %d errors, %d warnings\n", file, counts, len(prop.Relations), nerr, len(issues)-nerr)
	if nerr > 0 {
		return exitError(1)
	}
	if !apply {
		fmt.Fprintf(out, "\nNext: ortel map apply %s\n", file)
		return nil
	}
	m, newReg := model.Apply(prop, reg)
	pdir := w.ProjectDir(p.Name)
	if err := model.Save(pdir, m, newReg); err != nil {
		return err
	}
	if err := jsonout.WriteFile(filepath.Join(pdir, "data", "meta.json"), workspace.Meta{Schema: ortel.SchemaVersion, WrittenBy: ortel.Version}); err != nil {
		return err
	}
	added := len(newReg.Elements) - len(reg.Elements)
	fmt.Fprintf(out, "Wrote %s/data/model/: %d new ids, %d retired. Next: ortel map show\n", p.Name, added, len(prop.Retire))
	return nil
}

func kindCounts(m *model.Map) string {
	n := map[string]int{}
	for _, e := range m.Elements {
		n[e.Kind]++
	}
	var parts []string
	for _, k := range model.Kinds {
		if n[k] > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n[k], k))
		}
	}
	if len(parts) == 0 {
		return "no elements"
	}
	return strings.Join(parts, ", ")
}

func cmdMapShow(args []string, tool semver.Version, out io.Writer) error {
	fs, wsFlag := newFlags("map show", "[PROJECT]", out)
	paths := fs.Bool("paths", false, "list the paths each element owns")
	if err := fs.Parse(args); err != nil {
		return err
	}
	w, err := openWorkspace(*wsFlag)
	if err != nil {
		return err
	}
	p, err := pickProject(w, fs.Args())
	if err != nil {
		return err
	}
	m, _, err := model.Load(w.ProjectDir(p.Name))
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("project %s has no map yet; run `ortel map prepare` and have an agent follow the brief (in Claude Code: /ortel map)", p.Name)
	}
	if err != nil {
		return err
	}
	// File counts per element, when the facts for the map's commit are at hand.
	fileCount := map[string]int{}
	if r, err := soleRepo(p); err == nil && len(m.Repos) == 1 {
		if snap, _, _, err := snapshotAt(w, p, r, m.Repos[0].Commit); err == nil {
			var files []string
			for _, f := range snap.Files {
				files = append(files, f.Path)
			}
			owners, _ := model.Owners(m, files)
			for _, o := range owners {
				fileCount[o.Element]++
			}
		}
	}
	for _, r := range m.Repos {
		fmt.Fprintf(out, "%s at %s (%s, %s)\n\n", r.ID, r.Commit[:12], kindCounts(m), plural(len(m.Relations), "relation"))
	}
	var walk func(id, indent string)
	walk = func(id, indent string) {
		e := m.ElementByID(id)
		meta := e.Kind
		if len(e.Tech) > 0 {
			meta += ", " + strings.Join(e.Tech, ", ")
		}
		if n := fileCount[id]; n > 0 {
			meta += ", " + plural(n, "file")
		}
		fmt.Fprintf(out, "%s%s  %s (%s)\n", indent, e.Name, e.ID, meta)
		fmt.Fprintf(out, "%s    %s\n", indent, e.Summary)
		if *paths && len(e.Paths) > 0 {
			fmt.Fprintf(out, "%s    owns: %s\n", indent, strings.Join(e.Paths, " "))
		}
		for _, c := range m.Children(id) {
			walk(c, indent+"  ")
		}
	}
	for _, id := range m.Children("") {
		walk(id, "")
	}
	if len(m.Relations) > 0 {
		fmt.Fprintln(out, "\nRelations:")
		for _, r := range m.Relations {
			proto := ""
			if r.Protocol != "" {
				proto = " (" + r.Protocol + ")"
			}
			inf := ""
			if r.Inferred {
				inf = " [inferred]"
			}
			fmt.Fprintf(out, "  %s %s %s%s%s\n", r.From, r.Kind, r.To, proto, inf)
		}
	}
	return nil
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
