package rex

import (
	"encoding/json"
	"testing"
)

// Over the socket, a session's view without a list of windows is no answer,
// as on the CLI: zero windows would look like every tab had closed.
func TestWindowsNeedsAList(t *testing.T) {
	s := newStandIn(t)
	for _, view := range []string{`null`, `{}`, `{"revision":3,"tabs":[]}`} {
		s.set("session.view", func(json.RawMessage) (any, bool) { return json.RawMessage(view), true })
		r := &Rex{sock: &socket{}}
		if w, ok := r.Windows("s1"); ok {
			t.Errorf("view %s: Windows = %v, ok; want not ok", view, w)
		}
		r.conn().Close()
	}
	s.set("session.view", func(json.RawMessage) (any, bool) {
		return json.RawMessage(`{"revision":3,"windows":[{"window_id":"w1"}]}`), true
	})
	r := &Rex{sock: &socket{}}
	defer r.conn().Close()
	if w, ok := r.Windows("s1"); !ok || len(w) != 1 || w[0].ID != "w1" {
		t.Errorf("Windows = %v, %v; want w1", w, ok)
	}
	s.set("session.view", func(json.RawMessage) (any, bool) { return json.RawMessage(`{"windows":[]}`), true })
	if w, ok := r.Windows("s1"); !ok || len(w) != 0 {
		t.Errorf("an empty list: Windows = %v, %v; want none, ok", w, ok)
	}
}
