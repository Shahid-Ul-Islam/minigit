package odb

import (
	"bytes"
	"compress/zlib"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minigit/internal/object"
)

func TestWriteRead(t *testing.T) {
	s := New(t.TempDir())
	id, err := s.Write(object.TypeBlob, []byte("hello\n"))
	if err != nil {
		t.Fatal(err)
	}
	if id.String() != "ce013625030ba8dba906f756967f9e9ca394464a" {
		t.Fatal(id)
	}
	if _, err := s.Write(object.TypeBlob, []byte("hello\n")); err != nil {
		t.Fatalf("rewrite: %v", err)
	}
	typ, data, err := s.Read(id)
	if err != nil || typ != object.TypeBlob || string(data) != "hello\n" {
		t.Fatalf("read %v %q %v", typ, data, err)
	}
	typ, size, err := s.Stat(id)
	if err != nil || typ != object.TypeBlob || size != 6 {
		t.Fatalf("stat %v %v %v", typ, size, err)
	}
	fi, _ := os.Stat(s.Path(id))
	if fi.Mode().Perm() != 0o444 {
		t.Fatalf("mode %v", fi.Mode())
	}
	// Raw file inflates to the exact git loose format.
	raw, _ := os.ReadFile(s.Path(id))
	zr, _ := zlib.NewReader(bytes.NewReader(raw))
	var buf bytes.Buffer
	buf.ReadFrom(zr)
	if buf.String() != "blob 6\x00hello\n" {
		t.Fatalf("raw %q", buf.String())
	}
	ids, _ := s.FindPrefix("ce01")
	if len(ids) != 1 || ids[0] != id {
		t.Fatal(ids)
	}
	all, _ := s.All()
	if len(all) != 1 {
		t.Fatal(all)
	}
}

func writeRaw(t *testing.T, s *Store, id object.ID, content []byte, compress bool) {
	t.Helper()
	p := s.Path(id)
	os.MkdirAll(filepath.Dir(p), 0o755)
	if compress {
		var buf bytes.Buffer
		zw := zlib.NewWriter(&buf)
		zw.Write(content)
		zw.Close()
		content = buf.Bytes()
	}
	if err := os.WriteFile(p, content, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCorrupt(t *testing.T) {
	s := New(t.TempDir())
	id := object.Hash(object.TypeBlob, []byte("hello\n"))
	cases := []struct {
		raw      string
		compress bool
		want     string
	}{
		{"not zlib", false, "bad zlib"},
		{"blob 6\x00hellO\n", true, "hashes to"},
		{"blob 9\x00hello\n", true, "shorter"},
		{"blob 2\x00hello\n", true, "longer"},
		{"blub 6\x00hello\n", true, "unknown object type"},
		{"blob x\x00hello\n", true, "bad object size"},
		{"blob 6", true, "truncated header"},
	}
	for _, c := range cases {
		writeRaw(t, s, id, []byte(c.raw), c.compress)
		_, _, err := s.Read(id)
		if err == nil || !strings.Contains(err.Error(), c.want) || !strings.Contains(err.Error(), "corrupt") {
			t.Errorf("%q: got %v, want %q", c.raw, err, c.want)
		}
	}
}

func TestMissingWithPacks(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	id := object.Hash(object.TypeBlob, nil)
	_, _, err := s.Read(id)
	if !IsNotFound(err) || strings.Contains(err.Error(), "pack") {
		t.Fatalf("plain missing: %v", err)
	}
	os.MkdirAll(filepath.Join(dir, "pack"), 0o755)
	os.WriteFile(filepath.Join(dir, "pack", "pack-abc.pack"), []byte("PACK"), 0o644)
	_, _, err = s.Read(id)
	if !IsNotFound(err) || !strings.Contains(err.Error(), "packfiles (pack/pack-abc.pack)") {
		t.Fatalf("packed missing: %v", err)
	}
}
