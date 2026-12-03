// Package records keeps one JSON file per workspace in the state folder:
// $TINYARMS_HOME/.tinyarms/<repo key>--<name>.json. Fields keep their order
// and any field tinyarms doesn't know stays as it is.
package records

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/vercel-labs/rex-tinyarms/internal/lock"
)

// A Record is a workspace's JSON object, in its file's field order.
type Record struct {
	File string
	keys []string
	vals map[string]json.RawMessage
}

// New is an empty record for file.
func New(file string) *Record { return &Record{File: file, vals: map[string]json.RawMessage{}} }

// Read loads a record. ok is false if the file is missing or isn't a JSON object.
func Read(file string) (*Record, bool) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, false
	}
	r, err := Parse(file, b)
	return r, err == nil
}

// Parse reads a record from its JSON text.
func Parse(file string, b []byte) (*Record, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	t, err := dec.Token()
	if err != nil {
		return nil, err
	}
	if d, ok := t.(json.Delim); !ok || d != '{' {
		return nil, errors.New("not a JSON object")
	}
	r := New(file)
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, err
		}
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		r.put(t.(string), v)
	}
	return r, nil
}

func (r *Record) put(k string, v json.RawMessage) {
	if _, ok := r.vals[k]; !ok {
		r.keys = append(r.keys, k)
	}
	r.vals[k] = v
}

// Str is a field as `jq -r` prints it, but "" for null or a missing field.
func (r *Record) Str(k string) string {
	v, ok := r.vals[k]
	if !ok {
		return ""
	}
	var s string
	if json.Unmarshal(v, &s) == nil {
		return s
	}
	if string(v) == "null" {
		return ""
	}
	return string(v)
}

// Has is true if the field is there and not null or false, as jq's `//` sees it.
func (r *Record) Has(k string) bool {
	v, ok := r.vals[k]
	return ok && string(v) != "null" && string(v) != "false"
}

// Or is the field, or other's if it's null or missing (jq's `.k // .other`).
func (r *Record) Or(k, other string) string {
	if r.Has(k) {
		return r.Str(k)
	}
	return r.Str(other)
}

// Set changes a field, adding it at the end if it's new. nil sets null.
func (r *Record) Set(k string, v any) {
	r.put(k, marshal(v))
}

func marshal(v any) json.RawMessage {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		panic(err) // only strings, numbers and nil are set
	}
	return bytes.TrimRight(b.Bytes(), "\n")
}

// JSON is the record as jq prints it: indented by two spaces.
func (r *Record) JSON() []byte {
	var c bytes.Buffer
	c.WriteByte('{')
	for i, k := range r.keys {
		if i > 0 {
			c.WriteByte(',')
		}
		c.Write(marshal(k))
		c.WriteByte(':')
		c.Write(r.vals[k])
	}
	c.WriteByte('}')
	return Indent(c.Bytes())
}

// Indent formats JSON text as jq does, with a final newline.
func Indent(b []byte) []byte {
	var out bytes.Buffer
	if err := json.Indent(&out, b, "", "  "); err != nil {
		panic(err) // the text was made from valid JSON
	}
	out.WriteByte('\n')
	return out.Bytes()
}

// Write saves a record, replacing the file in one step.
func (r *Record) Write() error { return WriteFile(r.File, r.JSON()) }

// WriteFile replaces a file in one step: written aside, then moved over it.
func WriteFile(file string, b []byte) error {
	tmp := fmt.Sprintf("%s.tmp.%d", file, os.Getpid())
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// All lists every record file in the state folder, sorted by name.
func All(stateDir string) []string {
	ents, _ := os.ReadDir(stateDir)
	var files []string
	for _, e := range ents {
		n := e.Name()
		if !strings.HasPrefix(n, ".") && strings.HasSuffix(n, ".json") && strings.Contains(strings.TrimSuffix(n, ".json"), "--") {
			files = append(files, filepath.Join(stateDir, n))
		}
	}
	return files
}

// lockRecords takes the lock that changes to records are made under, so two
// processes changing the same record never undo each other.
func lockRecords(file string) (*lock.Lock, error) {
	l, ok, err := lock.Wait(filepath.Join(filepath.Dir(file), "state.lock"), 30*time.Second)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("couldn't lock the workspace records")
	}
	return l, nil
}

// Update changes fields of the record in file as it is now, under the
// records lock. Fields are name, value pairs.
func Update(file string, fields ...any) error {
	l, err := lockRecords(file)
	if err != nil {
		return err
	}
	defer l.Release()
	r, ok := Read(file)
	if !ok {
		return fmt.Errorf("couldn't read %s", file)
	}
	for i := 0; i+1 < len(fields); i += 2 {
		r.Set(fields[i].(string), fields[i+1])
	}
	return r.Write()
}

// Remove deletes a record, under the same lock as changes to it.
func Remove(file string) error {
	l, err := lockRecords(file)
	if err != nil {
		return err
	}
	defer l.Release()
	if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
