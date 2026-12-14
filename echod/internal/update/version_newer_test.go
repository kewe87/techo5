package update

import "testing"

// Only something newer is offered: an older release would be refused by Install, and a version that
// cannot be ranked is left to whoever presses Install.
func TestNewer(t *testing.T) {
	for _, c := range []struct {
		offered, running string
		want             bool
	}{
		{"v0.9.10", "v0.9.9", true},
		{"v0.9.9", "v0.9.10", false},
		{"v0.9.9", "v0.9.9", false},
		{"v1.0.0-rc.1", "v0.9.10", true},
		{"v0.9.10", "v1.0.0-rc.1", false},
		{"v0.9.9", "family-test", true},
		// A fork's releases, named for the release they are built on and a count of their own.
		{"v1.6.73.1_kw87", "v1.6.73_kw87", true},
		{"v1.6.73.2_kw87", "v1.6.73.1_kw87", true},
		{"v1.6.73.10_kw87", "v1.6.73.9_kw87", true},
		{"v1.6.74_kw87", "v1.6.73.9_kw87", true},
		{"v1.6.74", "v1.6.73.1_kw87", true},
		{"v1.6.73.1_kw87", "v1.6.75_kw87", false}, // the device's state before the scheme: not offered
		// The first release on the 1.6.75 base is past the fork's old name for it.
		{"v1.6.75.1_kw87", "v1.6.75_kw87", true},
		{"v1.6.76", "v1.6.75.1_kw87", true},
		{"v1.6.75.1_kw87", "v1.6.75", true},
		{"v1.6.73.1_kw87", "v1.6.73.1_kw87", false},
		{"v1.6.73.1_kw87", "v1.6.73.2_kw87", false},
		{"v1.6.73.1_kw87", "v1.6.73", true},
		{"v1.6.73", "v1.6.73.1_kw87", false},
	} {
		if got := Newer(c.offered, c.running); got != c.want {
			t.Errorf("Newer(%s, %s) = %v", c.offered, c.running, got)
		}
	}
}

// A fork's four-number versions are ranked as numbers, a fourth after the third, and what is installed
// over what is running is refused only when it ranks lower.
func TestFourNumberVersionsRank(t *testing.T) {
	for _, tc := range []struct {
		a, b string
		want int
	}{
		{"v1.6.73.1_kw87", "v1.6.73_kw87", 1},
		{"v1.6.73.1", "v1.6.73.0", 1},
		{"v1.6.73.0", "v1.6.73", 0},
		{"v1.6.73.10", "v1.6.73.9", 1},
		{"v1.6.74", "v1.6.73.9", 1},
		{"v1.6.73.1_kw87", "v1.6.75_kw87", -1},
		{"v1.6.73.1_kw87", "v1.6.73.1_kw99", 0},
		{"v1.6.73.1-rc.1", "v1.6.73.1", -1},
	} {
		got, ok := compareVersions(tc.a, tc.b)
		if !ok || got != tc.want {
			t.Errorf("%q against %q: %d, %v, want %d", tc.a, tc.b, got, ok, tc.want)
		}
	}
	if err := notOlder("v1.6.73.1_kw87", "v1.6.75_kw87"); err == nil {
		t.Error("v1.6.73.1_kw87 was allowed over v1.6.75_kw87")
	}
	for _, c := range [][2]string{{"v1.6.73.1_kw87", "v1.6.73_kw87"}, {"v1.6.73.2_kw87", "v1.6.73.1_kw87"}, {"v1.6.73.1_kw87", "v1.6.73.1_kw87"}} {
		if err := notOlder(c[0], c[1]); err != nil {
			t.Errorf("notOlder(%s, %s): %v", c[0], c[1], err)
		}
	}
	for _, v := range []string{"v1.6.73", "v1.6.73_kw87", "v1.6.73.1_kw87", "1.6.73.1"} {
		if err := ValidVersion(v); err != nil {
			t.Errorf("ValidVersion(%q): %v", v, err)
		}
	}
	for _, v := range []string{"v1.6.73.1.1_kw87", "v1.6", "v1.6.73.x"} {
		if err := ValidVersion(v); err == nil {
			t.Errorf("ValidVersion(%q) passed", v)
		}
	}
}
