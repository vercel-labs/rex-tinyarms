package claude

import (
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/vercel-labs/rex-tinyarms/internal/lines"
)

// The fixtures are records copied from real Claude Code 2.1.336 files, with
// their text replaced.

func fixture(t *testing.T, name string) []string {
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

func TestRender(t *testing.T) {
	var got []string
	for _, l := range fixture(t, "agent-a1b2c3d4e5f6a7b8c.jsonl") {
		got = append(got, Render(l)...)
	}
	want := []string{
		"\x1b[2mReview the change\x1b[0m\n",
		"\x1b[36m▸ Bash\x1b[0m Show the working tree status",
		"Neutral placeholder text.",
		"\x1b[31m  ✗ Exit code 1\x1b[0m",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Render:\n got %q\nwant %q", got, want)
	}
}

func TestRenderSkipsInjectedMessages(t *testing.T) {
	for _, l := range []string{
		`{"type":"user","message":{"content":"<task-notification>\n<task-id>bg1</task-id>\n<status>completed</status>\n</task-notification>"}}`,
		`{"type":"user","message":{"content":"<system-reminder>\nremember\n</system-reminder>\n"}}`,
		`{"type":"user","message":{"content":"[SYSTEM NOTIFICATION] something"}}`,
		`not json`,
	} {
		if got := Render(l); len(got) != 0 {
			t.Errorf("Render(%s) = %q", l, got)
		}
	}
	got := Render(`{"type":"user","message":{"content":"<system-reminder>x</system-reminder>  Do it"}}`)
	if len(got) != 1 || got[0] != "\x1b[2mDo it\x1b[0m\n" {
		t.Errorf("reminder not stripped: %q", got)
	}
}

func TestLastMessage(t *testing.T) {
	// Bookkeeping records don't count; the assistant message does.
	got, ok := LastMessage(fixture(t, "session.jsonl"))
	if !ok || got != 1796318363 {
		t.Errorf("LastMessage = %d, %v", got, ok)
	}
	if _, ok := LastMessage([]string{`{"type":"cost-state"}`, `{"type":"tools-used"}`}); ok {
		t.Error("bookkeeping counted as a message")
	}
}

func TestNews(t *testing.T) {
	l := fixture(t, "session.jsonl")
	for _, line := range l[2:] { // a queue record, then an attachment
		notes, ok := News(line)
		if !ok || len(notes) != 1 || notes[0] != (Note{"a1b2c3d4e5f6a7b8c", "finished", 1796322950}) {
			t.Errorf("News(%s) = %#v, %v", line, notes, ok)
		}
	}
	waiting := `{"type":"attachment","timestamp":"2026-12-03T18:35:50.497Z","attachment":{"type":"queued_command","prompt":"<task-notification><task-id>x</task-id><status>completed</status><summary>Agent \"x\" is waiting on its own background work</summary></task-notification>"}}`
	if notes, _ := News(waiting); len(notes) != 1 || notes[0].State != "waiting" {
		t.Errorf("waiting = %#v", notes)
	}
	if notes, _ := News(l[1]); len(notes) != 0 {
		t.Errorf("a message without news gave %#v", notes)
	}
}

// A background subagent ends when its session's latest news says finished
// and it hasn't written since, or when its session stops running.
func TestTrackerEnded(t *testing.T) {
	dir := t.TempDir()
	proj := ProjectDir(dir, "/work/space")
	subs := filepath.Join(proj, "conv1", "subagents")
	os.MkdirAll(subs, 0o755)
	os.MkdirAll(filepath.Join(dir, "sessions"), 0o755)
	copyFile(t, "testdata/agent-a1b2c3d4e5f6a7b8c.jsonl", filepath.Join(subs, "agent-a1b2c3d4e5f6a7b8c.jsonl"))
	copyFile(t, "testdata/agent-a1b2c3d4e5f6a7b8c.meta.json", filepath.Join(subs, "agent-a1b2c3d4e5f6a7b8c.meta.json"))
	log := filepath.Join(subs, "agent-a1b2c3d4e5f6a7b8c.jsonl")
	os.WriteFile(SessionOf(log), nil, 0o644)
	before := time.Unix(1796322950-60, 0) // a minute before the finished news
	os.Chtimes(log, before, before)

	tr := NewTracker(dir, lines.NewReader())
	tr.RefreshLive()
	if !tr.Ended(log) {
		t.Error("a subagent of a session that isn't running hasn't ended")
	}
	os.WriteFile(filepath.Join(dir, "sessions", strconv.Itoa(os.Getpid())+".json"), []byte(`{"pid":1,"sessionId":"conv1"}`), 0o644)
	tr.RefreshLive()
	if got := tr.Subagents("/work/space"); len(got) != 1 || got[0] != log {
		t.Errorf("Subagents = %q", got)
	}
	tr.ReadNews(SessionOf(log))
	if tr.Ended(log) {
		t.Error("ended without news")
	}
	f, _ := os.OpenFile(SessionOf(log), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(fixture(t, "session.jsonl")[3] + "\n")
	f.Close()
	tr.ReadNews(SessionOf(log))
	if !tr.Ended(log) {
		t.Error("finished, and quiet since, but not ended")
	}
	now := time.Now()
	os.Chtimes(log, now, now)
	if tr.Ended(log) {
		t.Error("written after the finished news, but taken as ended")
	}
	if Title(log) != "Review the change" {
		t.Errorf("Title = %q", Title(log))
	}
}

func copyFile(t *testing.T, from, to string) {
	b, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(to, b, 0o644)
}
