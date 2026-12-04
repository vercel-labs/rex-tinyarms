package rex

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
)

// A Conn is a control connection to the Rex server over its socket: method
// calls, and the server's events if asked for. The protocol is the one the
// server documents at /llms.txt: one WebSocket (subprotocol rex.control.v1)
// carrying a JSON object per message. Dialing never starts a server.
type Conn struct {
	ws   *websocket.Conn
	mu   sync.Mutex
	next int
	wait map[string]chan reply
	done chan struct{} // closed when the connection ends

	// Events delivers the server's events, in order, if Dial was asked for
	// them; it's closed after the last one, once the connection ends.
	Events <-chan Event
	events chan Event // the reader's side, nil if nobody listens
}

type reply struct {
	payload json.RawMessage
	ok      bool
}

// An Event is one of the server's events. A session's event carries its
// Session; a block's own event (a block_event) carries its Block and the
// event's Name. Payload is the event's fields.
type Event struct {
	Type    string
	Session string
	Block   string
	Name    string
	Payload json.RawMessage
}

// apiRevision is the revision of the API this client was written for.
const apiRevision = 24

// SocketPath is the server's socket, found as the rex CLI finds it: from
// REX_SERVER (unix://PATH, as Rex sets it in its terminals), else the local
// server's default. "" if REX_SERVER names a server that isn't a local
// socket.
func SocketPath() string {
	s := os.Getenv("REX_SERVER")
	if s == "" {
		return os.Getenv("HOME") + "/Library/Application Support/rex/server.sock"
	}
	if p, ok := strings.CutPrefix(s, "unix://"); ok {
		if u, err := url.PathUnescape(p); err == nil {
			return u
		}
	}
	if strings.HasPrefix(s, "/") {
		return s
	}
	return ""
}

// Dial connects to the server. With events, the connection follows every
// server event (session.attach_all with scope "all"); without, it only gets
// to use every session. ok is false if no server answers, or it doesn't
// speak the protocol.
func Dial(events bool) (*Conn, bool) {
	path := SocketPath()
	if path == "" {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	// No keep-alives: a server that answers without upgrading would leave
	// the connection idle in this transport, open for good.
	unix := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, "unix", path)
	}}
	ws, _, err := websocket.Dial(ctx, "ws://localhost/api/control", &websocket.DialOptions{
		HTTPClient:   &http.Client{Transport: unix},
		Subprotocols: []string{"rex.control.v1"},
	})
	if err != nil {
		return nil, false
	}
	ws.SetReadLimit(maxMessage)
	c := &Conn{ws: ws, wait: map[string]chan reply{}, done: make(chan struct{})}
	if ws.Subprotocol() != "rex.control.v1" || !c.hello(ctx) {
		ws.CloseNow()
		return nil, false
	}
	if events {
		out := make(chan Event)
		c.events = make(chan Event)
		c.Events = out
		go queue(c.events, out)
	}
	go c.read()
	scope := "session"
	if events {
		scope = "all"
	}
	if !c.Call("session.attach_all", map[string]string{"event_scope": scope}, nil) {
		c.Close()
		return nil, false
	}
	return c, true
}

// maxMessage is the largest message read: the server sends at most 1 MiB.
const maxMessage = 1 << 20

// hello trades hello for the server's welcome.
func (c *Conn) hello(ctx context.Context) bool {
	hello, _ := json.Marshal(map[string]any{
		"type": "hello", "api_revision": apiRevision,
		"client": map[string]string{"kind": "other", "name": "tinyarms"},
	})
	if c.ws.Write(ctx, websocket.MessageText, hello) != nil {
		return false
	}
	_, msg, err := c.ws.Read(ctx)
	if err != nil {
		return false
	}
	var w struct{ Type, Protocol string }
	return json.Unmarshal(msg, &w) == nil && w.Type == "welcome" && w.Protocol == "rex.control.v1"
}

// queue passes events from in to out in order, holding any number of them,
// so the reader never waits on the listener: responses arrive on the same
// connection.
func queue(in <-chan Event, out chan<- Event) {
	var q []Event
	for {
		var send chan<- Event
		var first Event
		if len(q) > 0 {
			send, first = out, q[0]
		}
		select {
		case e, ok := <-in:
			if !ok {
				for _, e := range q {
					out <- e
				}
				close(out)
				return
			}
			q = append(q, e)
		case send <- first:
			q = q[1:]
		}
	}
}

// read hands each response to its caller and each event to the listener,
// until the connection ends.
func (c *Conn) read() {
	defer func() {
		c.mu.Lock()
		close(c.done)
		for id, ch := range c.wait {
			ch <- reply{}
			delete(c.wait, id)
		}
		c.mu.Unlock()
		if c.events != nil {
			close(c.events)
		}
		c.ws.CloseNow()
	}()
	for {
		_, msg, err := c.ws.Read(context.Background())
		if err != nil {
			return
		}
		var m struct {
			Type    string
			ID      string
			Payload json.RawMessage
			Error   json.RawMessage
		}
		if json.Unmarshal(msg, &m) != nil {
			continue
		}
		switch m.Type {
		case "response":
			c.mu.Lock()
			ch := c.wait[m.ID]
			delete(c.wait, m.ID)
			c.mu.Unlock()
			if ch != nil {
				ch <- reply{m.Payload, len(m.Error) == 0 || string(m.Error) == "null"}
			}
		case "event":
			if c.events != nil {
				if e, ok := parseEvent(m.Payload); ok {
					c.events <- e
				}
			}
		}
	}
}

// parseEvent unwraps a session's event, and a block's event inside it.
func parseEvent(p json.RawMessage) (Event, bool) {
	var e struct {
		Type    string
		Payload json.RawMessage
	}
	if json.Unmarshal(p, &e) != nil || e.Type == "" {
		return Event{}, false
	}
	if e.Type != "session_event" {
		return Event{Type: e.Type, Payload: e.Payload}, true
	}
	var s struct {
		SessionID string `json:"session_id"`
		Event     struct {
			Type    string
			Payload json.RawMessage
		}
	}
	if json.Unmarshal(e.Payload, &s) != nil || s.Event.Type == "" {
		return Event{}, false
	}
	ev := Event{Type: s.Event.Type, Session: s.SessionID, Payload: s.Event.Payload}
	if ev.Type == "block_event" {
		var b struct {
			BlockID string `json:"block_id"`
			Name    string
			Payload json.RawMessage
		}
		if json.Unmarshal(ev.Payload, &b) != nil {
			return Event{}, false
		}
		ev.Block, ev.Name, ev.Payload = b.BlockID, b.Name, b.Payload
	}
	return ev, true
}

// Call calls a server method and decodes its result into out, unless out
// is nil. ok is false if the call failed, the connection ended first, the
// server took over 10 seconds, or the result isn't of out's shape.
func (c *Conn) Call(method string, payload, out any) bool {
	body, err := json.Marshal(payload)
	if err != nil {
		return false
	}
	c.mu.Lock()
	select {
	case <-c.done:
		c.mu.Unlock()
		return false
	default:
	}
	c.next++
	id := strconv.Itoa(c.next)
	ch := make(chan reply, 1)
	c.wait[id] = ch
	c.mu.Unlock()
	req, _ := json.Marshal(map[string]any{"type": "request", "id": id, "method": method, "payload": json.RawMessage(body)})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if c.ws.Write(ctx, websocket.MessageText, req) != nil {
		c.Close()
		return false
	}
	select {
	case r := <-ch:
		return r.ok && (out == nil || json.Unmarshal(r.payload, out) == nil)
	case <-ctx.Done():
		c.mu.Lock()
		delete(c.wait, id)
		c.mu.Unlock()
		return false
	}
}

// Done is closed when the connection has ended.
func (c *Conn) Done() <-chan struct{} { return c.done }

// Close ends the connection with a close frame, which ends the client on
// the server at once.
func (c *Conn) Close() { c.ws.Close(websocket.StatusNormalClosure, "") }
