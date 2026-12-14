package view

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/dsypniewski/ortel"
	"github.com/dsypniewski/ortel/internal/jsonout"
)

// DataFile is the file the viewer reads its data from. It is a script, not JSON, so the site also works when
// opened straight from disk (browsers refuse fetch() on file:// pages).
const DataFile = "data.js"

// DataJS returns the contents of data.js for a view.
func DataJS(v *View) ([]byte, error) {
	b, err := jsonout.Marshal(v)
	if err != nil {
		return nil, err
	}
	out := append([]byte("window.ORTEL_DATA = "), b[:len(b)-1]...)
	return append(out, ";\n"...), nil
}

// ViewerFiles returns the paths of the viewer's own files (index.html, app.js, style.css, vendor/…), sorted.
func ViewerFiles() []string {
	var out []string
	fs.WalkDir(ortel.Viewer, "viewer", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			out = append(out, strings.TrimPrefix(p, "viewer/"))
		}
		return nil
	})
	sort.Strings(out)
	return out
}

// ViewerFile returns one of the viewer's files.
func ViewerFile(name string) ([]byte, error) { return fs.ReadFile(ortel.Viewer, "viewer/"+name) }

// Fingerprint adds ?v=<content hash> to every link in index.html that names one of files, so a browser that
// cached an older copy fetches the new one after the site is rebuilt. The hash depends only on the contents.
func Fingerprint(index []byte, files map[string][]byte) []byte {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	out := string(index)
	for _, n := range names {
		sum := sha256.Sum256(files[n])
		for _, attr := range []string{`src="`, `href="`} {
			out = strings.ReplaceAll(out, attr+n+`"`, attr+n+"?v="+hex.EncodeToString(sum[:5])+`"`)
		}
	}
	return []byte(out)
}

// WriteSite writes the viewer and its data into dir, creating it. It returns the files written.
func WriteSite(dir string, v *View) ([]string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	data, err := DataJS(v)
	if err != nil {
		return nil, err
	}
	contents := map[string][]byte{DataFile: data}
	for _, name := range ViewerFiles() {
		b, err := ViewerFile(name)
		if err != nil {
			return nil, err
		}
		contents[name] = b
	}
	contents["index.html"] = Fingerprint(contents["index.html"], contents)
	var written []string
	for _, name := range ViewerFiles() {
		b := contents[name]
		dst := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(dst, b, 0o644); err != nil {
			return nil, err
		}
		written = append(written, name)
	}
	if err := os.WriteFile(filepath.Join(dir, DataFile), data, 0o644); err != nil {
		return nil, err
	}
	return append(written, DataFile), nil
}
