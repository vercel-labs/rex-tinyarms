package lines

import (
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func file(t *testing.T, text string) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "log.jsonl")
	if err := os.WriteFile(f, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

func backward(f string, n int) []string {
	var got []string
	for l := range Backward(f) {
		if len(got) == n {
			break
		}
		got = append(got, string(l))
	}
	return got
}

func TestBackward(t *testing.T) {
	long := strings.Repeat("x", 3*64*1024+17) // spans several chunks
	for _, c := range []struct {
		text string
		want []string
	}{
		{"", nil},
		{"a\n", []string{"a"}},
		{"a", []string{"a"}},
		{"a\nb\nc\n", []string{"c", "b", "a"}},
		{"a\nb\npart", []string{"part", "b", "a"}}, // a line still being written comes first
		{"a\n\nb\n", []string{"b", "", "a"}},
		{"\n", []string{""}},
		{"\na\n", []string{"a", ""}},
		{"a\n" + long + "\nb\n", []string{"b", long, "a"}},
		{long, []string{long}},
		{long + "\n" + long + "\n", []string{long, long}},
	} {
		got := backward(file(t, c.text), -1)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("Backward(%.20q...) = %d lines, want %d", c.text, len(got), len(c.want))
		}
	}
	// Exactly at a chunk boundary: the newline is the chunk's first byte.
	edge := strings.Repeat("y", 64*1024-1)
	if got := backward(file(t, "first\n"+edge+"\n"), -1); len(got) != 2 || got[1] != "first" || got[0] != edge {
		t.Errorf("chunk boundary: %d lines", len(got))
	}
	if got := backward(file(t, "a\nb\nc\n"), 2); !reflect.DeepEqual(got, []string{"c", "b"}) {
		t.Errorf("stopping early = %q", got)
	}
	if got := backward(filepath.Join(t.TempDir(), "missing"), -1); got != nil {
		t.Errorf("missing file = %q", got)
	}
}

func TestReaderNew(t *testing.T) {
	f := file(t, "one\ntw")
	r := NewReader()
	if got := r.New(f, nil); !reflect.DeepEqual(got, []string{"one"}) {
		t.Errorf("first read = %q", got)
	}
	if got := r.New(f, nil); got != nil {
		t.Errorf("nothing new = %q", got)
	}
	a, _ := os.OpenFile(f, os.O_APPEND|os.O_WRONLY, 0)
	a.WriteString("o\nthree\nfour\n")
	a.Close()
	if got := r.New(f, regexp.MustCompile(`^t`)); !reflect.DeepEqual(got, []string{"two", "three"}) {
		t.Errorf("after the partial line was finished = %q", got)
	}
	r.Skip(f)
	a, _ = os.OpenFile(f, os.O_APPEND|os.O_WRONLY, 0)
	a.WriteString("five\n")
	a.Close()
	if got := r.New(f, nil); !reflect.DeepEqual(got, []string{"five"}) {
		t.Errorf("after Skip = %q", got)
	}
	if got := r.New(filepath.Join(t.TempDir(), "missing"), nil); got != nil {
		t.Errorf("missing file = %q", got)
	}
}
