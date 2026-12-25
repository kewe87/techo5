package speaker

import (
	"slices"
	"testing"
)

// quietened is a producer that is told who asks, and records each time it is.
type quietened struct {
	producer
	told []Asking
}

func (q *quietened) Quiet(db int, why Asking) {
	q.Duck(db)
	q.mu.Lock()
	defer q.mu.Unlock()
	q.told = append(q.told, why)
}

// counting is a producer that is only ducked, and records how often.
type counting struct {
	producer
	ducked int
}

func (c *counting) Duck(db int) {
	c.producer.Duck(db)
	c.ducked++
}

// A turn that starts while a near miss has the music down changes no level, and is still news to a
// producer that stops for a turn. One that only ducks is not told the same level again.
func TestAQuietenerHearsOfANewAskerAtTheSameLevel(t *testing.T) {
	a := &Arbiter{}
	q, plain := &quietened{}, &counting{}
	a.Took(plain)
	a.Took(q)
	q.told, plain.ducked = nil, 0

	a.Duck("near miss", true)
	a.Duck("turn", true)
	a.Duck("near miss", false) // the near miss runs out under the turn: nothing changes
	a.Duck("turn", false)

	want := []Asking{{OnlyNearMiss: true}, {Turn: true}, {}}
	if !slices.Equal(q.told, want) {
		t.Errorf("told %+v, want %+v", q.told, want)
	}
	if plain.ducked != 2 {
		t.Errorf("the plain producer was ducked %d times, want once down and once up", plain.ducked)
	}
}

// A producer taking the speaker in the middle of a turn is told of the turn, and that it is new to it.
func TestAQuietenerJoiningIsToldSo(t *testing.T) {
	a := &Arbiter{}
	a.Duck("turn", true)
	q := &quietened{}
	a.Took(q)

	if want := []Asking{{Turn: true, Joining: true}}; !slices.Equal(q.told, want) {
		t.Errorf("told %+v, want %+v", q.told, want)
	}
	if !q.quiet() {
		t.Error("it came in at full level")
	}
}
