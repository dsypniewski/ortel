package semver

import "testing"

func TestParse(t *testing.T) {
	for in, want := range map[string]string{
		"1.2.3": "1.2.3", "v1.2.3": "1.2.3", "0.1.0-dev": "0.1.0-dev", "1.2": "1.2.0", "1": "1.0.0", "1.2.3+build": "1.2.3",
	} {
		v, err := Parse(in)
		if err != nil || v.String() != want {
			t.Errorf("Parse(%q) = %v, %v; want %s", in, v, err, want)
		}
	}
	for _, bad := range []string{"", "x", "1.2.3.4", "1.-2", "a.b.c"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("Parse(%q) should fail", bad)
		}
	}
}

func TestRange(t *testing.T) {
	cases := []struct {
		rng string
		in  []string
		out []string
	}{
		{"^0.1", []string{"0.1.0", "0.1.9", "0.1.0-dev"}, []string{"0.0.9", "0.2.0", "1.0.0"}},
		{"^0.1.2", []string{"0.1.2", "0.1.7"}, []string{"0.1.1", "0.2.0"}},
		{"^0.0.3", []string{"0.0.3"}, []string{"0.0.4", "0.0.2"}},
		{"^1.2", []string{"1.2.0", "1.9.9"}, []string{"1.1.9", "2.0.0"}},
		{"^1", []string{"1.0.0", "1.5.0"}, []string{"2.0.0", "0.9.0"}},
		{"~1.2", []string{"1.2.0", "1.2.9"}, []string{"1.3.0", "1.1.0"}},
		{"~1.2.3", []string{"1.2.3", "1.2.4"}, []string{"1.2.2", "1.3.0"}},
		{"1.2.3", []string{"1.2.3", "1.2.3-rc1"}, []string{"1.2.4", "1.2.2"}},
		{"1.2", []string{"1.2.0", "1.2.5"}, []string{"1.3.0"}},
		{">=0.3.0", []string{"0.3.0", "5.0.0"}, []string{"0.2.9"}},
		{"*", []string{"0.0.1", "9.9.9"}, nil},
	}
	for _, c := range cases {
		r, err := ParseRange(c.rng)
		if err != nil {
			t.Fatalf("ParseRange(%q): %v", c.rng, err)
		}
		for _, s := range c.in {
			if v, _ := Parse(s); !r.Contains(v) {
				t.Errorf("%s should contain %s", c.rng, s)
			}
		}
		for _, s := range c.out {
			if v, _ := Parse(s); r.Contains(v) {
				t.Errorf("%s should not contain %s", c.rng, s)
			}
		}
	}
	for _, bad := range []string{"^", "~x", ">=", "^1.2.3.4"} {
		if _, err := ParseRange(bad); err == nil {
			t.Errorf("ParseRange(%q) should fail", bad)
		}
	}
}

func TestCaretOf(t *testing.T) {
	for in, want := range map[string]string{"0.1.0-dev": "^0.1", "0.4.2": "^0.4", "1.3.0": "^1.3"} {
		v, _ := Parse(in)
		if got := CaretOf(v); got != want {
			t.Errorf("CaretOf(%s) = %s; want %s", in, got, want)
		}
	}
}
