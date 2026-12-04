package rex

import (
	"testing"
	"time"
)

// waitFor is true once cond is, within 2 seconds.
func waitFor(cond func() bool) bool {
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if cond() {
			return true
		}
	}
	return cond()
}

// A server that answers without upgrading is no Rex, and each try's
// connection is closed: retrying never piles them up.
func TestDialClosesWhatDoesntUpgrade(t *testing.T) {
	s := newStandIn(t)
	s.plain = true
	for range 3 {
		if _, answer := Dial(); answer != NotRex {
			t.Fatalf("Dial = %v; want NotRex", answer)
		}
	}
	if !waitFor(func() bool { return s.open() == 0 }) {
		t.Errorf("%d connections left open", s.open())
	}
}
