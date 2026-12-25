package sendspin

import (
	"sync"

	"github.com/HuskerMinion/techo5/echod/internal/lib/safe"
)

// company looks up whether this room plays along with others, in the background, and passes the answer
// on. The Sendspin protocol does not say: Music Assistant puts a room on its own in a group too, and no
// message lists a group's members. So of is Home Assistant's view of it (home.Alone), and tell is told of
// a group only where one is established.
type company struct {
	of   func() (alone, ok bool)
	tell func(grouped bool)

	mu          sync.Mutex
	busy, again bool
}

// ask has it looked up, without waiting. Asks made while one is on its way become one more after it, so
// the last answer passed on is never older than the last ask.
func (c *company) ask() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.busy {
		c.again = true
		return
	}
	c.busy = true
	safe.Go("sendspin company", c.run)
}

func (c *company) run() {
	for {
		alone, ok := c.of()
		c.tell(ok && !alone)

		c.mu.Lock()
		if !c.again {
			c.busy = false
			c.mu.Unlock()
			return
		}
		c.again = false
		c.mu.Unlock()
	}
}
