// Package agents reads the coding agents New Workspace offers, one per line
// in agents.conf:
//
//	name | start command | resume command with {id} | continue command | other flags that take a session id
//
// "continue" resumes the latest session in the current folder; it's used when
// a session's id isn't known. An empty start command opens a plain shell.
package agents

import (
	"os"
	"path/filepath"
	"strings"
)

// Default is the agents file written on first use.
const Default = `# Agents offered by New Workspace, in this order.
#   name | start command | resume command, {id} is the session | continue the folder's latest session | other flags that take a session id
Claude Code  | claude | claude --resume {id}    | claude --continue      | -r
Codex        | codex  | codex resume {id}       | codex resume --last    |
pi           | pi     | pi --session {id}       | pi --continue          |
fx           | fx     | fx session resume {id}  | fx session resume last |
System shell |        |                         |                        |
`

// An Agent is one line of agents.conf.
type Agent struct {
	Name, Start, Resume, Continue, IDFlags string
}

// Load reads the agents file, writing the defaults first if it's missing.
func Load(file string) []Agent {
	if _, err := os.Stat(file); err != nil {
		if os.MkdirAll(filepath.Dir(file), 0o755) == nil {
			_ = os.WriteFile(file, []byte(Default), 0o644)
		}
	}
	b, _ := os.ReadFile(file)
	return Parse(string(b))
}

// Parse reads agents.conf text. Blank lines and lines starting with # are
// skipped; fields are split on | and trimmed.
func Parse(text string) []Agent {
	var list []Agent
	lines := strings.Split(text, "\n")
	if strings.HasSuffix(text, "\n") {
		lines = lines[:len(lines)-1]
	}
	for _, line := range lines {
		t := strings.TrimLeft(line, " \t\r\v\f")
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		f := strings.Split(line, "|")
		for len(f) < 5 {
			f = append(f, "")
		}
		for i := range f {
			f[i] = strings.Trim(f[i], " \t\r\v\f")
		}
		list = append(list, Agent{f[0], f[1], f[2], f[3], f[4]})
	}
	return list
}

// Find is the first agent with this name.
func Find(list []Agent, name string) (Agent, bool) {
	for _, a := range list {
		if a.Name == name {
			return a, true
		}
	}
	return Agent{}, false
}

// Names lists the agents' names, skipping empty ones.
func Names(list []Agent) []string {
	var names []string
	for _, a := range list {
		if a.Name != "" {
			names = append(names, a.Name)
		}
	}
	return names
}

// ResumeCommand is the command that brings an agent back in a folder: the
// session by id if known, else the folder's latest session, else a fresh
// start. The id is quoted: the command is typed into a shell.
func (a Agent) ResumeCommand(id string) string {
	switch {
	case id != "" && a.Resume != "":
		return strings.ReplaceAll(a.Resume, "{id}", Quote(id))
	case a.Continue != "":
		return a.Continue
	default:
		return a.Start
	}
}

// Program is the program name an agent runs as: its start command's first
// word, without its folder.
func Program(start string) string {
	w := Words(start)
	if len(w) == 0 {
		return ""
	}
	return filepath.Base(w[0])
}

// Programs maps each agent's program name to the agent's name. Where two
// agents run the same program, the later one wins.
func Programs(list []Agent) map[string]string {
	m := map[string]string{}
	for _, a := range list {
		if a.Start != "" {
			m[Program(a.Start)] = a.Name
		}
	}
	return m
}

// SessionFromArgs is the session id on an agent's command line: the word
// after the one that precedes {id} in its resume command (e.g. --resume,
// resume, --session), or after one of the agent's other id flags (e.g. -r).
func (a Agent) SessionFromArgs(args []string) string {
	flags := Words(a.IDFlags)
	tmpl := Words(a.Resume)
	for k, w := range tmpl {
		if w == "{id}" {
			if k > 0 {
				flags = append(flags, tmpl[k-1])
			}
			break
		}
	}
	for i := 0; i+1 < len(args); i++ {
		next := args[i+1]
		if contains(flags, args[i]) && !strings.HasPrefix(next, "-") && next != "last" {
			return next
		}
	}
	return ""
}

// InPane finds the configured agent among a process's command lines: one
// whose program is the command, or comes right after a "--" (launchers such
// as Docker Sandboxes: `sbx exec ... -- entrypoint pi`).
func InPane(programs map[string]string, args []string) (string, bool) {
	if len(args) == 0 {
		return "", false
	}
	cands := []string{filepath.Base(args[0])}
	for k, w := range args {
		if w == "--" {
			for _, j := range []int{k + 1, k + 2} {
				if j < len(args) {
					cands = append(cands, filepath.Base(args[j]))
				}
			}
			break
		}
	}
	for _, c := range cands {
		if name := programs[c]; name != "" {
			return name, true
		}
	}
	return "", false
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// Words splits a command line from agents.conf into words: on blanks
// outside quotes, keeping quotes and backslashes in the words. Unlike a
// shell (or zsh's (z) flag), it doesn't make separate words of ; & or
// redirections: agents.conf holds single commands.
func Words(s string) []string {
	var words []string
	var cur strings.Builder
	in := false
	var quote rune
	for i := 0; i < len(s); i++ {
		c := rune(s[i])
		switch {
		case quote == 0 && c == '\\' && i+1 < len(s):
			cur.WriteByte(s[i])
			cur.WriteByte(s[i+1])
			i++
			in = true
		case quote == 0 && (c == '\'' || c == '"'):
			quote = c
			cur.WriteByte(s[i])
			in = true
		case quote != 0 && c == quote:
			quote = 0
			cur.WriteByte(s[i])
		case quote == '"' && c == '\\' && i+1 < len(s):
			cur.WriteByte(s[i])
			cur.WriteByte(s[i+1])
			i++
		case quote == 0 && (c == ' ' || c == '\t' || c == '\n'):
			if in {
				words = append(words, cur.String())
				cur.Reset()
				in = false
			}
		default:
			cur.WriteByte(s[i])
			in = true
		}
	}
	if in {
		words = append(words, cur.String())
	}
	return words
}

// Quote quotes a word for the shell it's typed into: a backslash before
// each special character (and a leading ~ or =, which zsh expands), and
// $'\n' for a newline.
func Quote(s string) string {
	if s == "" {
		return "''"
	}
	var b strings.Builder
	if s[0] == '~' || s[0] == '=' {
		b.WriteByte('\\')
	}
	for _, c := range s {
		switch {
		case c == '\n':
			b.WriteString(`$'\n'`)
		case strings.ContainsRune(" \t\\'\"$`;&|<>()[]{}*?#^", c):
			b.WriteByte('\\')
			b.WriteRune(c)
		default:
			b.WriteRune(c)
		}
	}
	return b.String()
}
