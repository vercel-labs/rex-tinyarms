// Package fx reads fx's session logs, for subagent panes.
//
// Files and records it relies on (fx 0.0.18, checked against live runs on
// 2026-12-03):
//
//   - $FX_HOME/sessions/v2/<id>/log.jsonl, one record per line with a "kind".
//   - The first record is {"kind":"session_created","workspace":DIR,"role":R}.
//     A subagent's session has role "child".
//   - Turns are "turn_started" and "turn_committed" records; "closed" ends
//     the session. A child is running while its last turn record is
//     turn_started, and taken to have crashed after an hour without a word.
//   - "set" records with key "title" name the session.
//   - "item" records carry a "type" and "data": user (data.text),
//     assistant (data.text, once it's final), tool_running (data.tool_name,
//     data.arguments_json) when a tool starts, tool_call when it's done, and
//     tool_result (data.status "failure" for a failed one).
//
// A log that doesn't parse is skipped quietly: no pane, no activity.
package fx

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/vercel-labs/rex-tinyarms/internal/lines"
	"github.com/vercel-labs/rex-tinyarms/internal/view"
)

// IdleMinutes is how long a child may go without a word before it's taken
// to have crashed.
const IdleMinutes = 60

// TurnPattern matches the records that start or end a turn.
var TurnPattern = regexp.MustCompile(`"kind":"(turn_started|turn_committed|closed)"`)

// Sessions is where fx keeps its session logs.
func Sessions(fxHome string) string { return filepath.Join(fxHome, "sessions", "v2") }

// A Tracker remembers what it has read from fx logs.
type Tracker struct {
	Lines *lines.Reader
	child map[string]string // log -> its workspace, or "-" if it isn't a child
	turn  map[string]string // log -> its last turn record
}

// NewTracker starts a tracker reading files with r.
func NewTracker(r *lines.Reader) *Tracker {
	return &Tracker{Lines: r, child: map[string]string{}, turn: map[string]string{}}
}

// Workspace is the folder a child session works in, from its log's first
// record, remembered: it never changes. "-" if it isn't a child.
func (t *Tracker) Workspace(log string) string {
	if w, ok := t.child[log]; ok {
		return w
	}
	w := "-"
	if f, err := os.Open(log); err == nil {
		first, _ := bufio.NewReader(f).ReadString('\n')
		f.Close()
		w = childWorkspace(strings.TrimSuffix(first, "\n"))
	}
	t.child[log] = w
	return w
}

func childWorkspace(first string) string {
	var r struct {
		Kind      string `json:"kind"`
		Role      string `json:"role"`
		Workspace any    `json:"workspace"`
	}
	if json.Unmarshal([]byte(first), &r) != nil || r.Kind != "session_created" || r.Role != "child" {
		return "-"
	}
	return view.Text(r.Workspace)
}

// NoteTurns notes a log's last turn record from lines just read from it.
func (t *Tracker) NoteTurns(log string, lines []string) {
	for i := len(lines) - 1; i >= 0; i-- {
		if TurnPattern.MatchString(lines[i]) {
			_, kind, _ := strings.Cut(lines[i], `"kind":"`)
			kind, _, _ = strings.Cut(kind, `"`)
			t.turn[log] = kind
			return
		}
	}
}

// Ended says whether a child has ended: its last turn record isn't
// turn_started, or it hasn't written for an hour.
func (t *Tracker) Ended(log string) bool {
	if k, ok := t.turn[log]; ok && k != "turn_started" {
		return true
	}
	st, err := os.Stat(log)
	if err != nil {
		return true
	}
	return time.Since(st.ModTime()) > IdleMinutes*time.Minute
}

// Recent lists the session logs written in the last hour.
func Recent(fxHome string) []string {
	dir := Sessions(fxHome)
	ents, _ := os.ReadDir(dir)
	var logs []string
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		log := filepath.Join(dir, e.Name(), "log.jsonl")
		if st, err := os.Stat(log); err == nil && time.Since(st.ModTime()) < IdleMinutes*time.Minute {
			logs = append(logs, log)
		}
	}
	return logs
}

// Title is the title fx gives a session, else the first line of its task
// (60 characters at most), else "subagent". "" if the log doesn't parse.
func Title(log string) string {
	b, err := os.ReadFile(log)
	if err != nil {
		return ""
	}
	var title, task any
	hasTitle, hasTask := false, false
	dec := json.NewDecoder(strings.NewReader(string(b)))
	for dec.More() {
		var r struct {
			Kind  string `json:"kind"`
			Key   string `json:"key"`
			Value any    `json:"value"`
			Type  string `json:"type"`
			Data  struct {
				Text any `json:"text"`
			} `json:"data"`
		}
		if err := dec.Decode(&r); err != nil {
			return ""
		}
		if r.Kind == "set" && r.Key == "title" {
			title, hasTitle = r.Value, true
		}
		if r.Type == "user" && !hasTask {
			task, hasTask = r.Data.Text, true
		}
	}
	if hasTitle && title != nil && title != false {
		return view.Text(title)
	}
	if task == nil || task == false {
		task = "subagent"
	}
	s, _, _ := strings.Cut(view.Text(task), "\n")
	if r := []rune(s); len(r) > 60 {
		s = string(r[:60])
	}
	return s
}

// Render is what a subagent pane shows for one log line. fx logs a tool when
// it starts (tool_running) and again when it's done (tool_call); this shows
// the first. Text shows once it's final (assistant).
func Render(line string) []string {
	var r struct {
		Kind string         `json:"kind"`
		Type string         `json:"type"`
		Data map[string]any `json:"data"`
	}
	if json.Unmarshal([]byte(line), &r) != nil || r.Kind != "item" {
		return nil
	}
	d := r.Data
	switch r.Type {
	case "user":
		return []string{view.Task(view.Text(d["text"]))}
	case "assistant":
		s := ""
		if t := d["text"]; t != nil && t != false {
			s = view.TrimEnd(view.Text(t))
		}
		if s != "" {
			return []string{s}
		}
	case "tool_running":
		var in any = map[string]any{}
		if s, ok := d["arguments_json"].(string); ok {
			var v any
			if json.Unmarshal([]byte(s), &v) == nil && v != nil && v != false {
				in = v
			}
		}
		return []string{view.Tool(d["tool_name"], in)}
	case "tool_result":
		if d["status"] == "failure" {
			return []string{view.Failed(view.Text(orNull(d["tool_name"])) + " failed")}
		}
	}
	return nil
}

func orNull(v any) any {
	if v == nil {
		return "null"
	}
	return v
}
