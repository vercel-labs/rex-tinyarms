package agents

import (
	"os"
	"reflect"
	"testing"
)

func TestParseDefault(t *testing.T) {
	list := Parse(Default)
	if len(list) != 5 {
		t.Fatalf("got %d agents, want 5", len(list))
	}
	want := Agent{"Claude Code", "claude", "claude --resume {id}", "claude --continue", "-r"}
	if list[0] != want {
		t.Errorf("first agent = %#v, want %#v", list[0], want)
	}
	if shell := list[4]; shell.Name != "System shell" || shell.Start != "" || shell.Resume != "" {
		t.Errorf("shell = %#v", shell)
	}
}

// A file written before the fifth column existed: four columns.
func TestParseFourColumns(t *testing.T) {
	b, err := os.ReadFile("testdata/agents-4col.conf")
	if err != nil {
		t.Fatal(err)
	}
	list := Parse(string(b))
	if got := Names(list); !reflect.DeepEqual(got, []string{"Claude Code", "Codex", "pi", "fx", "System shell"}) {
		t.Errorf("names = %q", got)
	}
	if fx := list[3]; fx.Continue != "fx session resume last" || fx.IDFlags != "" {
		t.Errorf("fx = %#v", fx)
	}
}

func TestParseSkipsCommentsAndBlanks(t *testing.T) {
	list := Parse("  # a comment\n\n   \nShell | zsh | | \n")
	if len(list) != 1 || list[0] != (Agent{"Shell", "zsh", "", "", ""}) {
		t.Errorf("got %#v", list)
	}
}

func TestResumeCommand(t *testing.T) {
	a := Parse(Default)[0]
	if got := a.ResumeCommand("id with space;echo pwned"); got != `claude --resume id\ with\ space\;echo\ pwned` {
		t.Errorf("with id: %q", got)
	}
	if got := a.ResumeCommand(""); got != "claude --continue" {
		t.Errorf("without id: %q", got)
	}
	if got := (Agent{Start: "aider"}).ResumeCommand("x"); got != "aider" {
		t.Errorf("start only: %q", got)
	}
}

func TestQuote(t *testing.T) {
	for in, want := range map[string]string{
		"":             "''",
		"plain-id_1.2": "plain-id_1.2",
		"a\nb":         `a$'\n'b`,
		`a$b"c*d'e`:    `a\$b\"c\*d\'e`,
		"~me":          `\~me`,
		"=cmd":         `\=cmd`,
		"a~b=c":        "a~b=c",
	} {
		if got := Quote(in); got != want {
			t.Errorf("Quote(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWords(t *testing.T) {
	got := Words(`claude --model "x y" a\ b  'c d'`)
	want := []string{"claude", "--model", `"x y"`, `a\ b`, `'c d'`}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Words = %q, want %q", got, want)
	}
}

func TestProgramAndInPane(t *testing.T) {
	list := Parse(Default)
	progs := Programs(list)
	if Program("/opt/bin/claude --flag") != "claude" {
		t.Error("Program doesn't strip the folder")
	}
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"claude", "-e", "sleep", "--", "--resume", "c1"}, "Claude Code"},
		{[]string{"/usr/local/bin/codex", "resume", "--last"}, "Codex"},
		{[]string{"sbx", "exec", "box", "--", "entrypoint", "pi"}, "pi"},
		{[]string{"-zsh"}, ""},
	}
	for _, c := range cases {
		got, _ := InPane(progs, c.args)
		if got != c.want {
			t.Errorf("InPane(%q) = %q, want %q", c.args, got, c.want)
		}
	}
}

func TestSessionFromArgs(t *testing.T) {
	list := Parse(Default)
	claude, fx := list[0], list[3]
	cases := []struct {
		a    Agent
		args []string
		want string
	}{
		{claude, []string{"claude", "--resume", "conv-1"}, "conv-1"},
		{claude, []string{"claude", "-r", "conv-short"}, "conv-short"},
		{claude, []string{"claude", "--continue"}, ""},
		{claude, []string{"claude", "--resume", "--verbose"}, ""},
		{fx, []string{"fx", "session", "resume", "last"}, ""},
		{fx, []string{"fx", "session", "resume", "abc"}, "abc"},
	}
	for _, c := range cases {
		if got := c.a.SessionFromArgs(c.args); got != c.want {
			t.Errorf("%s %q: got %q, want %q", c.a.Name, c.args, got, c.want)
		}
	}
}
