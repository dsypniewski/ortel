package model

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/dsypniewski/ortel/internal/facts"
)

// Issue is one problem found by Check.
type Issue struct {
	Where   string // element id, "relations[3]", or "" for the whole map
	Msg     string
	Warning bool
}

func (i Issue) String() string {
	lvl := "error"
	if i.Warning {
		lvl = "warning"
	}
	if i.Where == "" {
		return lvl + ": " + i.Msg
	}
	return lvl + ": " + i.Where + ": " + i.Msg
}

type checker struct{ issues []Issue }

func (c *checker) errorf(where, f string, a ...any) {
	c.issues = append(c.issues, Issue{Where: where, Msg: fmt.Sprintf(f, a...)})
}
func (c *checker) warnf(where, f string, a ...any) {
	c.issues = append(c.issues, Issue{Where: where, Msg: fmt.Sprintf(f, a...), Warning: true})
}

// Errors counts the issues that aren't warnings.
func Errors(issues []Issue) int {
	n := 0
	for _, i := range issues {
		if !i.Warning {
			n++
		}
	}
	return n
}

// maxListed caps how many examples an issue lists.
const maxListed = 12

var linesRe = regexp.MustCompile(`^[1-9][0-9]*(-[1-9][0-9]*)?$`)

// Check applies the rules every map must follow (design section 9) to a proposal. reg is the registry before the
// proposal (empty for a first map). snap, when not nil, is the facts snapshot of the map's commit: with it, Check
// also verifies that cited files and facts exist and that every file is placed. exclude lists the project's
// excluded path patterns; those files need no owner.
func Check(p *Proposal, reg *Registry, snap *facts.Snapshot, exclude []string) []Issue {
	c := &checker{}
	m := &p.Map
	if m.Format != FormatVersion {
		c.errorf("", "format is %d; this ortel writes format %d", m.Format, FormatVersion)
	}
	if len(m.Repos) != 1 {
		c.errorf("", "a map covers exactly one repository until Phase D; this one lists %d", len(m.Repos))
	}
	if snap != nil && len(m.Repos) == 1 {
		if r := m.Repos[0]; r.ID != snap.Repo || r.Commit != snap.Commit {
			c.errorf("", "the map describes %s at %s, but the facts are for %s at %s", r.ID, short(r.Commit), snap.Repo, short(snap.Commit))
		}
	}
	if m.Analysis.Job == "" || m.Analysis.Brief == "" {
		c.errorf("", "analysis.job and analysis.brief are required (copy them from the job)")
	}

	c.checkElements(m)
	c.checkRelations(m)
	c.checkRegistry(p, reg)
	if snap != nil {
		c.checkAgainstFacts(m, snap, exclude)
	}
	return c.issues
}

func (c *checker) checkElements(m *Map) {
	byID := map[string]*Element{}
	for i := range m.Elements {
		e := &m.Elements[i]
		if !IDPattern.MatchString(e.ID) {
			c.errorf(e.ID, "id must be lowercase dot-separated slugs, like shop.cart-service")
		}
		if byID[e.ID] != nil {
			c.errorf(e.ID, "id is used by two elements")
		}
		byID[e.ID] = e
		if !slices.Contains(Kinds, e.Kind) {
			c.errorf(e.ID, "unknown kind %q (one of: %s)", e.Kind, strings.Join(Kinds, ", "))
		}
		if strings.TrimSpace(e.Name) == "" {
			c.errorf(e.ID, "needs a name")
		}
		if strings.TrimSpace(e.Summary) == "" {
			c.errorf(e.ID, "needs a summary")
		} else if len(e.Summary) > 400 {
			c.errorf(e.ID, "summary is %d characters; keep it under 400 and put the rest in details", len(e.Summary))
		}
		if e.Kind != System && len(e.Evidence) == 0 {
			c.errorf(e.ID, "needs evidence: the files (and facts) that show this %s exists", e.Kind)
		}
		seen := map[string]bool{}
		for _, p := range e.Paths {
			if msg := CheckPattern(p); msg != "" {
				c.errorf(e.ID, "path %q: %s", p, msg)
			}
			if seen[p] {
				c.errorf(e.ID, "path %q is listed twice", p)
			}
			seen[p] = true
		}
		if (e.Kind == External || e.Kind == Actor) && len(e.Paths) > 0 {
			c.errorf(e.ID, "an %s is outside the system and can't own files; cite it in evidence instead", e.Kind)
		}
		c.checkEvidenceShape(e.ID, e.Evidence)
	}
	// parents: they exist, their kind fits, and there are no cycles
	for _, e := range m.Elements {
		allowed := parentKinds[e.Kind]
		if e.Parent == "" {
			if len(allowed) > 0 {
				c.errorf(e.ID, "a %s needs a parent (one of: %s)", e.Kind, strings.Join(allowed, ", "))
			}
			continue
		}
		par := byID[e.Parent]
		switch {
		case par == nil:
			c.errorf(e.ID, "parent %q doesn't exist", e.Parent)
		case len(allowed) == 0:
			c.errorf(e.ID, "a %s sits at the top level; remove its parent", e.Kind)
		case !slices.Contains(allowed, par.Kind):
			c.errorf(e.ID, "a %s can't sit inside a %s (allowed: %s)", e.Kind, par.Kind, strings.Join(allowed, ", "))
		}
		visited := map[string]bool{e.ID: true}
		for p := byID[e.Parent]; p != nil; p = byID[p.Parent] {
			if visited[p.ID] {
				c.errorf(e.ID, "parents form a loop")
				break
			}
			visited[p.ID] = true
		}
	}
	if !slices.ContainsFunc(m.Elements, func(e Element) bool { return e.Kind == System }) {
		c.errorf("", "a map needs a system element at the top")
	}
}

func (c *checker) checkRelations(m *Map) {
	ids := map[string]bool{}
	for _, e := range m.Elements {
		ids[e.ID] = true
	}
	seen := map[string]bool{}
	for i, r := range m.Relations {
		where := fmt.Sprintf("relations[%d] %s -%s-> %s", i, r.From, r.Kind, r.To)
		if !ids[r.From] {
			c.errorf(where, "from %q isn't an element", r.From)
		}
		if !ids[r.To] {
			c.errorf(where, "to %q isn't an element", r.To)
		}
		if r.From == r.To {
			c.errorf(where, "an element can't relate to itself")
		}
		if !slices.Contains(RelationKinds, r.Kind) {
			c.errorf(where, "unknown kind %q (one of: %s)", r.Kind, strings.Join(RelationKinds, ", "))
		}
		key := r.From + " " + r.Kind + " " + r.To
		if seen[key] {
			c.errorf(where, "listed twice; merge the evidence into one relation")
		}
		seen[key] = true
		if len(r.Evidence) == 0 && !r.Inferred {
			c.errorf(where, "needs evidence, or \"inferred\": true when no file shows it directly")
		}
		c.checkEvidenceShape(where, r.Evidence)
	}
}

func (c *checker) checkEvidenceShape(where string, ev []Evidence) {
	for _, e := range ev {
		if e.Path == "" {
			c.errorf(where, "evidence needs a path")
		}
		if e.Lines != "" && !linesRe.MatchString(e.Lines) {
			c.errorf(where, "evidence %s: lines %q should look like 12 or 12-40", e.Path, e.Lines)
		}
		if e.Fact != "" && !strings.Contains(e.Fact, ":") {
			c.errorf(where, "evidence %s: fact %q should look like kind:value, such as grpc-calls:CartService", e.Path, e.Fact)
		}
	}
}

// checkRegistry enforces permanent ids: an id that was ever used keeps its kind, a retired id never comes back,
// and an id disappears from the map only by being retired.
func (c *checker) checkRegistry(p *Proposal, reg *Registry) {
	inMap := map[string]string{}
	for _, e := range p.Elements {
		inMap[e.ID] = e.Kind
	}
	known := map[string]Entry{}
	for _, en := range reg.Elements {
		known[en.ID] = en
	}
	retiring := map[string]bool{}
	for _, r := range p.Retire {
		en, ok := known[r.ID]
		switch {
		case !ok:
			c.errorf(r.ID, "retire: no such id in the previous map")
		case en.Retired != nil:
			c.errorf(r.ID, "retire: already retired")
		case inMap[r.ID] != "":
			c.errorf(r.ID, "retire: still in the map; remove it or don't retire it")
		case strings.TrimSpace(r.Reason) == "":
			c.errorf(r.ID, "retire: say why")
		}
		retiring[r.ID] = true
	}
	for id, kind := range inMap {
		en, ok := known[id]
		if !ok {
			continue
		}
		if en.Retired != nil {
			c.errorf(id, "this id was retired (%s) and can't be used again; pick a new id", en.Retired.Reason)
		} else if en.Kind != kind {
			c.errorf(id, "was a %s and can't become a %s; retire it and add a new id", en.Kind, kind)
		}
	}
	var dropped []string
	for _, en := range reg.Elements {
		if en.Retired == nil && inMap[en.ID] == "" && !retiring[en.ID] {
			dropped = append(dropped, en.ID)
		}
	}
	if len(dropped) > 0 {
		slices.Sort(dropped)
		c.errorf("", "ids from the previous map are missing: %s. Ids are permanent: keep them (renaming is fine) or list them under \"retire\" with a reason", list(dropped))
	}
}

func (c *checker) checkAgainstFacts(m *Map, snap *facts.Snapshot, exclude []string) {
	files := map[string]*facts.File{}
	var paths []string
	for i := range snap.Files {
		files[snap.Files[i].Path] = &snap.Files[i]
		paths = append(paths, snap.Files[i].Path)
	}
	checkEv := func(where string, ev []Evidence) {
		for _, e := range ev {
			f := files[e.Path]
			if f == nil {
				c.errorf(where, "evidence %s: no such file at %s", e.Path, short(snap.Commit))
				continue
			}
			if e.Fact != "" && !hasFact(f, e.Fact) {
				c.errorf(where, "evidence %s: the facts for this file don't include %q (see `ortel facts`; cite the file without a fact if it only shows it in code)", e.Path, e.Fact)
			}
		}
	}
	for _, e := range m.Elements {
		checkEv(e.ID, e.Evidence)
		for _, p := range e.Paths {
			if CheckPattern(p) == "" && !slices.ContainsFunc(paths, func(f string) bool { return matches(p, f) }) {
				c.errorf(e.ID, "path %q matches no file at %s", p, short(snap.Commit))
			}
		}
	}
	for i, r := range m.Relations {
		where := fmt.Sprintf("relations[%d] %s -%s-> %s", i, r.From, r.Kind, r.To)
		checkEv(where, r.Evidence)
		if r.Kind == "deploys" || r.Kind == "runs_on" {
			continue
		}
		for _, e := range r.Evidence {
			if f := files[e.Path]; f != nil && e.Lines == "" && hasCode(f.Facts) && !placed(f.Facts, e.Fact) {
				c.warnf(where, "evidence %s: say where in the code it happens, with lines (or a fact that has a line, such as grpc-calls, env-read, an import, or a declaration such as tf-resource or workflow-job), so the arrow can start at the code that does it", e.Path)
			}
		}
	}

	owners, ties := Owners(m, paths)
	var unplaced, tied []string
	for _, f := range paths {
		if _, ok := owners[f]; !ok && !facts.Excluded(f, exclude) {
			unplaced = append(unplaced, f)
		}
		if t, ok := ties[f]; ok {
			tied = append(tied, f+" ("+strings.Join(t, ", ")+")")
		}
	}
	if len(unplaced) > 0 {
		c.errorf("", "%d of %d files have no owner; every file belongs to an element: %s", len(unplaced), len(paths), list(foldersOf(unplaced)))
	}
	if len(tied) > 0 {
		c.errorf("", "%d files are claimed by two elements with equally specific patterns: %s", len(tied), list(tied))
	}

	// Units that run should sit in a container (or a component inside one), not loose in the system.
	kindOf := map[string]string{}
	for _, e := range m.Elements {
		kindOf[e.ID] = e.Kind
	}
	for _, u := range snap.Units {
		if u.Test || !runnable(u) {
			continue
		}
		ev := u.Evidence[0]
		o, ok := owners[ev]
		if !ok {
			continue // reported as unplaced
		}
		if k := kindOf[o.Element]; k != Container && k != Component {
			c.warnf(o.Element, "owns %s, a %s that runs on its own; it would usually be a container", u.Path, u.Kind)
		}
	}
	// Elements with no files, no children and nothing pointing at them say nothing; flag them (design 5.3).
	hasChild := map[string]bool{}
	for _, e := range m.Elements {
		hasChild[e.Parent] = true
	}
	owns := map[string]bool{}
	for _, o := range owners {
		owns[o.Element] = true
	}
	related := map[string]bool{}
	for _, r := range m.Relations {
		related[r.From], related[r.To] = true, true
	}
	for _, e := range m.Elements {
		switch e.Kind {
		case System, External, Actor, Interface:
			continue
		}
		if !owns[e.ID] && !hasChild[e.ID] && !related[e.ID] {
			c.warnf(e.ID, "owns no files, has no children and no relations")
		}
	}
	// A datastore nothing uses, or an interface nothing exposes or implements, is usually a missing relation.
	inbound := map[string]map[string]bool{}
	for _, r := range m.Relations {
		if inbound[r.To] == nil {
			inbound[r.To] = map[string]bool{}
		}
		inbound[r.To][r.Kind] = true
	}
	for _, e := range m.Elements {
		in := inbound[e.ID]
		switch {
		case e.Kind == Datastore && !in["reads"] && !in["writes"] && !in["calls"]:
			c.warnf(e.ID, "a datastore nothing reads, writes or calls; add the relation from what uses it")
		case e.Kind == Interface && !in["exposes"] && !in["implements"] && !hasChild[e.ID]:
			c.warnf(e.ID, "an interface nothing exposes or implements; add the relation from what serves it")
		}
	}
}

func runnable(u facts.Unit) bool {
	switch u.Kind {
	case "go-binary", "python-app", "dotnet-project", "gradle-project", "maven-project", "node-package":
		return true
	}
	return false
}

// hasCode reports whether a file declares program code (functions, types, code that runs when it loads), as
// opposed to the blocks of API definitions and infrastructure files.
func hasCode(fa *facts.Facts) bool {
	return slices.ContainsFunc(facts.Decls(fa), func(d facts.Decl) bool {
		switch d.Kind {
		case "type", "class", "interface", "func", "method", "module":
			return true
		}
		return false
	})
}

// placed reports whether a cited fact says where in a code file it happens: a ref the facts give lines for, a
// declaration it names (a Terraform resource, a CI job, a gRPC service), or an import (the indexes record which
// declarations use each library).
func placed(fa *facts.Facts, fact string) bool {
	kind, val, ok := strings.Cut(fact, ":")
	if !ok {
		return false
	}
	if kind == "import" || len(fa.RefLines(kind, val)) > 0 {
		return true
	}
	return slices.ContainsFunc(facts.Decls(fa), func(d facts.Decl) bool { return d.Kind == kind && d.Name == val && d.Line > 0 })
}

// hasFact reports whether a file's facts include a fact written as kind:value.
func hasFact(f *facts.File, fact string) bool {
	if f.Facts == nil {
		return false
	}
	kind, val, _ := strings.Cut(fact, ":")
	fa := f.Facts
	switch kind {
	case "import":
		return slices.Contains(fa.Imports, val)
	case "dep":
		return slices.ContainsFunc(fa.Deps, func(d facts.Dep) bool { return d.Name == val })
	case "package":
		return fa.Package == val
	case "name":
		return fa.Name == val
	case "main":
		return fa.Main
	}
	if slices.ContainsFunc(fa.Refs, func(r facts.Ref) bool { return r.Kind == kind && r.Value == val }) {
		return true
	}
	return slices.ContainsFunc(fa.Symbols, func(s facts.Symbol) bool { return s.Kind == kind && s.Name == val })
}

// foldersOf shortens a list of files to their folders with counts, so an issue stays readable.
func foldersOf(files []string) []string {
	count := map[string]int{}
	var order []string
	for _, f := range files {
		d := f
		if i := strings.LastIndex(f, "/"); i >= 0 {
			d = f[:i+1]
		} else {
			d = "(top) " + f
		}
		if count[d] == 0 {
			order = append(order, d)
		}
		count[d]++
	}
	out := make([]string, len(order))
	for i, d := range order {
		if count[d] == 1 && !strings.HasSuffix(d, "/") {
			out[i] = d
		} else {
			out[i] = fmt.Sprintf("%s (%d)", d, count[d])
		}
	}
	return out
}

func list(items []string) string {
	if len(items) > maxListed {
		return strings.Join(items[:maxListed], ", ") + fmt.Sprintf(" and %d more", len(items)-maxListed)
	}
	return strings.Join(items, ", ")
}

func short(sha string) string {
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

// Apply turns a checked proposal into the new map and registry: new ids are registered as of the map's commit, and
// retired ids are marked. Call it only when Check found no errors.
func Apply(p *Proposal, reg *Registry) (*Map, *Registry) {
	commit := ""
	if len(p.Repos) > 0 {
		commit = p.Repos[0].Commit
	}
	out := &Registry{Format: FormatVersion}
	known := map[string]bool{}
	for _, en := range reg.Elements {
		known[en.ID] = true
		for _, r := range p.Retire {
			if r.ID == en.ID {
				en.Retired = &Retired{Commit: commit, Reason: r.Reason}
			}
		}
		out.Elements = append(out.Elements, en)
	}
	for _, e := range p.Elements {
		if !known[e.ID] {
			out.Elements = append(out.Elements, Entry{ID: e.ID, Kind: e.Kind, Since: commit})
		}
	}
	m := p.Map
	m.Normalize()
	slices.SortFunc(out.Elements, func(a, b Entry) int { return strings.Compare(a.ID, b.ID) })
	return &m, out
}
