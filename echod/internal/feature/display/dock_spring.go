//go:build !dot && !spot

package display

import "math"

// The springs of the Jarvis dock (dock.go): a critically damped spring has a closed form, so a state
// of it is only (x, v) at a moment, and a new target at any moment carries on from that x and v: the
// path has no corner where the answer changes its mind. The GPU gets the closed form's numbers and
// works the spring out for itself between requests.

const (
	// dockOmega is the spring of the ring's way into the corner (k) and of its fading (f): 98 % of the
	// way in 416 ms.
	dockOmega = 14.0
	// dockOmegaPage is the spring of the page's dip when one page gives way to the next (pv): quicker,
	// under 3 % in 250 ms.
	dockOmegaPage = 22.0
	// dockSnap is how close a spring comes to its target before it is there: the exponential tail would
	// otherwise keep it moving for a second more, a pixel or two at a time.
	dockSnap = 0.002
)

// dockSpring is a critically damped spring at the moment its machine last stepped: x at v, on its way
// to target.
type dockSpring struct {
	x, v, target, omega float64
}

// at is the spring dt seconds on, with the target it has: x(t) = target + (a + b t) e^(-w t), where a is
// how far it is from the target and b = v + w a.
func (s dockSpring) at(dt float64) (x, v float64) {
	a := s.x - s.target
	b := s.v + s.omega*a
	e := math.Exp(-s.omega * dt)
	return s.target + (a+b*dt)*e, (b - s.omega*(a+b*dt)) * e
}

// advance moves the spring dt seconds on, and puts it on its target once it is within dockSnap of it.
func (s *dockSpring) advance(dt float64) {
	s.x, s.v = s.at(dt)
	if math.Abs(s.x-s.target) < dockSnap {
		s.x, s.v = s.target, 0
	}
}

// retarget changes where the spring goes. Where it is, and how fast, stay as they are.
func (s *dockSpring) retarget(target float64) { s.target = target }

// jump puts the spring at x, at rest, for the moments when something is to be there at once (a ring that
// has to be lit the moment the microphones are open).
func (s *dockSpring) jump(x float64) { s.x, s.v = x, 0 }

// settled is whether the spring is at its target and still.
func (s dockSpring) settled() bool { return s.x == s.target && s.v == 0 }

// params is the spring as the GPU has it.
func (s dockSpring) params() dockSpringParams {
	a := s.x - s.target
	return dockSpringParams{Target: s.target, A: a, B: s.v + s.omega*a, Omega: s.omega, X0: s.x, V0: s.v}
}

// dockSpringParams are a spring's numbers for a request: from the moment of the request, x(t) = Target +
// (A + B t) e^(-Omega t), with X0 and V0 where it starts, and at rest at Target once it has settled.
type dockSpringParams struct {
	Target, A, B, Omega float64
	X0, V0              float64
}

// At is the spring t seconds into the request.
func (p dockSpringParams) At(t float64) (x, v float64) {
	e := math.Exp(-p.Omega * t)
	return p.Target + (p.A+p.B*t)*e, (p.B - p.Omega*(p.A+p.B*t)) * e
}

// dockSmooth is the smoothstep between e0 and e1.
func dockSmooth(e0, e1, x float64) float64 {
	t := min(max((x-e0)/(e1-e0), 0), 1)
	return t * t * (3 - 2*t)
}

// dockReveal is how much of the page shows: it comes in with the dock, from k = 0.30 to 0.90, and is
// held back by pv when one page gives way to another.
func dockReveal(k, pv float64) float64 { return dockSmooth(0.30, 0.90, k) * min(max(pv, 0), 1) }
