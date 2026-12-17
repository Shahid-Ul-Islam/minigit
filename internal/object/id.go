// Package object implements Git's object model: object IDs and the
// byte-exact encoding of blobs, trees, commits and annotated tags.
package object

import (
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"hash"
	"strconv"
)

// IDSize is the length in bytes of a SHA-1 object ID.
const IDSize = 20

// ID is a SHA-1 object name.
type ID [IDSize]byte

// ZeroID is the all-zero object ID, used by Git to mean "no object".
var ZeroID ID

// String returns the 40-character lowercase hex form of the ID.
func (id ID) String() string { return hex.EncodeToString(id[:]) }

// Short returns the first n hex characters of the ID.
func (id ID) Short(n int) string {
	s := id.String()
	if n < len(s) {
		return s[:n]
	}
	return s
}

// IsZero reports whether id is the zero ID.
func (id ID) IsZero() bool { return id == ZeroID }

// ParseID parses a full 40-character hex object name.
func ParseID(s string) (ID, error) {
	var id ID
	if len(s) != 2*IDSize {
		return id, fmt.Errorf("invalid object name %q: want %d hex digits", s, 2*IDSize)
	}
	if _, err := hex.Decode(id[:], []byte(s)); err != nil {
		return id, fmt.Errorf("invalid object name %q: not hexadecimal", s)
	}
	return id, nil
}

// IsHex reports whether s consists only of lowercase or uppercase hex digits.
func IsHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !('0' <= c && c <= '9' || 'a' <= c && c <= 'f' || 'A' <= c && c <= 'F') {
			return false
		}
	}
	return true
}

// Type is a Git object type.
type Type int

// The object types stored in a Git object database.
const (
	TypeInvalid Type = iota
	TypeBlob
	TypeTree
	TypeCommit
	TypeTag
)

func (t Type) String() string {
	switch t {
	case TypeBlob:
		return "blob"
	case TypeTree:
		return "tree"
	case TypeCommit:
		return "commit"
	case TypeTag:
		return "tag"
	}
	return "invalid"
}

// ParseType parses an object type name such as "blob".
func ParseType(s string) (Type, error) {
	switch s {
	case "blob":
		return TypeBlob, nil
	case "tree":
		return TypeTree, nil
	case "commit":
		return TypeCommit, nil
	case "tag":
		return TypeTag, nil
	}
	return TypeInvalid, fmt.Errorf("invalid object type %q", s)
}

// Header returns the "<type> <size>\x00" header that precedes an object's
// content in its hashed and stored form.
func Header(t Type, size int) []byte {
	b := make([]byte, 0, 16)
	b = append(b, t.String()...)
	b = append(b, ' ')
	b = strconv.AppendInt(b, int64(size), 10)
	return append(b, 0)
}

// Hasher returns a SHA-1 hash already fed with the object header.
func Hasher(t Type, size int) hash.Hash {
	h := sha1.New()
	h.Write(Header(t, size))
	return h
}

// Hash computes the object ID of content of type t.
func Hash(t Type, content []byte) ID {
	h := Hasher(t, len(content))
	h.Write(content)
	var id ID
	h.Sum(id[:0])
	return id
}
