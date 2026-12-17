package refs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"minigit/internal/object"
)

var (
	idA = object.Hash(object.TypeBlob, []byte("a"))
	idB = object.Hash(object.TypeBlob, []byte("b"))
	idC = object.Hash(object.TypeBlob, []byte("c"))
)

func TestLooseAndSymbolic(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	if err := s.SetSymbolic("HEAD", "refs/heads/main"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Resolve("HEAD"); !IsNotFound(err) {
		t.Fatalf("unborn HEAD: %v", err)
	}
	if f, _ := s.Follow("HEAD"); f != "refs/heads/main" {
		t.Fatal(f)
	}
	if err := s.UpdateThrough("HEAD", idA); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "refs", "heads", "main"))
	if string(data) != idA.String()+"\n" {
		t.Fatalf("%q", data)
	}
	if id, err := s.Resolve("HEAD"); err != nil || id != idA {
		t.Fatal(id, err)
	}
	if err := s.Update("refs/heads/main/sub", idB); err == nil {
		t.Fatal("D/F conflict accepted")
	}
	if err := s.Update("refs/heads/a..b", idB); err == nil {
		t.Fatal("bad name accepted")
	}
	if err := s.Delete("refs/heads/main"); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("refs/heads/main"); !IsNotFound(err) {
		t.Fatal(err)
	}
}

func TestPackedRefs(t *testing.T) {
	dir := t.TempDir()
	s := New(dir)
	packed := "# pack-refs with: peeled fully-peeled sorted \n" +
		idA.String() + " refs/heads/main\n" +
		idB.String() + " refs/tags/v1\n" +
		"^" + idC.String() + "\n"
	os.WriteFile(filepath.Join(dir, "packed-refs"), []byte(packed), 0o644)
	if id, err := s.Resolve("refs/tags/v1"); err != nil || id != idB {
		t.Fatal(id, err)
	}
	r, _ := s.Read("refs/tags/v1")
	if r.Peeled != idC {
		t.Fatal("peeled")
	}
	// A loose ref shadows the packed one.
	s.Update("refs/heads/main", idC)
	all, err := s.List("refs/")
	if err != nil || len(all) != 2 || all[0].ID != idC {
		t.Fatal(all, err)
	}
	// Deleting a packed ref rewrites packed-refs and keeps the others.
	if err := s.Delete("refs/tags/v1"); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(filepath.Join(dir, "packed-refs"))
	if strings.Contains(string(data), "v1") || !strings.Contains(string(data), "refs/heads/main") {
		t.Fatalf("%s", data)
	}
}

func TestCheckName(t *testing.T) {
	good := []string{"refs/heads/main", "refs/tags/v1.0", "refs/heads/feature/x-y_z", "HEAD"}
	bad := []string{"", "@", "refs/heads/", "refs/heads/a..b", "refs/heads/.x", "refs/heads/x.lock",
		"refs/heads/a b", "refs/heads/a~1", "refs/heads/a^", "refs/heads/a:b", "refs/heads/a@{1}", "refs//x", "refs/x."}
	for _, n := range good {
		if err := CheckName(n); err != nil {
			t.Errorf("%q rejected: %v", n, err)
		}
	}
	for _, n := range bad {
		if CheckName(n) == nil {
			t.Errorf("%q accepted", n)
		}
	}
}

func TestCorruptRef(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "refs", "heads"), 0o755)
	os.WriteFile(filepath.Join(dir, "refs", "heads", "bad"), []byte("nonsense\n"), 0o644)
	if _, err := New(dir).Resolve("refs/heads/bad"); err == nil || !strings.Contains(err.Error(), "corrupt") {
		t.Fatal(err)
	}
}

func FuzzParsePacked(f *testing.F) {
	f.Add([]byte("# pack-refs with: peeled \n" + idA.String() + " refs/heads/main\n^" + idB.String() + "\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		rs, err := ParsePacked(data)
		if err != nil {
			return
		}
		for _, r := range rs {
			if CheckName(r.Name) != nil {
				t.Fatalf("invalid name %q accepted", r.Name)
			}
		}
	})
}
