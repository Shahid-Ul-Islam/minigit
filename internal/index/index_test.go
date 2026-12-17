package index

import (
	"bytes"
	"crypto/sha1"
	"os"
	"path/filepath"
	"testing"

	"minigit/internal/object"
)

type want struct {
	mode object.Mode
	id   string
	path string
}

// The testdata indexes were written by git 2.54 (see the file names).
var gitEntries = []want{
	{object.ModeFile, "0cfbf08886fca9a91cb753ec8734c84fcbe52c9f", "a.txt"},
	{object.ModeFile, "d00491fd7e5bb6fa28c517a0bb32b8b506539d4d", "a/b/one"},
	{object.ModeExec, "1a2485251c33a70432394c93fb89330ef214bfc9", "run.sh"},
	{object.ModeFile, "00750edc07d6415dcc07ae0351e9397b0222b7ba", "z"},
	{object.ModeSymlink, "fa7af8bf5fdd704f73beb3adc5612682a98e1af5", "zlink"},
}

func load(t *testing.T, name string) ([]byte, *Index) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	ix, err := Decode(data)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return data, ix
}

func checkEntries(t *testing.T, ix *Index, ws []want) {
	t.Helper()
	if len(ix.Entries) != len(ws) {
		t.Fatalf("got %d entries, want %d", len(ix.Entries), len(ws))
	}
	for i, w := range ws {
		e := ix.Entries[i]
		if e.Mode != w.mode || e.ID.String() != w.id || e.Path != w.path || e.Stage != 0 {
			t.Errorf("entry %d = %o %s %s, want %o %s %s", i, e.Mode, e.ID, e.Path, w.mode, w.id, w.path)
		}
	}
}

func TestReadGitV2AndReencode(t *testing.T) {
	data, ix := load(t, "v2-with-tree.index")
	if ix.Version != 2 {
		t.Fatal(ix.Version)
	}
	checkEntries(t, ix, gitEntries)
	if ix.Entries[0].MTimeSec == 0 || ix.Entries[0].Ino == 0 {
		t.Fatal("stat data not decoded")
	}
	// Re-encoding drops the TREE extension but must reproduce git's entry
	// bytes exactly.
	enc := ix.Encode()
	treeAt := bytes.Index(data, []byte("TREE"))
	if treeAt < 0 {
		t.Fatal("testdata lacks TREE extension")
	}
	body := data[:treeAt]
	sum := sha1.Sum(body)
	if !bytes.Equal(enc, append(append([]byte{}, body...), sum[:]...)) {
		t.Fatal("re-encoded index differs from git's entries")
	}
}

func TestReadGitV3IntentToAdd(t *testing.T) {
	_, ix := load(t, "v3-intent-to-add.index")
	if ix.Version != 3 {
		t.Fatal(ix.Version)
	}
	e := ix.Get("newfile")
	if e == nil || e.ExtFlags&ExtIntentToAdd == 0 {
		t.Fatalf("intent-to-add flag missing: %+v", e)
	}
	ix2, err := Decode(ix.Encode())
	if err != nil || ix2.Version != 3 || ix2.Get("newfile").ExtFlags != e.ExtFlags {
		t.Fatalf("v3 round trip: %v", err)
	}
}

func TestReadGitV4(t *testing.T) {
	_, ix := load(t, "v4.index")
	if ix.Version != 4 {
		t.Fatal(ix.Version)
	}
	ws := append([]want{}, gitEntries[:2]...)
	ws = append(ws, want{object.ModeFile, "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391", "newfile"})
	ws = append(ws, gitEntries[2:]...)
	checkEntries(t, ix, ws)
	// minigit writes it back as version 3 (intent-to-add needs extended flags).
	ix2, err := Decode(ix.Encode())
	if err != nil || ix2.Version != 3 {
		t.Fatal(err)
	}
	checkEntries(t, ix2, ws)
}

func TestAddRemoveOrdering(t *testing.T) {
	ix := New()
	id := object.Hash(object.TypeBlob, nil)
	for _, p := range []string{"b", "a/x", "a.c", "a/y", "c/d/e"} {
		ix.Add(&Entry{Mode: object.ModeFile, ID: id, Path: p})
	}
	got := ix.Paths()
	exp := []string{"a.c", "a/x", "a/y", "b", "c/d/e"}
	if len(got) != len(exp) {
		t.Fatal(got)
	}
	for i := range exp {
		if got[i] != exp[i] {
			t.Fatalf("order %v", got)
		}
	}
	// A file "a" replaces the directory a/; a file "c/d/e/f" replaces file "c/d/e".
	ix.Add(&Entry{Mode: object.ModeFile, ID: id, Path: "a"})
	ix.Add(&Entry{Mode: object.ModeFile, ID: id, Path: "c/d/e/f"})
	if ix.HasDir("a") || ix.Get("a") == nil || ix.Get("c/d/e") != nil || ix.Get("c/d/e/f") == nil {
		t.Fatal(ix.Paths())
	}
	if !ix.Remove("b") || ix.Remove("b") {
		t.Fatal("remove")
	}
	ix2, err := Decode(ix.Encode())
	if err != nil {
		t.Fatal(err)
	}
	if len(ix2.Entries) != len(ix.Entries) {
		t.Fatal("round trip")
	}
}

func TestLongPath(t *testing.T) {
	ix := New()
	long := string(bytes.Repeat([]byte("d/"), 2100)) + "f"
	ix.Add(&Entry{Mode: object.ModeFile, Path: long})
	ix2, err := Decode(ix.Encode())
	if err != nil || ix2.Entries[0].Path != long {
		t.Fatal(err)
	}
}

func TestCorrupt(t *testing.T) {
	data, _ := load(t, "v2-with-tree.index")
	flip := append([]byte{}, data...)
	flip[20] ^= 1
	if _, err := Decode(flip); err == nil {
		t.Fatal("bad checksum accepted")
	}
	for _, b := range [][]byte{nil, []byte("DIRX"), append([]byte("DIRC\x00\x00\x00\x07\x00\x00\x00\x00"), make([]byte, 20)...)} {
		if _, err := Decode(b); err == nil {
			t.Fatalf("Decode(%q) accepted", b)
		}
	}
	// A required (lowercase) extension is refused with a clear message.
	ix := New()
	enc := ix.Encode()
	body := append(enc[:len(enc)-20:len(enc)-20], []byte("link\x00\x00\x00\x00")...)
	sum := sha1.Sum(body)
	if _, err := Decode(append(body, sum[:]...)); err == nil || !bytes.Contains([]byte(err.Error()), []byte("split-index")) {
		t.Fatal(err)
	}
}

func TestCheckPath(t *testing.T) {
	for _, p := range []string{"", "/a", "a/", "a//b", "./a", "a/../b", ".git/config", "x/.GIT/y"} {
		if CheckPath(p) == nil {
			t.Errorf("%q accepted", p)
		}
	}
	for _, p := range []string{"a", "a/b", ".gitignore", "a/.git2/b", "..a"} {
		if err := CheckPath(p); err != nil {
			t.Errorf("%q rejected: %v", p, err)
		}
	}
}
