package rex

import (
	"bufio"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A Conn is a control connection to the Rex server over its socket: method
// calls, and the server's events if asked for. The protocol is the one the
// server documents at /llms.txt: one WebSocket (subprotocol rex.control.v1)
// carrying a JSON object per message. Dialing never starts a server.
type Conn struct {
	nc   net.Conn
	r    *bufio.Reader
	wmu  sync.Mutex // one frame at a time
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
	nc, err := net.DialTimeout("unix", path, 5*time.Second)
	if err != nil {
		return nil, false
	}
	c := &Conn{nc: nc, r: bufio.NewReader(nc), wait: map[string]chan reply{}, done: make(chan struct{})}
	if !c.handshake() {
		nc.Close()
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

// handshake upgrades to a WebSocket and trades hello for welcome.
func (c *Conn) handshake() bool {
	c.nc.SetDeadline(time.Now().Add(10 * time.Second))
	defer c.nc.SetDeadline(time.Time{})
	k := make([]byte, 16)
	rand.Read(k)
	key := base64.StdEncoding.EncodeToString(k)
	req := "GET /api/control HTTP/1.1\r\nHost: localhost\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n" +
		"Sec-WebSocket-Key: " + key + "\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Protocol: rex.control.v1\r\n\r\n"
	if _, err := io.WriteString(c.nc, req); err != nil {
		return false
	}
	resp, err := http.ReadResponse(c.r, nil)
	if err != nil {
		return false
	}
	resp.Body.Close()
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	if resp.StatusCode != http.StatusSwitchingProtocols ||
		resp.Header.Get("Sec-WebSocket-Accept") != base64.StdEncoding.EncodeToString(sum[:]) {
		return false
	}
	hello, _ := json.Marshal(map[string]any{
		"type": "hello", "api_revision": apiRevision,
		"client": map[string]string{"kind": "other", "name": "tinyarms"},
	})
	if c.write(1, hello) != nil {
		return false
	}
	msg, err := c.message()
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
		c.nc.Close()
	}()
	for {
		msg, err := c.message()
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
	if c.write(1, req) != nil {
		c.Close()
		return false
	}
	select {
	case r := <-ch:
		return r.ok && (out == nil || json.Unmarshal(r.payload, out) == nil)
	case <-time.After(10 * time.Second):
		c.mu.Lock()
		delete(c.wait, id)
		c.mu.Unlock()
		return false
	}
}

// Done is closed when the connection has ended.
func (c *Conn) Done() <-chan struct{} { return c.done }

// Close ends the connection.
func (c *Conn) Close() {
	c.write(8, nil) // a close frame ends the client at once; failing, the socket closes anyway
	c.nc.Close()
}

// ---- WebSocket frames (RFC 6455), client side: unmasked from the server,
// masked to it, no extensions.

// message reads the next text or binary message, answering pings on the way.
func (c *Conn) message() ([]byte, error) {
	var msg []byte
	for {
		fin, op, data, err := c.frame()
		if err != nil {
			return nil, err
		}
		switch op {
		case 8: // close
			c.write(8, nil)
			return nil, io.EOF
		case 9: // ping
			if err := c.write(10, data); err != nil {
				return nil, err
			}
			continue
		case 10: // pong
			continue
		}
		msg = append(msg, data...)
		if fin {
			return msg, nil
		}
	}
}

const maxFrame = 16 << 20 // the server's messages are at most 1 MiB

func (c *Conn) frame() (fin bool, op byte, data []byte, err error) {
	var h [2]byte
	if _, err = io.ReadFull(c.r, h[:]); err != nil {
		return
	}
	fin, op = h[0]&0x80 != 0, h[0]&0x0f
	n := uint64(h[1] & 0x7f)
	switch n {
	case 126:
		var b [2]byte
		if _, err = io.ReadFull(c.r, b[:]); err != nil {
			return
		}
		n = uint64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err = io.ReadFull(c.r, b[:]); err != nil {
			return
		}
		n = binary.BigEndian.Uint64(b[:])
	}
	var mask [4]byte
	masked := h[1]&0x80 != 0
	if masked {
		if _, err = io.ReadFull(c.r, mask[:]); err != nil {
			return
		}
	}
	if n > maxFrame {
		err = errors.New("frame too large")
		return
	}
	data = make([]byte, n)
	if _, err = io.ReadFull(c.r, data); err != nil {
		return
	}
	if masked {
		for i := range data {
			data[i] ^= mask[i%4]
		}
	}
	return
}

func (c *Conn) write(op byte, data []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	h := []byte{0x80 | op}
	switch n := len(data); {
	case n < 126:
		h = append(h, 0x80|byte(n))
	case n <= 0xffff:
		h = append(h, 0x80|126, byte(n>>8), byte(n))
	default:
		h = binary.BigEndian.AppendUint64(append(h, 0x80|127), uint64(n))
	}
	var mask [4]byte
	rand.Read(mask[:])
	h = append(h, mask[:]...)
	buf := make([]byte, len(data))
	for i, b := range data {
		buf[i] = b ^ mask[i%4]
	}
	_, err := c.nc.Write(append(h, buf...))
	return err
}
