package repo

import (
	"os"
	"path/filepath"
	"testing"

	"minigit/internal/index"
	"minigit/internal/object"
)

func newTestRepo(t *testing.T) *Repo {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", "")
	dir := t.TempDir()
	if _, _, err := Init(dir, "main"); err != nil {
		t.Fatal(err)
	}
	r, err := Discover(dir)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestWriteTreeMatchesGit(t *testing.T) {
	r := newTestRepo(t)
	ix := index.New()
	add := func(p string, mode object.Mode, content string) {
		id, err := r.Objects.Write(object.TypeBlob, []byte(content))
		if err != nil {
			t.Fatal(err)
		}
		ix.Add(&index.Entry{Path: p, Mode: mode, ID: id})
	}
	add("link", object.ModeSymlink, "hello")
	add("hello", object.ModeExec, "hello\n")
	add("d/f", object.ModeFile, "x")
	id, err := r.WriteTree(ix)
	if err != nil {
		t.Fatal(err)
	}
	// Same tree as git write-tree produced for these files.
	if id.String() != "d6e9ce747aa42af62ff284149b0bd30acb24067a" {
		t.Fatalf("tree %s", id)
	}
	flat, err := r.FlattenTree(id)
	if err != nil || len(flat) != 3 || flat[0].Path != "d/f" || flat[2].Path != "link" {
		t.Fatalf("%v %v", flat, err)
	}
	empty, _ := r.WriteTree(index.New())
	if empty.String() != "4b825dc642cb6eb9a060e54bf8d69288fbee4904" {
		t.Fatal(empty)
	}
}

func TestWriteTreeOrdering(t *testing.T) {
	// Paths whose index order and naive name order disagree with tree order.
	r := newTestRepo(t)
	ix := index.New()
	id, _ := r.Objects.Write(object.TypeBlob, nil)
	for _, p := range []string{"a-b", "a/c", "a.d", "a0", "ab/c", "a"} {
		ix.Add(&index.Entry{Path: p, Mode: object.ModeFile, ID: id})
	}
	root, err := r.WriteTree(ix)
	if err != nil {
		t.Fatal(err)
	}
	tr, _ := r.ReadTree(root)
	var names []string
	for _, e := range tr.Entries {
		names = append(names, e.Name)
	}
	// Adding the file "a" last replaced the directory entry "a/c".
	want := []string{"a", "a-b", "a.d", "a0", "ab"}
	if len(names) != len(want) {
		t.Fatalf("%v", names)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("%v, want %v", names, want)
		}
	}
}

func TestStageAndClean(t *testing.T) {
	r := newTestRepo(t)
	p := filepath.Join(r.WorkTree, "f")
	os.WriteFile(p, []byte("one\n"), 0o644)
	if err := r.Add([]string{""}, AddOptions{}); err != nil {
		t.Fatal(err)
	}
	ix, _ := r.LoadIndex()
	e := ix.Get("f")
	if e == nil || e.ID != object.Hash(object.TypeBlob, []byte("one\n")) {
		t.Fatalf("%+v", e)
	}
	fi, _ := os.Lstat(p)
	sec, nsec := r.IndexStamp()
	if ok, _ := r.EntryClean(e, fi, sec, nsec); !ok {
		t.Fatal("fresh entry not clean")
	}
	// Same size, same second: content comparison must catch it.
	os.WriteFile(p, []byte("two\n"), 0o644)
	fi, _ = os.Lstat(p)
	if ok, _ := r.EntryClean(e, fi, sec, nsec); ok {
		t.Fatal("modified file reported clean")
	}
	if err := r.Add([]string{"nope"}, AddOptions{}); err == nil {
		t.Fatal("missing pathspec accepted")
	}
}
