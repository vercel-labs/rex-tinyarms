// Package view formats a subagent's transcript entries for its pane: one
// line per entry worth showing, the same way for every agent.
package view

import "strings"

// Short is the first line of a value, cut to 110 characters.
func Short(v string) string {
	s, _, _ := strings.Cut(v, "\n")
	if r := []rune(s); len(r) > 110 {
		return string(r[:109]) + "…"
	}
	return s
}

// First is the first of these fields that is text, or "".
func First(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

// Tool is a tool call: its name and what it works on, from its input.
func Tool(name string, in map[string]any) string {
	what := First(in, "description", "command", "file_path", "path", "pattern", "url", "query", "prompt", "task", "agent")
	return "\x1b[36m▸ " + name + "\x1b[0m " + Short(what)
}

// Task is the subagent's task: its first six lines, dimmed, then a blank line.
func Task(s string) string {
	l := strings.Split(s, "\n")
	if len(l) > 6 {
		l = l[:6]
	}
	return "\x1b[2m" + strings.Join(l, "\n") + "\x1b[0m\n"
}

// Failed is a failed tool call.
func Failed(what string) string { return "\x1b[31m  ✗ " + Short(what) + "\x1b[0m" }

// TrimEnd drops trailing white space.
func TrimEnd(s string) string { return strings.TrimRight(s, " \t\n\f\r\v") }
