package main

import (
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/dsypniewski/ortel/internal/describe"
	"github.com/dsypniewski/ortel/internal/model"
	"github.com/dsypniewski/ortel/internal/semver"
	"github.com/dsypniewski/ortel/internal/view"
	"github.com/dsypniewski/ortel/internal/workspace"
)

// loadView reads the project's map and the facts of its commit, and builds what the viewer shows.
func loadView(w *workspace.Workspace, p *workspace.Project) (*view.View, error) {
	m, _, err := model.Load(w.ProjectDir(p.Name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("project %s has no map yet; run `ortel map prepare` and have an agent follow the brief (in Claude Code: /ortel map)", p.Name)
	}
	if err != nil {
		return nil, err
	}
	r, err := soleRepo(p)
	if err != nil {
		return nil, err
	}
	if len(m.Repos) != 1 || m.Repos[0].ID != r.ID {
		return nil, fmt.Errorf("the map of %s doesn't describe repository %s; map it again with `ortel map prepare`", p.Name, r.ID)
	}
	snap, _, _, err := snapshotAt(w, p, r, m.Repos[0].Commit)
	if err != nil {
		return nil, err
	}
	calls, err := loadIndex(w, p, snap)
	if err != nil {
		return nil, err
	}
	desc, err := describe.Load(w.ProjectDir(p.Name), r.ID)
	if err != nil {
		return nil, err
	}
	return view.Build(m, snap, view.Project{Name: p.Name, Title: p.Title}, r.URL, calls, desc), nil
}

func cmdBuildSite(args []string, tool semver.Version, out io.Writer) error {
	fs, wsFlag := newFlags("build-site", "[PROJECT]", out)
	dir := fs.String("o", "", "folder to write the site to (default: .cache/site/PROJECT in the workspace)")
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
	v, err := loadView(w, p)
	if err != nil {
		return err
	}
	if *dir == "" {
		*dir = filepath.Join(w.CacheDir(), "site", p.Name)
	}
	files, err := view.WriteSite(*dir, v)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Wrote the %s site to %s (%s, %d elements, %d relations).\n", p.Name, *dir, strings.Join(files, ", "), len(v.Elements), len(v.Relations))
	fmt.Fprintf(out, "Open %s in a browser, copy the folder to any static host, or run `ortel serve`.\n", filepath.Join(*dir, "index.html"))
	return nil
}

func cmdServe(args []string, tool semver.Version, out io.Writer) error {
	fs, wsFlag := newFlags("serve", "[PROJECT]", out)
	addr := fs.String("addr", "127.0.0.1:7878", "address to listen on")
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
	// Fail now, not on the first page load, if there is nothing to show.
	if _, err := loadView(w, p); err != nil {
		return err
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "Serving the %s map at http://%s/ (reads the map again on every page load; Ctrl-C stops).\n", p.Name, ln.Addr())
	return http.Serve(ln, siteHandler(func() (*view.View, error) { return loadView(w, p) }))
}

// siteHandler serves the viewer, building data.js on every request so edits to the map show on reload.
func siteHandler(load func() (*view.View, error)) http.Handler {
	types := map[string]string{".html": "text/html; charset=utf-8", ".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8", ".md": "text/plain; charset=utf-8"}
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(rw, "only GET", http.StatusMethodNotAllowed)
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		var body []byte
		var err error
		if name == view.DataFile {
			var v *view.View
			if v, err = load(); err == nil {
				body, err = view.DataJS(v)
			}
			if err != nil {
				http.Error(rw, err.Error(), http.StatusInternalServerError)
				return
			}
		} else if body, err = view.ViewerFile(name); err != nil {
			http.NotFound(rw, r)
			return
		}
		rw.Header().Set("Content-Type", types[path.Ext(name)])
		rw.Header().Set("Cache-Control", "no-store")
		rw.Write(body)
	})
}
