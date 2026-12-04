package rex

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"sync"
	"testing"

	"github.com/coder/websocket"
)

// A standIn is a Rex server for tests, on a unix socket in a temp folder,
// which REX_SERVER points at: nothing reaches the real server. It welcomes
// each client with welcome, answers requests from methods, and hands each
// connection to session, if set, after the welcome.
type standIn struct {
	path    string
	welcome string
	methods map[string]func(payload json.RawMessage) (result any, ok bool)
	session func(ctx context.Context, ws *websocket.Conn) // takes over the connection after the welcome
	plain   bool                                          // answer plain HTTP, without upgrading

	mu    sync.Mutex                  // guards methods and conns
	conns map[net.Conn]http.ConnState // every connection's state, to see which ones stay open
}

const welcomeV1 = `{"type":"welcome","protocol":"rex.control.v1"}`

// newStandIn starts a stand-in that answers session.attach_all, and stops
// it when the test ends.
func newStandIn(t *testing.T) *standIn {
	t.Helper()
	dir, err := os.MkdirTemp("", "rexws") // short: a socket's path is limited to about 100 bytes
	if err != nil {
		t.Fatal(err)
	}
	s := &standIn{path: dir + "/s.sock", welcome: welcomeV1, conns: map[net.Conn]http.ConnState{},
		methods: map[string]func(json.RawMessage) (any, bool){
			"session.attach_all": func(json.RawMessage) (any, bool) { return struct{}{}, true },
		}}
	l, err := net.Listen("unix", s.path)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{
		Handler: http.HandlerFunc(s.serve),
		ConnState: func(c net.Conn, st http.ConnState) {
			s.mu.Lock()
			s.conns[c] = st
			s.mu.Unlock()
		},
	}
	go srv.Serve(l)
	t.Setenv("REX_SERVER", "unix://"+s.path)
	t.Cleanup(func() {
		srv.Close()
		os.RemoveAll(dir)
	})
	return s
}

func (s *standIn) setWelcome(w string) {
	s.mu.Lock()
	s.welcome = w
	s.mu.Unlock()
}

// set answers method with f from now on.
func (s *standIn) set(method string, f func(payload json.RawMessage) (any, bool)) {
	s.mu.Lock()
	s.methods[method] = f
	s.mu.Unlock()
}

// open counts the connections the server hasn't seen closed.
func (s *standIn) open() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, st := range s.conns {
		if st != http.StateClosed && st != http.StateHijacked {
			n++
		}
	}
	return n
}

func (s *standIn) serve(w http.ResponseWriter, r *http.Request) {
	if s.plain {
		w.Write([]byte("not a WebSocket\n"))
		return
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"rex.control.v1"}})
	if err != nil {
		return
	}
	defer ws.CloseNow()
	ctx := r.Context()
	if _, _, err := ws.Read(ctx); err != nil { // the hello
		return
	}
	s.mu.Lock()
	welcome := s.welcome
	s.mu.Unlock()
	if ws.Write(ctx, websocket.MessageText, []byte(welcome)) != nil {
		return
	}
	for {
		_, msg, err := ws.Read(ctx)
		if err != nil {
			return
		}
		var req struct {
			ID      string
			Method  string
			Payload json.RawMessage
		}
		if json.Unmarshal(msg, &req) != nil {
			return
		}
		if !s.answer(ctx, ws, req.ID, req.Method, req.Payload) {
			return
		}
		if req.Method == "session.attach_all" && s.session != nil {
			s.session(ctx, ws)
			return
		}
	}
}

// answerWith answers request id with result.
func (s *standIn) answerWith(ctx context.Context, ws *websocket.Conn, id string, result any) bool {
	b, _ := json.Marshal(map[string]any{"type": "response", "id": id, "payload": result})
	return ws.Write(ctx, websocket.MessageText, b) == nil
}

// answer answers one request from methods; a method it doesn't know fails.
func (s *standIn) answer(ctx context.Context, ws *websocket.Conn, id, method string, payload json.RawMessage) bool {
	resp := map[string]any{"type": "response", "id": id}
	s.mu.Lock()
	f := s.methods[method]
	s.mu.Unlock()
	if f != nil {
		if result, ok := f(payload); ok {
			resp["payload"] = result
		} else {
			resp["error"] = map[string]string{"message": "refused"}
		}
	} else {
		resp["error"] = map[string]string{"message": "no such method"}
	}
	b, _ := json.Marshal(resp)
	return ws.Write(ctx, websocket.MessageText, b) == nil
}
