package index

import (
	"bytes"
	"crypto/sha1"
	"os"
	"path/filepath"
	"testing"
)

// FuzzDecode feeds arbitrary bytes, with a valid checksum appended so the
// fuzzer reaches the parser, to Decode. A successful decode must
// re-encode to something that decodes to the same entries.
func FuzzDecode(f *testing.F) {
	for _, name := range []string{"v2-with-tree.index", "v3-intent-to-add.index", "v4.index"} {
		data, err := os.ReadFile(filepath.Join("testdata", name))
		if err == nil {
			f.Add(data[:len(data)-sha1.Size])
		}
	}
	f.Fuzz(func(t *testing.T, body []byte) {
		sum := sha1.Sum(body)
		ix, err := Decode(append(append([]byte{}, body...), sum[:]...))
		if err != nil {
			return
		}
		enc := ix.Encode()
		ix2, err := Decode(enc)
		if err != nil {
			t.Fatalf("re-decode failed: %v", err)
		}
		if len(ix2.Entries) != len(ix.Entries) || !bytes.Equal(ix2.Encode(), enc) {
			t.Fatal("index encoding not stable")
		}
		for i := range ix.Entries {
			a, b := *ix.Entries[i], *ix2.Entries[i]
			if a != b {
				t.Fatalf("entry %d changed: %+v vs %+v", i, a, b)
			}
		}
	})
}
