package view

import (
	"strings"
	"testing"
)

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"plain text, ünïcödé ▸ ✓":        "plain text, ünïcödé ▸ ✓",
		"two\nlines\tand a tab":          "two\nlines\tand a tab",
		"CRLF\r\nline ends\r\n":          "CRLF\nline ends\n",
		"\x1b]0;title\x07":               "␛]0;title␇",
		"\x1b[2J\x1b[31mred":             "␛[2J␛[31mred",
		"back\rover\x08\x00\x7f":         "back␍over␈␀␡",
		"8-bit CSI \u009b31m and \u009d": "8-bit CSI �31m and �",
	} {
		if got := clean(in); got != want {
			t.Errorf("clean(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestShort(t *testing.T) {
	long := strings.Repeat("ü", 111)
	for in, want := range map[string]string{
		"one line":        "one line",
		"first\nsecond":   "first",
		"first\r\nsecond": "first",
		long[:2*110]:      long[:2*110],
		long + "\nsecond": long[:2*109] + "…",
	} {
		if got := Short(in); got != want {
			t.Errorf("Short(%q) = %q, want %q", in, got, want)
		}
	}
}

// Each formatter cleans the text it's given and keeps its own colors.
func TestFormattersClean(t *testing.T) {
	const in, shown = "a\x1b[2Jb", "a␛[2Jb"
	for _, c := range [][2]string{
		{Short(in), shown},
		{Said(in + " \n"), shown},
		{Task(in + "\n" + in), "\x1b[2m" + shown + "\n" + shown + "\x1b[0m\n"},
		{Failed(in), "\x1b[31m  ✗ " + shown + "\x1b[0m"},
		{Tool(in, map[string]any{"command": in}), "\x1b[36m▸ " + shown + "\x1b[0m " + shown},
	} {
		if c[0] != c[1] {
			t.Errorf("got %q, want %q", c[0], c[1])
		}
	}
}

// clean runs on every line a pane shows. Text without control characters,
// which is nearly all of it, costs one pass and no copy.
func TestCleanCopiesNoCleanText(t *testing.T) {
	plain := strings.Repeat("What the subagent says, with ünïcödé.\n", 50)
	if n := testing.AllocsPerRun(100, func() { clean(plain) }); n != 0 {
		t.Errorf("clean allocates %v times for text without control characters", n)
	}
}
