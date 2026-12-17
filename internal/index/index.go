// Package index reads and writes Git's index file (the staging area).
//
// Versions 2, 3 and 4 are read; the index is written as version 2, or 3
// when an entry carries extended flags. Optional extensions such as the
// cached tree are dropped on write, which git tolerates and rebuilds.
// Required extensions minigit does not understand (split index, sparse
// directories) are reported as errors.
package index

import (
	"bytes"
	"crypto/sha1"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"minigit/internal/lockfile"
	"minigit/internal/object"
)

const (
	signature     = "DIRC"
	headerSize    = 12
	entryFixed    = 62 // stat data, mode, ids, sizes, oid and flags
	flagAssume    = 0x8000
	flagExtended  = 0x4000
	flagStageMask = 0x3000
	flagNameMask  = 0x0fff
	// Extended flags (version 3+).
	ExtSkipWorktree = 0x4000
	ExtIntentToAdd  = 0x2000
)

// Entry is one staged path.
type Entry struct {
	CTimeSec, CTimeNsec uint32
	MTimeSec, MTimeNsec uint32
	Dev, Ino            uint32
	Mode                object.Mode
	UID, GID            uint32
	Size                uint32
	ID                  object.ID
	AssumeValid         bool
	Stage               int
	ExtFlags            uint16
	Path                string
}

// Index is the in-memory form of an index file. Entries are kept sorted by
// path, then stage.
type Index struct {
	Version uint32
	Entries []*Entry
}

// New returns an empty version-2 index.
func New() *Index { return &Index{Version: 2} }

// CorruptError reports a malformed index file.
type CorruptError struct{ Reason string }

func (e *CorruptError) Error() string { return "index file corrupt: " + e.Reason }

func corrupt(format string, a ...any) error { return &CorruptError{Reason: fmt.Sprintf(format, a...)} }

// Less orders entries by path then stage, as git does.
func Less(a, b *Entry) bool {
	if a.Path != b.Path {
		return a.Path < b.Path
	}
	return a.Stage < b.Stage
}

// Decode parses an index file.
func Decode(data []byte) (*Index, error) {
	if len(data) < headerSize+sha1.Size {
		return nil, corrupt("file too short")
	}
	if string(data[:4]) != signature {
		return nil, corrupt("bad signature %q", data[:4])
	}
	body, sum := data[:len(data)-sha1.Size], data[len(data)-sha1.Size:]
	if !bytes.Equal(sum, make([]byte, sha1.Size)) { // index.skipHash writes zeros
		if got := sha1.Sum(body); !bytes.Equal(got[:], sum) {
			return nil, corrupt("bad checksum")
		}
	}
	ix := &Index{Version: binary.BigEndian.Uint32(data[4:8])}
	if ix.Version < 2 || ix.Version > 4 {
		return nil, corrupt("unsupported version %d", ix.Version)
	}
	n := binary.BigEndian.Uint32(data[8:12])
	if uint64(n) > uint64(len(body))/entryFixed {
		return nil, corrupt("entry count %d too large for file", n)
	}
	p := body[headerSize:]
	prev := ""
	for i := uint32(0); i < n; i++ {
		if len(p) < entryFixed {
			return nil, corrupt("truncated entry %d", i)
		}
		e := &Entry{}
		u := func(off int) uint32 { return binary.BigEndian.Uint32(p[off:]) }
		e.CTimeSec, e.CTimeNsec = u(0), u(4)
		e.MTimeSec, e.MTimeNsec = u(8), u(12)
		e.Dev, e.Ino = u(16), u(20)
		e.Mode = object.Mode(u(24))
		e.UID, e.GID, e.Size = u(28), u(32), u(36)
		copy(e.ID[:], p[40:60])
		flags := binary.BigEndian.Uint16(p[60:62])
		e.AssumeValid = flags&flagAssume != 0
		e.Stage = int(flags&flagStageMask) >> 12
		consumed := entryFixed
		if flags&flagExtended != 0 {
			if ix.Version < 3 {
				return nil, corrupt("extended flags in version %d index", ix.Version)
			}
			if len(p) < consumed+2 {
				return nil, corrupt("truncated entry %d", i)
			}
			e.ExtFlags = binary.BigEndian.Uint16(p[consumed:])
			consumed += 2
		}
		rest := p[consumed:]
		if ix.Version == 4 {
			strip, k := binary.Uvarint(rest)
			if k <= 0 || strip > uint64(len(prev)) {
				return nil, corrupt("bad path prefix in entry %d", i)
			}
			rest = rest[k:]
			consumed += k
			nul := bytes.IndexByte(rest, 0)
			if nul < 0 {
				return nil, corrupt("unterminated path in entry %d", i)
			}
			e.Path = prev[:len(prev)-int(strip)] + string(rest[:nul])
			consumed += nul + 1
		} else {
			nul := bytes.IndexByte(rest, 0)
			if nul < 0 {
				return nil, corrupt("unterminated path in entry %d", i)
			}
			nameLen := int(flags & flagNameMask)
			if nameLen != flagNameMask && nameLen != nul {
				return nil, corrupt("path length mismatch in entry %d", i)
			}
			e.Path = string(rest[:nul])
			// Entries are padded with 1-8 NULs to a multiple of 8 bytes.
			total := (consumed + nul + 8) &^ 7
			if total > len(p) {
				return nil, corrupt("truncated padding in entry %d", i)
			}
			for _, b := range p[consumed+nul : total] {
				if b != 0 {
					return nil, corrupt("bad padding in entry %d", i)
				}
			}
			consumed = total
		}
		if err := CheckPath(e.Path); err != nil {
			return nil, corrupt("entry %d: %v", i, err)
		}
		if len(ix.Entries) > 0 && !Less(ix.Entries[len(ix.Entries)-1], e) {
			return nil, corrupt("entries out of order at %q", e.Path)
		}
		ix.Entries = append(ix.Entries, e)
		prev = e.Path
		p = p[consumed:]
	}
	// Extensions.
	for len(p) > 0 {
		if len(p) < 8 {
			return nil, corrupt("truncated extension header")
		}
		sig := string(p[:4])
		size := binary.BigEndian.Uint32(p[4:8])
		if uint64(size) > uint64(len(p)-8) {
			return nil, corrupt("truncated extension %q", sig)
		}
		if sig[0] < 'A' || sig[0] > 'Z' {
			switch sig {
			case "link":
				return nil, errors.New("the index uses the split-index extension, which minigit does not support")
			case "sdir":
				return nil, errors.New("the index is a sparse index, which minigit does not support")
			}
			return nil, fmt.Errorf("the index uses required extension %q, which minigit does not support", sig)
		}
		p = p[8+size:]
	}
	return ix, nil
}

// CheckPath validates a path stored in the index or a tree: relative,
// slash-separated, with no empty, ".", ".." or ".git" components.
func CheckPath(path string) error {
	if path == "" {
		return errors.New("empty path")
	}
	if strings.IndexByte(path, 0) >= 0 {
		return fmt.Errorf("path %q contains NUL", path)
	}
	for _, c := range strings.Split(path, "/") {
		if c == "" || c == "." || c == ".." || strings.EqualFold(c, ".git") {
			return fmt.Errorf("invalid path %q", path)
		}
	}
	return nil
}

// Encode serializes the index, as version 2 unless some entry needs
// extended flags (version 3).
func (ix *Index) Encode() []byte {
	version := uint32(2)
	for _, e := range ix.Entries {
		if e.ExtFlags != 0 {
			version = 3
		}
	}
	var buf bytes.Buffer
	buf.WriteString(signature)
	binary.Write(&buf, binary.BigEndian, version)
	binary.Write(&buf, binary.BigEndian, uint32(len(ix.Entries)))
	for _, e := range ix.Entries {
		start := buf.Len()
		for _, v := range []uint32{e.CTimeSec, e.CTimeNsec, e.MTimeSec, e.MTimeNsec, e.Dev, e.Ino,
			uint32(e.Mode), e.UID, e.GID, e.Size} {
			binary.Write(&buf, binary.BigEndian, v)
		}
		buf.Write(e.ID[:])
		flags := uint16(e.Stage<<12) & flagStageMask
		if len(e.Path) < flagNameMask {
			flags |= uint16(len(e.Path))
		} else {
			flags |= flagNameMask
		}
		if e.AssumeValid {
			flags |= flagAssume
		}
		if e.ExtFlags != 0 {
			flags |= flagExtended
		}
		binary.Write(&buf, binary.BigEndian, flags)
		if e.ExtFlags != 0 {
			binary.Write(&buf, binary.BigEndian, e.ExtFlags)
		}
		buf.WriteString(e.Path)
		n := buf.Len() - start
		pad := ((n + 8) &^ 7) - n
		buf.Write(make([]byte, pad))
	}
	sum := sha1.Sum(buf.Bytes())
	buf.Write(sum[:])
	return buf.Bytes()
}

// Read loads the index file at path. A missing file is an empty index.
func Read(path string) (*Index, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return New(), nil
	}
	if err != nil {
		return nil, err
	}
	return Decode(data)
}

// Locked is an index read under its lock, ready to be modified and
// written back.
type Locked struct {
	*Index
	lock *lockfile.Lock
}

// Lock acquires path's lock and reads the current index.
func Lock(path string) (*Locked, error) {
	l, err := lockfile.Acquire(path)
	if err != nil {
		return nil, err
	}
	ix, err := Read(path)
	if err != nil {
		l.Rollback()
		return nil, err
	}
	return &Locked{Index: ix, lock: l}, nil
}

// Commit writes the index and releases the lock.
func (l *Locked) Commit() error {
	if _, err := l.lock.Write(l.Encode()); err != nil {
		l.lock.Rollback()
		return err
	}
	return l.lock.Commit()
}

// Rollback releases the lock without writing.
func (l *Locked) Rollback() { l.lock.Rollback() }

// search returns the position of the first entry with path >= p.
func (ix *Index) search(p string) int {
	return sort.Search(len(ix.Entries), func(i int) bool { return ix.Entries[i].Path >= p })
}

// Get returns the stage-0 entry for path, or nil.
func (ix *Index) Get(path string) *Entry {
	i := ix.search(path)
	for ; i < len(ix.Entries) && ix.Entries[i].Path == path; i++ {
		if ix.Entries[i].Stage == 0 {
			return ix.Entries[i]
		}
	}
	return nil
}

// Has reports whether any entry (at any stage) exists for path.
func (ix *Index) Has(path string) bool {
	i := ix.search(path)
	return i < len(ix.Entries) && ix.Entries[i].Path == path
}

// HasDir reports whether some entry lies below directory dir.
func (ix *Index) HasDir(dir string) bool {
	i := ix.search(dir + "/")
	return i < len(ix.Entries) && strings.HasPrefix(ix.Entries[i].Path, dir+"/")
}

// Remove deletes every entry for path and reports whether any existed.
func (ix *Index) Remove(path string) bool {
	i := ix.search(path)
	j := i
	for j < len(ix.Entries) && ix.Entries[j].Path == path {
		j++
	}
	if i == j {
		return false
	}
	ix.Entries = append(ix.Entries[:i], ix.Entries[j:]...)
	return true
}

// RemoveDir deletes every entry below directory dir.
func (ix *Index) RemoveDir(dir string) bool {
	i := ix.search(dir + "/")
	j := i
	for j < len(ix.Entries) && strings.HasPrefix(ix.Entries[j].Path, dir+"/") {
		j++
	}
	ix.Entries = append(ix.Entries[:i], ix.Entries[j:]...)
	return i != j
}

// Add inserts or replaces the stage-0 entry for e.Path. Higher-stage
// (conflict) entries for the path are removed, as are entries that would
// conflict as file versus directory: a file "a" replaces "a/..." and a file
// "a/b" replaces a file "a".
func (ix *Index) Add(e *Entry) {
	ix.Remove(e.Path)
	ix.RemoveDir(e.Path)
	for d := e.Path; ; {
		k := strings.LastIndexByte(d, '/')
		if k < 0 {
			break
		}
		d = d[:k]
		ix.Remove(d)
	}
	i := sort.Search(len(ix.Entries), func(i int) bool { return !Less(ix.Entries[i], e) })
	ix.Entries = append(ix.Entries, nil)
	copy(ix.Entries[i+1:], ix.Entries[i:])
	ix.Entries[i] = e
}

// Paths returns the distinct paths in the index.
func (ix *Index) Paths() []string {
	var out []string
	for _, e := range ix.Entries {
		if len(out) == 0 || out[len(out)-1] != e.Path {
			out = append(out, e.Path)
		}
	}
	return out
}

// Unmerged reports whether any entry has a non-zero stage.
func (ix *Index) Unmerged() bool {
	for _, e := range ix.Entries {
		if e.Stage != 0 {
			return true
		}
	}
	return false
}
