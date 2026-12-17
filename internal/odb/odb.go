// Package odb implements Git's loose object database: zlib-compressed
// objects stored under objects/xx/yyyy... and named by their SHA-1.
//
// Packfiles are not read by this version. When an object cannot be found
// loose and the repository contains packfiles or alternates, lookups fail
// with an error that says so, rather than reporting the object as absent.
package odb

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"minigit/internal/object"
)

// Store is a loose object database rooted at a repository's objects
// directory.
type Store struct {
	dir string
}

// New returns a store for the objects directory dir.
func New(dir string) *Store { return &Store{dir: dir} }

// Dir returns the objects directory.
func (s *Store) Dir() string { return s.dir }

// NotFoundError reports a missing object.
type NotFoundError struct {
	ID      object.ID
	Prefix  string // set instead of ID for abbreviated lookups
	Packs   []string
	Alt     bool
	Wrapped string
}

func (e *NotFoundError) Error() string {
	name := e.Prefix
	if name == "" {
		name = e.ID.String()
	}
	msg := fmt.Sprintf("object %s not found", name)
	switch {
	case len(e.Packs) > 0:
		msg += fmt.Sprintf(" as a loose object; the repository stores objects in packfiles (%s), "+
			"which minigit cannot read yet (to convert them, move each pack out of objects/pack and run "+
			"'git unpack-objects < file.pack')", strings.Join(e.Packs, ", "))
	case e.Alt:
		msg += "; the repository borrows objects through objects/info/alternates, which minigit does not support"
	}
	return msg
}

// IsNotFound reports whether err is a missing-object error.
func IsNotFound(err error) bool {
	var nf *NotFoundError
	return errors.As(err, &nf)
}

// CorruptError reports an object whose stored form is damaged.
type CorruptError struct {
	ID     object.ID
	Reason string
}

func (e *CorruptError) Error() string {
	return fmt.Sprintf("object %s is corrupt: %s", e.ID, e.Reason)
}

// Packs lists the packfiles in the repository, relative to the objects
// directory.
func (s *Store) Packs() []string {
	m, _ := filepath.Glob(filepath.Join(s.dir, "pack", "*.pack"))
	var out []string
	for _, p := range m {
		out = append(out, "pack/"+filepath.Base(p))
	}
	return out
}

func (s *Store) hasAlternates() bool {
	fi, err := os.Stat(filepath.Join(s.dir, "info", "alternates"))
	return err == nil && fi.Size() > 0
}

func (s *Store) notFound(id object.ID, prefix string) error {
	return &NotFoundError{ID: id, Prefix: prefix, Packs: s.Packs(), Alt: s.hasAlternates()}
}

// Path returns the file path of the loose object id.
func (s *Store) Path(id object.ID) string {
	h := id.String()
	return filepath.Join(s.dir, h[:2], h[2:])
}

// Has reports whether the object exists as a loose object.
func (s *Store) Has(id object.ID) bool {
	_, err := os.Stat(s.Path(id))
	return err == nil
}

// maxHeader bounds the "<type> <size>\0" header of a loose object.
const maxHeader = 64

func readHeader(r *bufio.Reader) (object.Type, int64, error) {
	var hdr []byte
	for {
		b, err := r.ReadByte()
		if err != nil {
			return 0, 0, fmt.Errorf("truncated header")
		}
		if b == 0 {
			break
		}
		hdr = append(hdr, b)
		if len(hdr) > maxHeader {
			return 0, 0, fmt.Errorf("header too long")
		}
	}
	sp := bytes.IndexByte(hdr, ' ')
	if sp < 0 {
		return 0, 0, fmt.Errorf("malformed header %q", hdr)
	}
	t, err := object.ParseType(string(hdr[:sp]))
	if err != nil {
		return 0, 0, fmt.Errorf("unknown object type %q", hdr[:sp])
	}
	sz := string(hdr[sp+1:])
	size, err := strconv.ParseInt(sz, 10, 64)
	if err != nil || size < 0 || sz == "" || sz[0] == '+' || (len(sz) > 1 && sz[0] == '0') {
		return 0, 0, fmt.Errorf("bad object size %q", sz)
	}
	return t, size, nil
}

func (s *Store) open(id object.ID) (*os.File, *bufio.Reader, io.Closer, error) {
	f, err := os.Open(s.Path(id))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil, nil, s.notFound(id, "")
		}
		return nil, nil, nil, err
	}
	zr, err := zlib.NewReader(bufio.NewReader(f))
	if err != nil {
		f.Close()
		return nil, nil, nil, &CorruptError{ID: id, Reason: "bad zlib stream: " + err.Error()}
	}
	return f, bufio.NewReader(zr), zr, nil
}

// Stat returns the type and size of an object without reading its body.
func (s *Store) Stat(id object.ID) (object.Type, int64, error) {
	f, r, zr, err := s.open(id)
	if err != nil {
		return 0, 0, err
	}
	defer f.Close()
	defer zr.Close()
	t, size, err := readHeader(r)
	if err != nil {
		return 0, 0, &CorruptError{ID: id, Reason: err.Error()}
	}
	return t, size, nil
}

// Read returns an object's type and content. The content is checked
// against the object's name.
func (s *Store) Read(id object.ID) (object.Type, []byte, error) {
	f, r, zr, err := s.open(id)
	if err != nil {
		return 0, nil, err
	}
	defer f.Close()
	defer zr.Close()
	t, size, err := readHeader(r)
	if err != nil {
		return 0, nil, &CorruptError{ID: id, Reason: err.Error()}
	}
	if fi, err := f.Stat(); err == nil && size > 1032*fi.Size()+1<<20 {
		return 0, nil, &CorruptError{ID: id, Reason: "declared size is implausibly large"}
	}
	data := make([]byte, size)
	if _, err := io.ReadFull(r, data); err != nil {
		return 0, nil, &CorruptError{ID: id, Reason: "content shorter than declared size: " + err.Error()}
	}
	var extra [1]byte
	if n, _ := r.Read(extra[:]); n > 0 {
		return 0, nil, &CorruptError{ID: id, Reason: "content longer than declared size"}
	}
	if got := object.Hash(t, data); got != id {
		return 0, nil, &CorruptError{ID: id, Reason: "content hashes to " + got.String()}
	}
	return t, data, nil
}

// ReadTyped reads an object and checks that it has type want.
func (s *Store) ReadTyped(id object.ID, want object.Type) ([]byte, error) {
	t, data, err := s.Read(id)
	if err != nil {
		return nil, err
	}
	if t != want {
		return nil, fmt.Errorf("object %s is a %s, not a %s", id, t, want)
	}
	return data, nil
}

// Write stores content as an object of type t and returns its ID. Writing
// an object that already exists is a no-op.
func (s *Store) Write(t object.Type, content []byte) (object.ID, error) {
	id := object.Hash(t, content)
	if s.Has(id) {
		return id, nil
	}
	path := s.Path(id)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return id, err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "tmp_obj_")
	if err != nil {
		return id, err
	}
	zw, _ := zlib.NewWriterLevel(tmp, zlib.BestSpeed)
	zw.Write(object.Header(t, len(content)))
	zw.Write(content)
	err = zw.Close()
	if err == nil {
		err = tmp.Chmod(0o444)
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		os.Remove(tmp.Name())
		return id, fmt.Errorf("writing object %s: %w", id, err)
	}
	return id, nil
}

// FindPrefix returns the IDs of loose objects whose hex name starts with
// prefix (at least 4 hex digits), sorted.
func (s *Store) FindPrefix(prefix string) ([]object.ID, error) {
	prefix = strings.ToLower(prefix)
	if len(prefix) < 4 || len(prefix) > 40 || !object.IsHex(prefix) {
		return nil, fmt.Errorf("invalid object name prefix %q", prefix)
	}
	ents, err := os.ReadDir(filepath.Join(s.dir, prefix[:2]))
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	var out []object.ID
	for _, e := range ents {
		name := prefix[:2] + e.Name()
		if strings.HasPrefix(name, prefix) {
			if id, err := object.ParseID(name); err == nil {
				out = append(out, id)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i][:], out[j][:]) < 0 })
	return out, nil
}

// NotFoundPrefix returns the error for an abbreviation matching nothing.
func (s *Store) NotFoundPrefix(prefix string) error { return s.notFound(object.ZeroID, prefix) }

// All returns the IDs of every loose object, sorted.
func (s *Store) All() ([]object.ID, error) {
	var out []object.ID
	dirs, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	for _, d := range dirs {
		if len(d.Name()) != 2 || !object.IsHex(d.Name()) {
			continue
		}
		ents, err := os.ReadDir(filepath.Join(s.dir, d.Name()))
		if err != nil {
			return nil, err
		}
		for _, e := range ents {
			if id, err := object.ParseID(d.Name() + e.Name()); err == nil {
				out = append(out, id)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return bytes.Compare(out[i][:], out[j][:]) < 0 })
	return out, nil
}
