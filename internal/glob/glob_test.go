package glob

import "testing"

func TestMatch(t *testing.T) {
	cases := []struct {
		pat, name string
		want      bool
	}{
		{"a/b.go", "a/b.go", true},
		{"a/*.go", "a/b.go", true},
		{"a/*.go", "a/c/b.go", false},
		{"a/**", "a", true},
		{"a/**", "a/b/c.go", true},
		{"a/**", "ab/c.go", false},
		{"**/*.gen.go", "x/y/z.gen.go", true},
		{"**/*.gen.go", "z.gen.go", true},
		{"**/*.gen.go", "z.go", false},
		{"a/**/z.go", "a/z.go", true},
		{"a/**/z.go", "a/b/c/z.go", true},
		{"a/**/z.go", "a/b/c/y.go", false},
		{"ex.com/m/internal/ledger/**", "ex.com/m/internal/ledger", true},
		{"ex.com/m/internal/ledger/**", "ex.com/m/internal/ledgerstore", false},
		{"[", "[", false},
	}
	for _, c := range cases {
		if got := Match(c.pat, c.name); got != c.want {
			t.Errorf("Match(%q, %q) = %v, want %v", c.pat, c.name, got, c.want)
		}
	}
}

func TestValidate(t *testing.T) {
	for _, ok := range []string{"a/**", "**/*.go", "a/[bc].go"} {
		if err := Validate(ok); err != nil {
			t.Errorf("Validate(%q) = %v", ok, err)
		}
	}
	for _, bad := range []string{"", "a/**.go", "a/[b", "a/", "a//b", "./a/**", "/a/**", "a/../b", "web/ui/"} {
		if err := Validate(bad); err == nil {
			t.Errorf("Validate(%q) = nil, want error", bad)
		}
	}
}
