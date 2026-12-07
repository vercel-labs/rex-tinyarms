// Package view formats a subagent's transcript entries for its pane: one
// line per entry worth showing, the same way for every agent.
//
// The text comes from files an agent writes, and can hold anything a model,
// a tool or a file in the repo put there. Every function here that returns
// such text passes it through clean, so the only control sequences in what
// this package returns are its own colors.
package view

import (
	"strings"
	"unicode"
)

// clean is s with each control character shown as its picture (ESC as ␛),
// so a terminal prints it and doesn't act on it. Newlines and tabs stay, and
// a CRLF line end counts as a newline. Text without control characters comes
// back as it is, without a copy.
func clean(s string) string {
	return strings.Map(picture, strings.ReplaceAll(s, "\r\n", "\n"))
}

func picture(r rune) rune {
	switch {
	case r == '\n' || r == '\t' || !unicode.IsControl(r):
		return r
	case r < 0x20:
		return 0x2400 + r // ␀ to ␟
	case r == 0x7f:
		return '␡'
	}
	return '�' // 0x80 to 0x9f have no picture
}

// Short is the first line of a value, cut to 110 characters and cleaned.
func Short(v string) string {
	s, _, _ := strings.Cut(v, "\n")
	s = strings.TrimSuffix(s, "\r")
	if r := []rune(s); len(r) > 110 {
		s = string(r[:109]) + "…"
	}
	return clean(s)
}

// first is the first of these fields that is text, or "".
func first(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if s, ok := m[k].(string); ok && s != "" {
			return s
		}
	}
	return ""
}

// Tool is a tool call: its name and what it works on, from its input.
func Tool(name string, in map[string]any) string {
	what := first(in, "description", "command", "file_path", "path", "pattern", "url", "query", "prompt", "task", "agent")
	return "\x1b[36m▸ " + Short(name) + "\x1b[0m " + Short(what)
}

// Task is the subagent's task: its first six lines, dimmed, then a blank line.
func Task(s string) string {
	l := strings.Split(s, "\n")
	if len(l) > 6 {
		l = l[:6]
	}
	return "\x1b[2m" + clean(strings.Join(l, "\n")) + "\x1b[0m\n"
}

// Failed is a failed tool call.
func Failed(what string) string { return "\x1b[31m  ✗ " + Short(what) + "\x1b[0m" }

// Said is what the subagent says, without trailing white space.
func Said(s string) string { return clean(strings.TrimRight(s, " \t\n\f\r\v")) }
