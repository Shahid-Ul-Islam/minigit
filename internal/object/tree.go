package object

import (
	"bytes"
	"fmt"
	"sort"
	"strconv"
)

// Mode is a tree entry's file mode.
type Mode uint32

// The file modes Git records in trees.
const (
	ModeDir     Mode = 0o040000
	ModeFile    Mode = 0o100644
	ModeExec    Mode = 0o100755
	ModeSymlink Mode = 0o120000
	ModeGitlink Mode = 0o160000
)

// IsDir reports whether m is the mode of a subtree.
func (m Mode) IsDir() bool { return m&0o170000 == 0o040000 }

// IsRegular reports whether m is a regular (possibly executable) file.
func (m Mode) IsRegular() bool { return m&0o170000 == 0o100000 }

// IsSymlink reports whether m is a symbolic link.
func (m Mode) IsSymlink() bool { return m&0o170000 == 0o120000 }

// IsGitlink reports whether m is a submodule commit reference.
func (m Mode) IsGitlink() bool { return m&0o170000 == 0o160000 }

// ObjectType returns the type of object a tree entry with mode m points to.
func (m Mode) ObjectType() Type {
	switch {
	case m.IsDir():
		return TypeTree
	case m.IsGitlink():
		return TypeCommit
	}
	return TypeBlob
}

// Normalize maps any mode to one of the canonical modes Git writes.
func (m Mode) Normalize() Mode {
	switch {
	case m.IsDir():
		return ModeDir
	case m.IsSymlink():
		return ModeSymlink
	case m.IsGitlink():
		return ModeGitlink
	case m&0o111 != 0:
		return ModeExec
	}
	return ModeFile
}

// String returns the mode as six octal digits, as git cat-file -p shows it.
func (m Mode) String() string { return fmt.Sprintf("%06o", uint32(m)) }

// TreeEntry is one entry of a tree object.
type TreeEntry struct {
	Mode Mode
	Name string
	ID   ID
}

// Tree is a decoded tree object.
type Tree struct {
	Entries []TreeEntry
}

// NameLess reports whether a tree entry named a (a directory if aDir)
// sorts before one named b in Git's tree order, where directory names are
// compared as if they ended in '/'.
func NameLess(a string, aDir bool, b string, bDir bool) bool {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	if c := bytes.Compare([]byte(a[:n]), []byte(b[:n])); c != 0 {
		return c < 0
	}
	var ca, cb byte
	switch {
	case len(a) > n:
		ca = a[n]
	case aDir:
		ca = '/'
	}
	switch {
	case len(b) > n:
		cb = b[n]
	case bDir:
		cb = '/'
	}
	return ca < cb
}

// Sort orders the entries in Git's canonical tree order.
func (t *Tree) Sort() {
	sort.SliceStable(t.Entries, func(i, j int) bool {
		a, b := t.Entries[i], t.Entries[j]
		return NameLess(a.Name, a.Mode.IsDir(), b.Name, b.Mode.IsDir())
	})
}

// Encode returns the canonical byte form of the tree. Entries are written
// in their current order; call Sort first for a canonical tree.
func (t *Tree) Encode() []byte {
	var buf bytes.Buffer
	for _, e := range t.Entries {
		buf.WriteString(strconv.FormatUint(uint64(e.Mode), 8))
		buf.WriteByte(' ')
		buf.WriteString(e.Name)
		buf.WriteByte(0)
		buf.Write(e.ID[:])
	}
	return buf.Bytes()
}

// DecodeTree parses the content of a tree object.
func DecodeTree(data []byte) (*Tree, error) {
	t := &Tree{}
	for len(data) > 0 {
		sp := bytes.IndexByte(data, ' ')
		if sp <= 0 {
			return nil, fmt.Errorf("corrupt tree: malformed mode in entry %d", len(t.Entries))
		}
		mode, err := strconv.ParseUint(string(data[:sp]), 8, 32)
		if err != nil || data[0] == '+' || data[0] == '-' {
			return nil, fmt.Errorf("corrupt tree: bad mode %q", data[:sp])
		}
		data = data[sp+1:]
		nul := bytes.IndexByte(data, 0)
		if nul < 0 {
			return nil, fmt.Errorf("corrupt tree: unterminated entry name")
		}
		name := string(data[:nul])
		if name == "" || bytes.IndexByte(data[:nul], '/') >= 0 {
			return nil, fmt.Errorf("corrupt tree: invalid entry name %q", name)
		}
		data = data[nul+1:]
		if len(data) < IDSize {
			return nil, fmt.Errorf("corrupt tree: truncated object ID for %q", name)
		}
		var id ID
		copy(id[:], data[:IDSize])
		data = data[IDSize:]
		t.Entries = append(t.Entries, TreeEntry{Mode: Mode(mode), Name: name, ID: id})
	}
	return t, nil
}
