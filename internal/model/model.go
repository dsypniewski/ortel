// Package model holds the system map that agents write and people correct: elements with permanent ids, the
// files each one owns, and relations between them, all backed by evidence. It reads, checks and writes
// <project>/data/model/. It never decides anything itself: the judgment comes from agent jobs (see briefs/).
package model

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/dsypniewski/ortel/internal/jsonout"
)

// FormatVersion is the version of the map files (schemas/map.schema.json, schemas/elements.schema.json).
const FormatVersion = 1

// Element kinds, from design section 4.2.
const (
	System        = "system"
	Container     = "container"
	Component     = "component"
	Interface     = "interface"
	Datastore     = "datastore"
	InfraResource = "infra_resource"
	External      = "external"
	Actor         = "actor"
)

// Kinds lists the element kinds.
var Kinds = []string{System, Container, Component, Interface, Datastore, InfraResource, External, Actor}

// parentKinds says which kinds an element of each kind may sit inside. An empty list means top level only.
var parentKinds = map[string][]string{
	System:        nil,
	Container:     {System},
	Component:     {Container, Component},
	Interface:     {System, Container, Component, Interface},
	Datastore:     {System, Container},
	InfraResource: {System, InfraResource},
	External:      nil,
	Actor:         nil,
}

// RelationKinds lists the relation kinds (design section 4.2, plus uses for actors).
var RelationKinds = []string{"calls", "publishes", "subscribes", "reads", "writes", "deploys", "runs_on", "implements", "exposes", "uses"}

// Map is one analysed state of a project: what the system was at the commits in Repos. In Phase A there is one,
// at HEAD; from Phase B there is one per epoch.
type Map struct {
	Format    int        `json:"format"`
	Repos     []RepoAt   `json:"repos"`
	Analysis  Analysis   `json:"analysis"`
	Elements  []Element  `json:"elements"`
	Relations []Relation `json:"relations"`
}

// RepoAt is a repository at the commit the map describes.
type RepoAt struct {
	ID     string `json:"id"`
	Commit string `json:"commit"`
	Tree   string `json:"tree"`
}

// Analysis records who produced the map, for provenance (design section 4.5). No timestamps: the git commit that
// adds the map records when.
type Analysis struct {
	Job     string `json:"job"`               // job id
	Brief   string `json:"brief"`             // brief id@version
	Tool    string `json:"tool"`              // ortel version that planned and checked the job
	Facts   string `json:"facts"`             // facts snapshot the job read: tree-extractor set
	Model   string `json:"model,omitempty"`   // model the agent session reported
	Session string `json:"session,omitempty"` // link to the agent session
}

// Element is one box on the map.
type Element struct {
	ID       string     `json:"id"`
	Kind     string     `json:"kind"`
	Name     string     `json:"name"`
	Parent   string     `json:"parent,omitempty"`
	Summary  string     `json:"summary"`
	Details  string     `json:"details,omitempty"`
	Tech     []string   `json:"tech,omitempty"`
	Paths    []string   `json:"paths,omitempty"` // owned files: see Owners
	Evidence []Evidence `json:"evidence,omitempty"`
}

// Relation is one arrow on the map.
type Relation struct {
	From     string     `json:"from"`
	To       string     `json:"to"`
	Kind     string     `json:"kind"`
	Protocol string     `json:"protocol,omitempty"`
	Summary  string     `json:"summary,omitempty"`
	Inferred bool       `json:"inferred,omitempty"` // no fact backs it; the agent concluded it from reading
	Evidence []Evidence `json:"evidence,omitempty"`
}

// Evidence points at a file at the map's commit, and optionally at a fact the facts snapshot holds for that file
// ("grpc-calls:CartService", "env-read:PORT", "import:github.com/x/y", "dep:redis", "k8s-object:Service/cart").
type Evidence struct {
	Path  string `json:"path"`
	Fact  string `json:"fact,omitempty"`
	Lines string `json:"lines,omitempty"` // "12" or "12-40"
	Note  string `json:"note,omitempty"`
}

// Registry lists every element id ever used in a project, so ids are never reused (design section 9).
type Registry struct {
	Format   int     `json:"format"`
	Elements []Entry `json:"elements"`
}

// Entry is one registered id.
type Entry struct {
	ID      string   `json:"id"`
	Kind    string   `json:"kind"`
	Since   string   `json:"since"` // commit of the first map that had it
	Retired *Retired `json:"retired,omitempty"`
}

// Retired records when and why an id stopped being used.
type Retired struct {
	Commit string `json:"commit"`
	Reason string `json:"reason"`
}

// Proposal is what a map job writes: a map plus the ids it retires from the previous map.
type Proposal struct {
	Map
	Retire []Retirement `json:"retire,omitempty"`
}

// Retirement retires an id from the previous map.
type Retirement struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

// IDPattern is the shape of element ids: dot-separated slugs, such as shop.cart-service.
var IDPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*(\.[a-z0-9][a-z0-9-]*)*$`)

// Files in <project>/data/model/.
const (
	MapFile      = "map.json"
	RegistryFile = "elements.json"
)

// Dir is the model folder of a project.
func Dir(projectDir string) string { return filepath.Join(projectDir, "data", "model") }

// Load reads the map and registry of a project. A project without a map gives os.ErrNotExist.
func Load(projectDir string) (*Map, *Registry, error) {
	var m Map
	if err := readJSON(filepath.Join(Dir(projectDir), MapFile), &m); err != nil {
		return nil, nil, err
	}
	var r Registry
	if err := readJSON(filepath.Join(Dir(projectDir), RegistryFile), &r); err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			return nil, nil, err
		}
		r.Format = FormatVersion
	}
	return &m, &r, nil
}

// LoadProposal reads a proposal file.
func LoadProposal(file string) (*Proposal, error) {
	var p Proposal
	if err := readJSON(file, &p); err != nil {
		return nil, err
	}
	return &p, nil
}

// Save writes the map and registry, sorted, so the same map always gives the same bytes.
func Save(projectDir string, m *Map, r *Registry) error {
	m.Normalize()
	slices.SortFunc(r.Elements, func(a, b Entry) int { return strings.Compare(a.ID, b.ID) })
	if err := jsonout.WriteFile(filepath.Join(Dir(projectDir), MapFile), m); err != nil {
		return err
	}
	return jsonout.WriteFile(filepath.Join(Dir(projectDir), RegistryFile), r)
}

// Normalize sorts everything without an inherent order.
func (m *Map) Normalize() {
	slices.SortFunc(m.Repos, func(a, b RepoAt) int { return strings.Compare(a.ID, b.ID) })
	slices.SortFunc(m.Elements, func(a, b Element) int { return strings.Compare(a.ID, b.ID) })
	for i := range m.Elements {
		e := &m.Elements[i]
		slices.Sort(e.Tech)
		e.Tech = slices.Compact(e.Tech)
		slices.Sort(e.Paths)
		e.Paths = slices.Compact(e.Paths)
		sortEvidence(e.Evidence)
	}
	slices.SortFunc(m.Relations, func(a, b Relation) int {
		return strings.Compare(a.From+"\x00"+a.To+"\x00"+a.Kind, b.From+"\x00"+b.To+"\x00"+b.Kind)
	})
	for i := range m.Relations {
		sortEvidence(m.Relations[i].Evidence)
	}
}

func sortEvidence(ev []Evidence) {
	slices.SortFunc(ev, func(a, b Evidence) int {
		return strings.Compare(a.Path+"\x00"+a.Fact+"\x00"+a.Lines+"\x00"+a.Note, b.Path+"\x00"+b.Fact+"\x00"+b.Lines+"\x00"+b.Note)
	})
}

// ElementByID returns the element with the id, or nil.
func (m *Map) ElementByID(id string) *Element {
	for i := range m.Elements {
		if m.Elements[i].ID == id {
			return &m.Elements[i]
		}
	}
	return nil
}

// Children returns the ids of the elements whose parent is id ("" for top level), sorted.
func (m *Map) Children(id string) []string {
	var out []string
	for _, e := range m.Elements {
		if e.Parent == id {
			out = append(out, e.ID)
		}
	}
	slices.Sort(out)
	return out
}

// ---------- ownership ----------

// A path pattern in Element.Paths is one of:
//   - a folder, ending in "/": every file under it ("src/cart/");
//   - a glob with * ? or [ ]: path.Match against the whole path, so * stays within one folder ("deploy/cart-*.yaml",
//     "*" for the files at the top of the repository);
//   - anything else: exactly that file.
//
// A file belongs to the most specific matching pattern: an exact file beats a glob, a glob beats a folder, and
// between two of the same kind the longer pattern wins. So an element can own "src/" while a child owns
// "src/billing/".

type patternKind int

const (
	folderPattern patternKind = iota
	globPattern
	filePattern
)

func classify(p string) patternKind {
	switch {
	case strings.HasSuffix(p, "/"):
		return folderPattern
	case strings.ContainsAny(p, "*?["):
		return globPattern
	}
	return filePattern
}

func matches(pattern, file string) bool {
	switch classify(pattern) {
	case folderPattern:
		return strings.HasPrefix(file, pattern)
	case globPattern:
		ok, _ := path.Match(pattern, file)
		return ok
	}
	return pattern == file
}

// CheckPattern says what is wrong with a path pattern, or "".
func CheckPattern(p string) string {
	switch {
	case p == "" || p == "/" || p == "./" || strings.Contains(p, "**"):
		return "a catch-all pattern; place files by folder, file or a one-level glob"
	case strings.HasPrefix(p, "/") || strings.HasPrefix(p, "./") || strings.Contains(p, "/../") || strings.HasPrefix(p, "../"):
		return "must be relative to the repository root, without ./ or .."
	case strings.ContainsAny(p, "\\"):
		return "use forward slashes"
	}
	if classify(p) == globPattern {
		if _, err := path.Match(p, ""); err != nil {
			return "bad glob: " + err.Error()
		}
	}
	return ""
}

// Owner is the element a file belongs to and the pattern that placed it.
type Owner struct {
	Element string
	Pattern string
}

// Owners places every file on its most specific owning element. Files nothing matches are left out. When two
// elements claim a file with equally specific patterns, it lands in ties.
func Owners(m *Map, files []string) (owners map[string]Owner, ties map[string][]string) {
	owners, ties = map[string]Owner{}, map[string][]string{}
	type cand struct {
		el, pat string
		kind    patternKind
	}
	var cands []cand
	for _, e := range m.Elements {
		for _, p := range e.Paths {
			cands = append(cands, cand{e.ID, p, classify(p)})
		}
	}
	for _, f := range files {
		var best *cand
		var tied []string
		for i := range cands {
			c := &cands[i]
			if !matches(c.pat, f) {
				continue
			}
			switch {
			case best == nil || c.kind > best.kind || c.kind == best.kind && len(c.pat) > len(best.pat):
				best, tied = c, nil
			case c.kind == best.kind && len(c.pat) == len(best.pat) && c.el != best.el:
				tied = append(tied, c.el)
			}
		}
		if best == nil {
			continue
		}
		owners[f] = Owner{best.el, best.pat}
		if len(tied) > 0 {
			ties[f] = append([]string{best.el}, tied...)
			slices.Sort(ties[f])
		}
	}
	return owners, ties
}

func readJSON(file string, v any) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(file), err)
	}
	return nil
}
