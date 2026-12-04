// Package lines reads files that agents append to: incrementally, keeping
// how far each file has been read in memory, or backward from the end.
package lines

import (
	"bufio"
	"bytes"
	"io"
	"iter"
	"os"
	"regexp"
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

// At is how far into a file the reader has read.
func (r *Reader) At(file string) int64 { return r.at[file] }

// StartAt starts a file at offset off, which At gave.
func (r *Reader) StartAt(file string, off int64) { r.at[file] = off }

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

// Backward yields a file's lines from its last to its first, without their
// newlines. A last line still being written comes first. Only as much of
// the file as the caller reads is read. A yielded line is valid until the
// next one.
func Backward(file string) iter.Seq[[]byte] {
	return func(yield func([]byte) bool) {
		f, err := os.Open(file)
		if err != nil {
			return
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil {
			return
		}
		const chunk = 64 * 1024
		pos := st.Size()
		var pieces [][]byte // the line being read, last piece first
		end := true         // nothing found yet but what follows the final newline
		for pos > 0 {
			n := min(int64(chunk), pos)
			pos -= n
			b := make([]byte, n)
			if _, err := f.ReadAt(b, pos); err != nil {
				return
			}
			for {
				i := bytes.LastIndexByte(b, '\n')
				if i < 0 {
					pieces = append(pieces, b)
					break
				}
				line := join(b[i+1:], pieces)
				pieces = pieces[:0]
				if !(end && len(line) == 0) && !yield(line) {
					return
				}
				end = false
				b = b[:i]
			}
		}
		if line := join(nil, pieces); len(line) > 0 || !end {
			yield(line) // the first line
		}
	}
}

// join is first followed by pieces, which are in reverse order.
func join(first []byte, pieces [][]byte) []byte {
	if len(pieces) == 0 {
		return first
	}
	line := append([]byte{}, first...)
	for i := len(pieces) - 1; i >= 0; i-- {
		line = append(line, pieces[i]...)
	}
	return line
}
