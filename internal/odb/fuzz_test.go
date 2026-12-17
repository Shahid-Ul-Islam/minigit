package odb

import (
	"testing"

	"minigit/internal/object"
)

// FuzzLooseObject feeds arbitrary inflated content through the loose
// object reader. Reading must never panic, and any successful read must
// return content that hashes to the requested ID.
func FuzzLooseObject(f *testing.F) {
	f.Add([]byte("blob 6\x00hello\n"))
	f.Add([]byte("tree 0\x00"))
	f.Add([]byte("commit 99999999999999999999\x00"))
	f.Fuzz(func(t *testing.T, raw []byte) {
		s := New(t.TempDir())
		id := object.Hash(object.TypeBlob, []byte("hello\n"))
		writeRaw(t, s, id, raw, true)
		typ, data, err := s.Read(id)
		if err != nil {
			return
		}
		if object.Hash(typ, data) != id {
			t.Fatal("read returned content that does not match its name")
		}
	})
}
