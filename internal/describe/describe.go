// Package describe plans and checks describe jobs: an agent writes what each element, file and declaration of a
// map does and is responsible for, following briefs/describe.md. Ortel splits the work into jobs of a bounded
// size, hands each agent a skeleton with every text to write left empty, checks the result covers exactly that
// skeleton, and merges it into the project's descriptions (data/model/descriptions.json).
//
// A file's description records the blob it was written from, so a changed file is described again and an
// unchanged one never is. An element is described again when any file it owns changes.
package describe

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/dsypniewski/ortel/internal/facts"
	"github.com/dsypniewski/ortel/internal/jsonout"
	"github.com/dsypniewski/ortel/internal/model"
)

// File is the name of the descriptions in a project's data/model folder.
const File = "descriptions.json"

// FormatVersion is the version of the descriptions format (schemas/descriptions.schema.json).
const FormatVersion = 1

// Store is every description of one repository's map. A job's output and skeleton have the same shape, holding
// only that job's part.
type Store struct {
	Format   int                 `json:"format"`
	Repo     string              `json:"repo"`
	Brief    string              `json:"brief,omitempty"` // the brief the texts were written to (the latest, for the store)
	Elements map[string]string   `json:"elements"`        // element id -> what it does and is responsible for
	Files    map[string]FileText `json:"files"`           // path -> its description
}

// FileText describes one file and the declarations in it.
type FileText struct {
	Blob    string            `json:"blob"` // the file contents the text was written from
	Text    string            `json:"text"`
	Symbols map[string]string `json:"symbols,omitempty"` // declaration key (see facts.Decls) -> what it does
}

// Limits on text lengths, in characters: long enough for a clear account, short enough to read in a panel.
const (
	MaxElement = 1200
	MaxFile    = 600
	MaxSymbol  = 300
)

// New returns an empty store for a repository.
func New(repo string) *Store {
	return &Store{Format: FormatVersion, Repo: repo, Elements: map[string]string{}, Files: map[string]FileText{}}
}

// Load reads a project's descriptions, or returns an empty store when it has none yet.
func Load(projectDir, repo string) (*Store, error) {
	s, err := Read(filepath.Join(model.Dir(projectDir), File))
	if errors.Is(err, os.ErrNotExist) {
		return New(repo), nil
	}
	return s, err
}

// Read reads a descriptions file.
func Read(path string) (*Store, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var s Store
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if s.Elements == nil {
		s.Elements = map[string]string{}
	}
	if s.Files == nil {
		s.Files = map[string]FileText{}
	}
	return &s, nil
}

// Save writes a project's descriptions.
func Save(projectDir string, s *Store) error {
	return jsonout.WriteFile(filepath.Join(model.Dir(projectDir), File), s)
}

// Job is one part of the work: elements to describe and files (with their declarations) to describe.
type Job struct {
	Elements []string
	Files    []string
}

// Plan splits what is missing or out of date into jobs of at most maxItems texts each (a file and each of its
// declarations count one). An element goes in the job of its first file, or, when it owns no file that needs
// work, in a job of such elements. With all set, everything is described again.
func Plan(m *model.Map, snap *facts.Snapshot, have *Store, all bool, maxItems int) []Job {
	owners, _ := model.Owners(m, paths(snap))
	byPath := files(snap)
	stale := map[string][]string{} // element -> its files to describe
	var order []string
	for _, f := range snap.Files {
		o := owners[f.Path].Element
		if o == "" || generated(f) {
			continue
		}
		if t, ok := have.Files[f.Path]; ok && !all && t.Blob == f.Blob && covers(t, &f) {
			continue
		}
		if stale[o] == nil {
			order = append(order, o)
		}
		stale[o] = append(stale[o], f.Path)
	}
	var jobs []Job
	cur, size := Job{}, 0
	flush := func() {
		if len(cur.Elements)+len(cur.Files) > 0 {
			jobs = append(jobs, cur)
		}
		cur, size = Job{}, 0
	}
	// Elements with files to describe, each element's files kept together where they fit.
	sort.Strings(order)
	for _, el := range order {
		need := 1
		for _, p := range stale[el] {
			need += 1 + len(facts.Decls(byPath[p].Facts))
		}
		if size > 0 && size+need > maxItems {
			flush()
		}
		cur.Elements = append(cur.Elements, el)
		size++
		for _, p := range stale[el] {
			n := 1 + len(facts.Decls(byPath[p].Facts))
			if size > 0 && size+n > maxItems {
				flush()
			}
			cur.Files = append(cur.Files, p)
			size += n
		}
	}
	// Elements with nothing stale in their files: described when missing (or all), together.
	for _, e := range m.Elements {
		if stale[e.ID] != nil {
			continue
		}
		if _, ok := have.Elements[e.ID]; ok && !all {
			continue
		}
		if size+1 > maxItems {
			flush()
		}
		cur.Elements = append(cur.Elements, e.ID)
		size++
	}
	flush()
	return jobs
}

// covers reports whether a file's description has a text for each of its declarations.
func covers(t FileText, f *facts.File) bool {
	for _, d := range facts.Decls(f.Facts) {
		if _, ok := t.Symbols[d.Key]; !ok {
			return false
		}
	}
	return true
}

// Skeleton is a job's output with every text left empty: the agent fills it in.
func Skeleton(j Job, repo string, snap *facts.Snapshot, brief string) *Store {
	s := New(repo)
	s.Brief = brief
	byPath := files(snap)
	for _, e := range j.Elements {
		s.Elements[e] = ""
	}
	for _, p := range j.Files {
		f := byPath[p]
		t := FileText{Blob: f.Blob}
		for _, d := range facts.Decls(f.Facts) {
			if t.Symbols == nil {
				t.Symbols = map[string]string{}
			}
			t.Symbols[d.Key] = ""
		}
		s.Files[p] = t
	}
	return s
}

// Check compares a job's output with its skeleton: the same elements, files, blobs and declarations, every text
// written, plain and within its limit. It returns one line per problem.
func Check(out, skel *Store) []string {
	var issues []string
	add := func(format string, a ...any) { issues = append(issues, fmt.Sprintf(format, a...)) }
	if out.Repo != skel.Repo {
		add("repo is %q, the job is for %q", out.Repo, skel.Repo)
	}
	text := func(where, t string, limit int) {
		switch {
		case strings.TrimSpace(t) == "":
			add("%s: no text yet", where)
		case utf8.RuneCountInString(t) > limit:
			add("%s: %d characters, keep it under %d", where, utf8.RuneCountInString(t), limit)
		case t != strings.TrimSpace(t):
			add("%s: starts or ends with spaces", where)
		}
	}
	for _, id := range sortedKeys(skel.Elements) {
		t, ok := out.Elements[id]
		if !ok {
			add("element %s: missing", id)
			continue
		}
		text("element "+id, t, MaxElement)
	}
	for _, id := range sortedKeys(out.Elements) {
		if _, ok := skel.Elements[id]; !ok {
			add("element %s: not part of this job", id)
		}
	}
	for _, p := range sortedKeys(skel.Files) {
		want := skel.Files[p]
		got, ok := out.Files[p]
		if !ok {
			add("file %s: missing", p)
			continue
		}
		if got.Blob != want.Blob {
			add("file %s: blob changed; keep the blob from the skeleton", p)
		}
		text("file "+p, got.Text, MaxFile)
		for _, k := range sortedKeys(want.Symbols) {
			t, ok := got.Symbols[k]
			if !ok {
				add("file %s: declaration %s missing", p, k)
				continue
			}
			text("file "+p+": declaration "+k, t, MaxSymbol)
			if strings.Contains(t, "\n") {
				add("file %s: declaration %s: keep it to one paragraph", p, k)
			}
		}
		for _, k := range sortedKeys(got.Symbols) {
			if _, ok := want.Symbols[k]; !ok {
				add("file %s: declaration %s isn't in the skeleton", p, k)
			}
		}
	}
	for _, p := range sortedKeys(out.Files) {
		if _, ok := skel.Files[p]; !ok {
			add("file %s: not part of this job", p)
		}
	}
	return issues
}

// Merge puts a checked job output into the store.
func Merge(s, out *Store) {
	for id, t := range out.Elements {
		s.Elements[id] = t
	}
	for p, t := range out.Files {
		s.Files[p] = t
	}
	if out.Brief != "" {
		s.Brief = out.Brief
	}
}

// Prune drops descriptions of elements no longer in the map and of files no longer in the snapshot, so the
// store holds only what the map's commit has.
func Prune(s *Store, m *model.Map, snap *facts.Snapshot) {
	els := map[string]bool{}
	for _, e := range m.Elements {
		els[e.ID] = true
	}
	for id := range s.Elements {
		if !els[id] {
			delete(s.Elements, id)
		}
	}
	byPath := files(snap)
	for p := range s.Files {
		if byPath[p] == nil {
			delete(s.Files, p)
		}
	}
}

func paths(snap *facts.Snapshot) []string {
	out := make([]string, len(snap.Files))
	for i, f := range snap.Files {
		out[i] = f.Path
	}
	return out
}

func files(snap *facts.Snapshot) map[string]*facts.File {
	out := map[string]*facts.File{}
	for i := range snap.Files {
		out[snap.Files[i].Path] = &snap.Files[i]
	}
	return out
}

func generated(f facts.File) bool { return f.Facts != nil && f.Facts.Generated }

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
