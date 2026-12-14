// Package semver parses versions and the small set of version ranges a workspace may pin the tool to:
// "*", "1.2.3", ">=1.2.3", "~1.2" / "~1.2.3", "^1.2" / "^1.2.3" (npm-style caret: the leftmost non-zero part is fixed).
package semver

import (
	"fmt"
	"strconv"
	"strings"
)

// Version is a parsed MAJOR.MINOR.PATCH, with any pre-release suffix kept but ignored when comparing against
// ranges (so a 0.2.0-dev build satisfies ^0.2).
type Version struct {
	Major, Minor, Patch int
	Pre                 string
}

func (v Version) String() string {
	s := fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
	if v.Pre != "" {
		s += "-" + v.Pre
	}
	return s
}

// Parse reads "1.2.3", "1.2.3-dev", "v1.2.3", and the partial forms "1.2" and "1" (missing parts are 0).
func Parse(s string) (Version, error) {
	v, _, err := parse(s)
	return v, err
}

// parse also reports how many numeric parts were written, which ranges need.
func parse(s string) (Version, int, error) {
	in := s
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	var v Version
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		if s[i] == '-' {
			v.Pre = strings.SplitN(s[i+1:], "+", 2)[0]
		}
		s = s[:i]
	}
	parts := strings.Split(s, ".")
	if s == "" || len(parts) > 3 {
		return Version{}, 0, fmt.Errorf("invalid version %q", in)
	}
	nums := []*int{&v.Major, &v.Minor, &v.Patch}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return Version{}, 0, fmt.Errorf("invalid version %q", in)
		}
		*nums[i] = n
	}
	return v, len(parts), nil
}

// Compare orders versions by their numeric parts only (pre-release suffixes are ignored).
func Compare(a, b Version) int {
	for _, d := range [][2]int{{a.Major, b.Major}, {a.Minor, b.Minor}, {a.Patch, b.Patch}} {
		if d[0] != d[1] {
			if d[0] < d[1] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// Range is a parsed version range: min <= v < max (an unbounded side is nil).
type Range struct {
	raw      string
	min, max *Version
	minIncl  bool
}

func (r Range) String() string { return r.raw }

// ParseRange reads one of the supported range forms (see the package comment).
func ParseRange(s string) (Range, error) {
	raw := strings.TrimSpace(s)
	r := Range{raw: raw, minIncl: true}
	switch {
	case raw == "*" || raw == "":
		return r, nil
	case strings.HasPrefix(raw, ">="):
		v, _, err := parse(raw[2:])
		if err != nil {
			return Range{}, fmt.Errorf("invalid range %q: %w", s, err)
		}
		r.min = &v
		return r, nil
	case strings.HasPrefix(raw, "^"):
		v, n, err := parse(raw[1:])
		if err != nil {
			return Range{}, fmt.Errorf("invalid range %q: %w", s, err)
		}
		var max Version
		switch {
		case v.Major > 0 || n == 1:
			max = Version{Major: v.Major + 1}
		case v.Minor > 0 || n == 2:
			max = Version{Minor: v.Minor + 1}
		default:
			max = Version{Patch: v.Patch + 1}
		}
		v.Pre = ""
		r.min, r.max = &v, &max
		return r, nil
	case strings.HasPrefix(raw, "~"):
		v, n, err := parse(raw[1:])
		if err != nil {
			return Range{}, fmt.Errorf("invalid range %q: %w", s, err)
		}
		max := Version{Major: v.Major, Minor: v.Minor + 1}
		if n == 1 {
			max = Version{Major: v.Major + 1}
		}
		v.Pre = ""
		r.min, r.max = &v, &max
		return r, nil
	default:
		v, n, err := parse(raw)
		if err != nil {
			return Range{}, fmt.Errorf("invalid range %q: %w", s, err)
		}
		if n < 3 { // "1.2" means any 1.2.x, like ~1.2
			return ParseRange("~" + raw)
		}
		v.Pre = ""
		max := Version{Major: v.Major, Minor: v.Minor, Patch: v.Patch + 1}
		r.min, r.max = &v, &max
		return r, nil
	}
}

// Contains reports whether v is inside the range.
func (r Range) Contains(v Version) bool {
	if r.min != nil {
		c := Compare(v, *r.min)
		if c < 0 || (c == 0 && !r.minIncl) {
			return false
		}
	}
	if r.max != nil && Compare(v, *r.max) >= 0 {
		return false
	}
	return true
}

// CaretOf returns the range a new workspace pins to for a given tool version: "^MAJOR.MINOR".
func CaretOf(v Version) string {
	if v.Major == 0 {
		return fmt.Sprintf("^0.%d", v.Minor)
	}
	return fmt.Sprintf("^%d.%d", v.Major, v.Minor)
}
