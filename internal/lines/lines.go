// Package lines reads files that agents append to: incrementally, keeping
// how far each file has been read in memory, and from the end.
package lines

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"regexp"
	"strings"
)

// A Reader remembers how far into each file it has read (whole lines only).
type Reader struct{ at map[string]int64 }

// NewReader starts every file at its beginning.
func NewReader() *Reader { return &Reader{at: map[string]int64{}} }

// Skip starts a file at its current end: only lines added from now on count.
func (r *Reader) Skip(file string) {
	if st, err := os.Stat(file); err == nil {
		r.at[file] = st.Size()
	}
}

// New returns the file's whole lines added since the last call, those
// matching pattern if it isn't nil, and moves past them. A line still being
// written is left for the next call. A file that can't be read gives none.
func (r *Reader) New(file string, pattern *regexp.Regexp) []string {
	off := r.at[file]
	if st, err := os.Stat(file); err != nil || st.Size() <= off {
		return nil // nothing new: cheaper to tell than to open the file
	}
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return nil
	}
	var out []string
	br := bufio.NewReaderSize(f, 64*1024)
	for {
		line, err := br.ReadBytes('\n')
		if err != nil {
			break // EOF, or a line not finished yet
		}
		off += int64(len(line))
		line = line[:len(line)-1]
		if pattern == nil || pattern.Match(line) {
			out = append(out, string(line))
		}
	}
	r.at[file] = off
	return out
}

// Tail returns up to the last n lines of a file, read from its end.
func Tail(file string, n int) []string {
	f, err := os.Open(file)
	if err != nil {
		return nil
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil
	}
	size := st.Size()
	const chunk = 64 * 1024
	var buf []byte
	pos := size
	for pos > 0 && bytes.Count(buf, []byte("\n")) <= n {
		step := int64(chunk)
		if pos < step {
			step = pos
		}
		pos -= step
		b := make([]byte, step)
		if _, err := f.ReadAt(b, pos); err != nil && err != io.EOF {
			return nil
		}
		buf = append(b, buf...)
	}
	text := string(bytes.TrimSuffix(buf, []byte("\n")))
	all := splitLines(text)
	if pos > 0 && len(all) > 0 {
		all = all[1:] // the first may be part of a longer line
	}
	if len(all) > n {
		all = all[len(all)-n:]
	}
	return all
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}
