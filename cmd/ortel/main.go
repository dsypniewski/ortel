// Command ortel maps codebases and their history. See docs/design.md.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/dsypniewski/ortel"
	"github.com/dsypniewski/ortel/internal/semver"
	"github.com/dsypniewski/ortel/internal/validate"
	"github.com/dsypniewski/ortel/internal/workspace"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

const usage = `ortel maps codebases and their history.

Usage:
  ortel init [flags] [PROJECT]        make this folder a workspace (if it isn't one) and add a project to it
  ortel ingest [flags] [PROJECT]      clone or update the project's repositories (blobless, into .cache/)
  ortel facts [flags] [PROJECT]       extract facts (imports, contracts, build units, deployment) at a commit
  ortel index [flags] [PROJECT]       find what calls what with each language's indexer (see docs/indexing.md)
  ortel map COMMAND                   plan, check, apply and show the project's map (run "ortel map" for details)
  ortel describe COMMAND              have agents describe every element, file and declaration ("ortel describe")
  ortel serve [flags] [PROJECT]       browse the map at http://127.0.0.1:7878/
  ortel build-site [flags] [PROJECT]  write the viewer and its data as a static site
  ortel validate [flags]              check the workspace: schemas, ids, versions
  ortel workspace [flags]             show the workspace this folder belongs to
  ortel version                       print the version

Run "ortel COMMAND -h" for a command's flags.
`

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		fmt.Fprint(stdout, usage)
		return 0
	}
	tool, err := semver.Parse(ortel.Version)
	if err != nil {
		fmt.Fprintf(stderr, "ortel: bad build version %q: %v\n", ortel.Version, err)
		return 2
	}
	cmds := map[string]func([]string, semver.Version, io.Writer) error{
		"init":       cmdInit,
		"ingest":     cmdIngest,
		"facts":      cmdFacts,
		"index":      cmdIndex,
		"map":        cmdMap,
		"describe":   cmdDescribe,
		"serve":      cmdServe,
		"build-site": cmdBuildSite,
		"validate":   cmdValidate,
		"workspace":  cmdWorkspace,
		"version": func([]string, semver.Version, io.Writer) error {
			fmt.Fprintf(stdout, "ortel %s (data layout %d)\n", ortel.Version, ortel.SchemaVersion)
			return nil
		},
	}
	cmd, ok := cmds[args[0]]
	if !ok {
		fmt.Fprintf(stderr, "ortel: unknown command %q\n\n%s", args[0], usage)
		return 2
	}
	if err := cmd(args[1:], tool, stdout); err != nil {
		var ee exitError
		if errors.As(err, &ee) {
			return int(ee)
		}
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		fmt.Fprintf(stderr, "ortel %s: %v\n", args[0], err)
		return 1
	}
	return 0
}

// exitError ends the command with a status code after it has printed its own output.
type exitError int

func (e exitError) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

func newFlags(name, args string, out io.Writer) (*flag.FlagSet, *string) {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(out)
	ws := fs.String("workspace", "", "workspace folder (default: the folder holding "+workspace.FileName+", from here upwards)")
	fs.Usage = func() {
		fmt.Fprintf(out, "Usage: ortel %s [flags] %s\n\nFlags:\n", name, args)
		fs.PrintDefaults()
	}
	return fs, ws
}

// openWorkspace finds the workspace from the current folder, or uses --workspace exactly.
func openWorkspace(flagVal string) (*workspace.Workspace, error) {
	if flagVal != "" {
		return workspace.Open(flagVal, true)
	}
	return workspace.Open(".", false)
}

func cmdInit(args []string, tool semver.Version, out io.Writer) error {
	fs, wsFlag := newFlags("init", "[PROJECT]", out)
	title := fs.String("title", "", "project display name (default: the project name)")
	var core, supporting multiFlag
	fs.Var(&core, "repo", "repository that is part of the system (clone URL or local path; repeatable)")
	fs.Var(&supporting, "supporting", "repository read for context only, such as docs or shared libraries (repeatable)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return fmt.Errorf("expected at most one project name, got %v", fs.Args())
	}

	dir := *wsFlag
	if dir == "" {
		if found, err := workspace.Find("."); err == nil {
			dir = found
		} else {
			dir = "."
		}
	}
	w, created, err := workspace.Init(dir, tool)
	if err != nil {
		return err
	}
	if created {
		fmt.Fprintf(out, "Created workspace %s (pins ortel %s, %s)\n", w.Dir, w.File.Ortel, w.File.Remote)
	} else {
		fmt.Fprintf(out, "Using workspace %s\n", w.Dir)
	}
	if err := w.CheckCompat(tool, true); err != nil {
		return err
	}
	if fs.NArg() == 0 {
		if len(core)+len(supporting) > 0 || *title != "" {
			return errors.New("--repo, --supporting and --title need a project name")
		}
		return nil
	}

	var repos []workspace.Repo
	for _, group := range []struct {
		urls multiFlag
		role string
	}{{core, "core"}, {supporting, "supporting"}} {
		for _, u := range group.urls {
			r, err := workspace.RepoFromURL(u, group.role)
			if err != nil {
				return err
			}
			repos = append(repos, r)
		}
	}
	name := fs.Arg(0)
	p, err := w.AddProject(name, *title, repos, tool)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Created project %s with %d repositories\n", p.Name, len(p.Repos))
	for _, r := range p.Repos {
		fmt.Fprintf(out, "  %-24s %-10s %s\n", r.ID, r.Role, r.URL)
	}
	fmt.Fprintf(out, "\nNext: edit %s/project.json if needed, then run `ortel validate`.\n", name)
	return nil
}

func cmdValidate(args []string, tool semver.Version, out io.Writer) error {
	fs, wsFlag := newFlags("validate", "", out)
	if err := fs.Parse(args); err != nil {
		return err
	}
	w, err := openWorkspace(*wsFlag)
	if err != nil {
		return err
	}
	rep, err := validate.Workspace(w.Dir, tool)
	if err != nil {
		return err
	}
	errs, warns := 0, 0
	for _, i := range rep.Issues {
		fmt.Fprintln(out, i)
		if i.Warning {
			warns++
		} else {
			errs++
		}
	}
	fmt.Fprintf(out, "%s: %d projects, %d errors, %d warnings\n", w.Dir, len(w.File.Projects), errs, warns)
	if !rep.OK() {
		return exitError(1)
	}
	return nil
}

func cmdWorkspace(args []string, tool semver.Version, out io.Writer) error {
	fs, wsFlag := newFlags("workspace", "", out)
	if err := fs.Parse(args); err != nil {
		return err
	}
	w, err := openWorkspace(*wsFlag)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Workspace:  %s\nPins ortel: %s\nLayout:     %d\nKept in:    %s\n", w.Dir, w.File.Ortel, w.File.Schema, orDefault(w.File.Remote, "local"))
	if err := w.CheckCompat(tool, true); err != nil {
		fmt.Fprintf(out, "Note:       %v\n", err)
	}
	fmt.Fprintf(out, "Projects:   %d\n", len(w.File.Projects))
	for _, name := range w.File.Projects {
		p, err := w.LoadProject(name)
		if err != nil {
			fmt.Fprintf(out, "  %s (unreadable: %v)\n", name, err)
			continue
		}
		fmt.Fprintf(out, "  %s: %s, %d repositories\n", name, p.Title, len(p.Repos))
	}
	return nil
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}
