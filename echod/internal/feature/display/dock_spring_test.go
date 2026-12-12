//go:build !dot && !spot

package display

import (
	"math"
	"testing"
)

// integrate works the spring out the long way: a small step at a time, the force on it each time, from
// x and v to t seconds on. Fourth order, so the step may be small and the answer is the spring's.
func integrate(x, v, target, omega, t float64) (float64, float64) {
	acc := func(x, v float64) float64 { return -omega*omega*(x-target) - 2*omega*v }
	const h = 1e-4
	for n := int(math.Round(t / h)); n > 0; n-- {
		k1x, k1v := v, acc(x, v)
		k2x, k2v := v+h/2*k1v, acc(x+h/2*k1x, v+h/2*k1v)
		k3x, k3v := v+h/2*k2v, acc(x+h/2*k2x, v+h/2*k2v)
		k4x, k4v := v+h*k3v, acc(x+h*k3x, v+h*k3v)
		x += h / 6 * (k1x + 2*k2x + 2*k3x + k4x)
		v += h / 6 * (k1v + 2*k2v + 2*k3v + k4v)
	}
	return x, v
}

// The closed form is the spring: it agrees with the force integrated step by step, from rest and from
// speed, either way, and for both springs the machine has.
func TestTheClosedFormIsTheSpring(t *testing.T) {
	for _, omega := range []float64{dockOmega, dockOmegaPage} {
		for _, c := range []struct{ x, v, target float64 }{
			{0, 0, 1}, {1, 0, 0}, {0.4, 5, 1}, {0.4, 5, 0}, {0.9, -3, 1}, {0.2, 0.1, 0.8},
		} {
			s := dockSpring{x: c.x, v: c.v, target: c.target, omega: omega}
			for _, at := range []float64{0.01, 0.07, 0.2, 0.416, 0.8} {
				x, v := s.at(at)
				wx, wv := integrate(c.x, c.v, c.target, omega, at)
				if math.Abs(x-wx) > 1e-7 || math.Abs(v-wv) > 1e-6 {
					t.Errorf("w=%v %+v at %v s: closed form %.9f, %.9f; stepped %.9f, %.9f", omega, c, at, x, v, wx, wv)
				}
			}
		}
	}
}

// The numbers the GPU is given are the same spring: x(t) = Target + (A + B t) e^(-w t).
func TestTheGPUsNumbersAreTheSpring(t *testing.T) {
	s := dockSpring{x: 0.3, v: 4, target: 1, omega: dockOmega}
	p := s.params()
	if p.X0 != 0.3 || p.V0 != 4 || p.Target != 1 || p.Omega != dockOmega {
		t.Fatalf("params %+v do not say where the spring is", p)
	}
	for _, at := range []float64{0, 0.05, 0.3, 1} {
		x, v := s.at(at)
		px, pv := p.At(at)
		if math.Abs(x-px) > 1e-12 || math.Abs(v-pv) > 1e-12 {
			t.Errorf("at %v s: spring %v, %v; GPU %v, %v", at, x, v, px, pv)
		}
	}
}

// A3: from rest to the corner, 98 % of the way is done at 416 ms, and the formula for it is
// 1-(1+wt)e^-wt.
func TestTheDockIs98PercentInWithin10msOf416(t *testing.T) {
	s := dockSpring{target: 1, omega: dockOmega}
	var at float64
	for at = 0; ; at += 0.0001 {
		if x, _ := s.at(at); x >= 0.98 {
			break
		}
	}
	if ms := at * 1000; math.Abs(ms-416) > 10 {
		t.Errorf("98 %% of the way at %.1f ms, want 416 +- 10", ms)
	}
	x, _ := s.at(0.416)
	if want := 1 - (1+dockOmega*0.416)*math.Exp(-dockOmega*0.416); math.Abs(x-want) > 1e-12 {
		t.Errorf("k(416 ms) = %v, the formula says %v", x, want)
	}
	if x, _ := integrate(0, 0, 1, dockOmega, 0.416); math.Abs(x-0.98) > 0.001 {
		t.Errorf("stepped through, k(416 ms) = %v, want 0.98", x)
	}
}

// A spring that has come within dockSnap of its target is on it, and still; one that is not is not.
func TestASpringSnapsOnItsTarget(t *testing.T) {
	s := dockSpring{target: 1, omega: dockOmega}
	s.advance(0.5) // 1 - (1+7) e^-7 = 0.9927
	if s.x == 1 {
		t.Fatalf("snapped at %v", s.x)
	}
	s.advance(0.15) // 0.65 s: 1 - (1+9.1) e^-9.1 = 0.9989, close enough
	if s.x != 1 || s.v != 0 || !s.settled() {
		t.Errorf("after 0.65 s: x %v, v %v, want it on the target and still", s.x, s.v)
	}
	s.retarget(0)
	if s.settled() {
		t.Error("a spring with a new target is not settled")
	}
}

// A5: a new target changes nothing about where the spring is or how fast it goes, at any moment of its
// way.
func TestATargetChangeKeepsWhereAndHowFast(t *testing.T) {
	for _, from := range []float64{0, 0.01, 0.05, 0.07, 0.12, 0.2, 0.3, 0.38} {
		s := dockSpring{target: 1, omega: dockOmega}
		s.advance(from)
		x, v := s.x, s.v
		s.retarget(0)
		p := s.params()
		if math.Abs(p.X0-x) > 1e-9 || math.Abs(p.V0-v) > 1e-9 {
			t.Errorf("%v s in: %v, %v before the change, %v, %v after", from, x, v, p.X0, p.V0)
		}
		// And the path from there is the new spring's, the force worked out step by step.
		wx, wv := integrate(x, v, 0, dockOmega, 0.1)
		gx, gv := s.at(0.1)
		if math.Abs(gx-wx) > 1e-7 || math.Abs(gv-wv) > 1e-6 {
			t.Errorf("%v s in, turned round: %v, %v 100 ms on; stepped %v, %v", from, gx, gv, wx, wv)
		}
	}
}

func TestRevealComesInWithTheDock(t *testing.T) {
	for _, c := range []struct{ k, pv, want float64 }{
		{0, 1, 0}, {0.3, 1, 0}, {0.6, 0, 0}, {1, 1, 1}, {0.9, 1, 1}, {1, 0.5, 0.5},
	} {
		if got := dockReveal(c.k, c.pv); math.Abs(got-c.want) > 1e-12 {
			t.Errorf("reveal(k %v, pv %v) = %v, want %v", c.k, c.pv, got, c.want)
		}
	}
	if r := dockReveal(0.5, 1); r < 0.2 || r > 0.3 {
		t.Errorf("reveal at k = 0.5 is %v, the design has about 25 %%", r)
	}
}
