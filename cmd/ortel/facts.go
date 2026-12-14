package main

import (
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/dsypniewski/ortel/internal/facts"
	"github.com/dsypniewski/ortel/internal/gitx"
	"github.com/dsypniewski/ortel/internal/semver"
	"github.com/dsypniewski/ortel/internal/workspace"
)

// pickProject returns the named project, or the only one when no name is given.
func pickProject(w *workspace.Workspace, args []string) (*workspace.Project, error) {
	switch {
	case len(args) > 1:
		return nil, fmt.Errorf("expected at most one project name, got %v", args)
	case len(args) == 1:
		if !slices.Contains(w.File.Projects, args[0]) {
			return nil, fmt.Errorf("no project %q in %s (projects: %s)", args[0], w.Dir, strings.Join(w.File.Projects, ", "))
		}
		return w.LoadProject(args[0])
	case len(w.File.Projects) == 1:
		return w.LoadProject(w.File.Projects[0])
	case len(w.File.Projects) == 0:
		return nil, fmt.Errorf("the workspace has no projects yet; add one with `ortel init NAME --repo URL`")
	}
	return nil, fmt.Errorf("the workspace has several projects; name one: %s", strings.Join(w.File.Projects, ", "))
}

// pickRepos returns the project's repositories, or just the one named by --repo.
func pickRepos(p *workspace.Project, only string) ([]workspace.Repo, error) {
	if only == "" {
		return p.Repos, nil
	}
	for _, r := range p.Repos {
		if r.ID == only {
			return []workspace.Repo{r}, nil
		}
	}
	return nil, fmt.Errorf("project %s has no repository %q", p.Name, only)
}

func cloneDir(w *workspace.Workspace, project, repo string) string {
	return filepath.Join(w.CacheDir(), "repos", project, repo+".git")
}

func cmdIngest(args []string, tool semver.Version, out io.Writer) error {
	fs, wsFlag := newFlags("ingest", "[PROJECT]", out)
	only := fs.String("repo", "", "only this repository (its id in project.json)")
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
	repos, err := pickRepos(p, *only)
	if err != nil {
		return err
	}
	for _, r := range repos {
		start := time.Now()
		g, cloned, err := gitx.CloneOrFetch(r.URL, cloneDir(w, p.Name, r.ID))
		if err != nil {
			return fmt.Errorf("%s: %w", r.ID, err)
		}
		branch := r.Branch
		if branch == "" {
			if branch, err = g.DefaultBranch(); err != nil {
				return fmt.Errorf("%s: %w", r.ID, err)
			}
		}
		commit, _, err := g.Resolve(branch)
		if err != nil {
			return fmt.Errorf("%s: branch %q: %w", r.ID, branch, err)
		}
		verb := "Updated"
		if cloned {
			verb = "Cloned"
		}
		fmt.Fprintf(out, "%s %s: %s at %s (%s)\n", verb, r.ID, branch, commit[:12], time.Since(start).Round(10*time.Millisecond))
	}
	fmt.Fprintf(out, "\nNext: run `ortel facts`.\n")
	return nil
}

func cmdFacts(args []string, tool semver.Version, out io.Writer) error {
	fs, wsFlag := newFlags("facts", "[PROJECT]", out)
	only := fs.String("repo", "", "only this repository (its id in project.json)")
	at := fs.String("at", "", "commit, tag or branch to read (default: the repository's branch)")
	verbose := fs.Bool("v", false, "list every build unit")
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
	repos, err := pickRepos(p, *only)
	if err != nil {
		return err
	}
	if *at != "" && len(repos) > 1 {
		return fmt.Errorf("--at needs --repo when the project has several repositories")
	}
	for i, r := range repos {
		if i > 0 {
			fmt.Fprintln(out)
		}
		g, err := gitx.Open(cloneDir(w, p.Name, r.ID))
		if err != nil {
			return fmt.Errorf("%s isn't cloned yet; run `ortel ingest` first", r.ID)
		}
		rev := *at
		if rev == "" {
			if rev = r.Branch; rev == "" {
				if rev, err = g.DefaultBranch(); err != nil {
					return err
				}
			}
		}
		start := time.Now()
		snap, st, err := facts.Build(g, r.ID, rev, facts.Options{
			CacheDir: w.CacheDir(), Project: p.Name, Exclude: append(slices.Clone(p.Exclude), r.Exclude...),
		})
		if err != nil {
			return fmt.Errorf("%s: %w", r.ID, err)
		}
		printSnapshot(out, w, snap, st, rev, time.Since(start), *verbose)
	}
	return nil
}

func printSnapshot(out io.Writer, w *workspace.Workspace, s *facts.Snapshot, st facts.Stats, rev string, took time.Duration, verbose bool) {
	fmt.Fprintf(out, "%s at %s (%s)\n", s.Repo, s.Commit[:12], rev)
	how := fmt.Sprintf("%d read, %d from cache, %d fetched", st.Read, st.FromCache, st.Fetched)
	if st.SnapshotHit {
		how = "unchanged since the last run"
	}
	fmt.Fprintf(out, "  Files:     %d, %d with facts (%d generated); %s; %s\n", s.Summary.Files, s.Summary.WithFacts, s.Summary.Generated, how, took.Round(time.Millisecond))
	fmt.Fprintf(out, "  Languages: %s\n", countList(s.Summary.Languages))
	fmt.Fprintf(out, "  Units:     %s\n", countList(s.Summary.Units))

	var services, rpcs, k8s, tf int
	for _, f := range s.Files {
		if f.Facts == nil {
			continue
		}
		for _, sym := range f.Facts.Symbols {
			switch {
			case sym.Kind == "proto-service":
				services++
			case sym.Kind == "proto-rpc":
				rpcs++
			case sym.Kind == "k8s-object":
				k8s++
			case strings.HasPrefix(sym.Kind, "tf-resource") || sym.Kind == "tf-module":
				tf++
			}
		}
	}
	fmt.Fprintf(out, "  Contracts: %d gRPC services, %d rpcs\n", services, rpcs)
	fmt.Fprintf(out, "  Deploy:    %d Kubernetes objects, %d Terraform resources and modules\n", k8s, tf)
	if verbose {
		for _, u := range s.Units {
			extra := ""
			if u.Test {
				extra = " (test)"
			}
			fmt.Fprintf(out, "    %-17s %-28s %s%s\n", u.Kind, u.Name, u.Path, extra)
		}
	}
	if rel, err := filepath.Rel(w.Dir, st.Path); err == nil {
		fmt.Fprintf(out, "  Written:   %s\n", rel)
	}
}

func countList(m map[string]int) string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if m[keys[i]] != m[keys[j]] {
			return m[keys[i]] > m[keys[j]]
		}
		return keys[i] < keys[j]
	})
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = fmt.Sprintf("%s %d", k, m[k])
	}
	if len(parts) == 0 {
		return "none"
	}
	return strings.Join(parts, ", ")
}
