package locale

import "testing"

func TestDecimal(t *testing.T) {
	for _, c := range [][3]string{{"", "21.5", "21.5"}, {"en", "21.5", "21.5"}, {"ja", "21.5", "21.5"},
		{"de", "21.5", "21,5"}, {"de", "21", "21"}, {"pl", "-0.5", "-0,5"}} {
		if got := Decimal(c[0], c[1]); got != c[2] {
			t.Errorf("Decimal(%q, %q) = %q, not %q", c[0], c[1], got, c[2])
		}
	}
}
