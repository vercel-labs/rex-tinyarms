// Package claude reads Claude Code's files: session transcripts, for a
// workspace's last activity, and subagent transcripts, for subagent panes.
//
// Files and records it relies on (Claude Code 2.1.336, checked against live
// runs on 2026-12-03):
//
//   - $CLAUDE_CONFIG_DIR/projects/<folder>/<session>.jsonl, the session
//     transcript. <folder> is the session's folder with every character but
//     letters and digits made '-'. Records with "type" user or assistant are
//     messages and carry a "timestamp"; other records (cost-state,
//     tools-used, ...) are bookkeeping Claude appends just by opening,
//     resuming or quitting.
//   - <folder>/<session>/subagents/agent-<id>.jsonl, a subagent's transcript,
//     and agent-<id>.meta.json beside it, with "description",
//     "requestShape" (background or foreground) and, once a foreground
//     subagent is done, "finished":true.
//   - The session transcript gets a notification each time a background
//     subagent stops, in an attachment's "prompt" or a queue record's
//     "content": <task-id>ID</task-id> ... <status>completed</status>
//     ... <summary>...</summary>. "completed" means finished, or "waiting on
//     its own background work" when the summary says so; meta.json's
//     finished and SubagentHandback can't tell the two apart.
//   - sessions/<pid>.json lists each running session: {"pid":..,"sessionId":".."}.
//
// When a format changes, nothing here fails loudly: a record that doesn't
// parse counts as no activity and no news.
package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/vercel-labs/rex-tinyarms/internal/epoch"
	"github.com/vercel-labs/rex-tinyarms/internal/lines"
	"github.com/vercel-labs/rex-tinyarms/internal/view"
)

// Grace is how many seconds a transcript may be written after its finished
// notification.
const Grace = 5

var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

// ProjectDir is where Claude keeps the transcripts of sessions run in dir.
func ProjectDir(claudeDir, dir string) string {
	return filepath.Join(claudeDir, "projects", nonAlnum.ReplaceAllString(dir, "-"))
}

// NewestTranscript is the most recently changed session transcript for dir.
func NewestTranscript(claudeDir, dir string) (string, bool) {
	files, _ := filepath.Glob(filepath.Join(ProjectDir(claudeDir, dir), "*.jsonl"))
	best, bestTime := "", int64(0)
	for _, f := range files {
		st, err := os.Stat(f)
		if err != nil || !st.Mode().IsRegular() {
			continue
		}
		if t := st.ModTime().UnixNano(); best == "" || t > bestTime {
			best, bestTime = f, t
		}
	}
	return best, best != ""
}

// LastMessage is when the last message among these transcript lines was
// written: not the file's time, since Claude appends bookkeeping records
// just by opening, resuming or quitting. ok is false if there is none, or a
// message's time can't be read.
func LastMessage(lines []string) (int64, bool) {
	var last int64
	found := false
	for _, l := range lines {
		var r struct {
			Type      string `json:"type"`
			Timestamp any    `json:"timestamp"`
		}
		if json.Unmarshal([]byte(l), &r) != nil || r.Type != "user" && r.Type != "assistant" {
			continue
		}
		ts, isString := r.Timestamp.(string)
		if r.Timestamp == nil || r.Timestamp == false {
			continue
		}
		t, ok := epoch.Parse(ts)
		if !isString || !ok {
			return 0, false
		}
		last, found = t, true
	}
	return last, found
}

// A Note is the latest news about a background subagent: "finished" or
// "waiting", and when it was written.
type Note struct {
	ID, State string
	At        int64
}

var (
	taskID   = regexp.MustCompile(`<task-id>`)
	newsRe   = regexp.MustCompile(`<task-id>([^<]*)</task-id>[^\x00]*?<status>([^<]*)</status>(?:[^\x00]*?<summary>([^<]*)</summary>)?`)
	doneRe   = regexp.MustCompile(`^(completed|failed|killed|stopped|cancell?ed|error)$`)
	waitText = "waiting on its own background work"
)

// News reads the notifications in a session transcript line. ok is false if
// the line's time can't be read, which ends the reading of its batch.
func News(line string) (notes []Note, ok bool) {
	var r struct {
		Timestamp  any             `json:"timestamp"`
		Attachment json.RawMessage `json:"attachment"`
		Content    any             `json:"content"`
		Message    json.RawMessage `json:"message"`
	}
	if json.Unmarshal([]byte(line), &r) != nil {
		return nil, true
	}
	var at int64
	switch ts := r.Timestamp.(type) {
	case nil, bool:
		if ts == true {
			return nil, false
		}
	case string:
		if ts != "" {
			t, ok := epoch.Parse(ts)
			if !ok {
				return nil, false
			}
			at = t
		}
	default:
		return nil, false
	}
	var texts []string
	var att struct {
		Prompt any `json:"prompt"`
	}
	var msg struct {
		Content any `json:"content"`
	}
	_ = json.Unmarshal(r.Attachment, &att)
	_ = json.Unmarshal(r.Message, &msg)
	for _, v := range []any{att.Prompt, r.Content, msg.Content} {
		if s, ok := v.(string); ok {
			texts = append(texts, s)
		}
	}
	for _, s := range texts {
		for _, m := range newsRe.FindAllStringSubmatch(s, -1) {
			state := "waiting"
			if doneRe.MatchString(m[2]) && !strings.Contains(m[3], waitText) {
				state = "finished"
			}
			notes = append(notes, Note{m[1], state, at})
		}
	}
	return notes, true
}

// A Tracker follows running sessions and their subagents, reading each
// session transcript once, incrementally, and remembering what it learned.
type Tracker struct {
	Dir   string // $CLAUDE_CONFIG_DIR
	Lines *lines.Reader
	news  map[string]Note
	shape map[string]string // subagent transcript -> background|foreground
	live  map[string]bool   // session ids running now
}

// NewTracker starts a tracker for the Claude folder dir, reading files with r.
func NewTracker(dir string, r *lines.Reader) *Tracker {
	return &Tracker{Dir: dir, Lines: r, news: map[string]Note{}, shape: map[string]string{}, live: map[string]bool{}}
}

var sessionIDRe = regexp.MustCompile(`"sessionId":"([^"]+)"`)

// RefreshLive notes the sessions running now: Claude lists each in
// sessions/<pid>.json, and its process must still be alive.
func (t *Tracker) RefreshLive() {
	t.live = map[string]bool{}
	files, _ := filepath.Glob(filepath.Join(t.Dir, "sessions", "*.json"))
	for _, f := range files {
		pid, ok := atoi(strings.TrimSuffix(filepath.Base(f), ".json"))
		if !ok || syscall.Kill(pid, 0) != nil {
			continue
		}
		b, _ := os.ReadFile(f)
		if m := sessionIDRe.FindSubmatch(b); m != nil {
			t.live[string(m[1])] = true
		}
	}
}

// Live lists the running sessions' ids.
func (t *Tracker) Live() []string {
	var ids []string
	for id := range t.live {
		ids = append(ids, id)
	}
	return ids
}

// ReadNews notes the latest notification about each subagent in a session
// transcript. These files grow large, so only what's new is read.
func (t *Tracker) ReadNews(transcript string) {
	for _, l := range t.Lines.New(transcript, taskID) {
		notes, ok := News(l)
		if !ok {
			return
		}
		for _, n := range notes {
			t.news[n.ID] = n
		}
	}
}

// SessionOf is the session transcript a subagent transcript belongs to:
// .../projects/<folder>/<session>/subagents/agent-<id>.jsonl ->
// .../projects/<folder>/<session>.jsonl
func SessionOf(log string) string { return filepath.Dir(filepath.Dir(log)) + ".jsonl" }

var shapeRe = regexp.MustCompile(`"requestShape":"([^"]*)"`)

// Ended says whether a subagent has ended. A foreground subagent has ended
// once meta.json says finished. A background one has ended when the latest
// notification says finished and it hasn't written since, or when its
// session isn't running any more.
func (t *Tracker) Ended(log string) bool {
	if !t.live[filepath.Base(filepath.Dir(filepath.Dir(log)))] {
		return true
	}
	meta := strings.TrimSuffix(log, ".jsonl") + ".meta.json"
	if t.shape[log] == "" {
		if b, err := os.ReadFile(meta); err == nil {
			if m := shapeRe.FindSubmatch(b); m != nil {
				t.shape[log] = string(m[1])
			}
		}
	}
	if t.shape[log] == "foreground" {
		b, err := os.ReadFile(meta)
		return err == nil && strings.Contains(string(b), `"finished":true`)
	}
	id := strings.TrimPrefix(strings.TrimSuffix(filepath.Base(log), ".jsonl"), "agent-")
	n := t.news[id]
	if n.State != "finished" {
		return false
	}
	st, err := os.Stat(log)
	if err != nil {
		return true
	}
	return st.ModTime().Unix() <= n.At+Grace // resumed if it has written since
}

// Subagents lists the subagent transcripts of the running sessions in dir.
func (t *Tracker) Subagents(dir string) []string {
	var logs []string
	proj := ProjectDir(t.Dir, dir)
	if _, err := os.Stat(proj); err != nil {
		return nil // no Claude sessions here
	}
	for id := range t.live {
		found, _ := filepath.Glob(filepath.Join(proj, id, "subagents", "agent-*.jsonl"))
		logs = append(logs, found...)
	}
	return logs
}

// Title is a subagent's task, from meta.json, or "subagent".
func Title(log string) string {
	b, err := os.ReadFile(strings.TrimSuffix(log, ".jsonl") + ".meta.json")
	if err != nil {
		return ""
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return ""
	}
	if d := m["description"]; d != nil && d != false {
		return view.Text(d)
	}
	return "subagent"
}

func atoi(s string) (int, bool) {
	n := 0
	if s == "" {
		return 0, false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}
