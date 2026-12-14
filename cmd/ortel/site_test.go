package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dsypniewski/ortel/internal/view"
	"github.com/dsypniewski/ortel/internal/workspace"
)

// checkSiteHandler serves the project in dir (which has a map) and fetches each viewer file.
func checkSiteHandler(t *testing.T, dir string) {
	t.Helper()
	w, err := workspace.Open(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	p, err := pickProject(w, nil)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(siteHandler(func() (*view.View, error) { return loadView(w, p) }))
	defer srv.Close()
	for path, want := range map[string]string{
		"/":          "<title>",
		"/app.js":    "ORTEL_DATA",
		"/style.css": "--accent",
		"/data.js":   `"id": "shop.frontend"`,
		"/nope.js":   "404",
		"/../go.mod": "404",
		"/viewer/x":  "404",
	} {
		resp, err := http.Get(srv.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		got := string(b)
		if resp.StatusCode == 404 {
			got = "404"
		}
		if !strings.Contains(got, want) {
			t.Errorf("GET %s: %d, want %q in %.80s", path, resp.StatusCode, want, b)
		}
	}
}
