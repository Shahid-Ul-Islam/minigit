package interop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// populate writes an assortment of awkward files into dir.
func populate(t *testing.T, dir string) {
	t.Helper()
	files := map[string]string{
		"README":                "readme\n",
		"empty":                 "",
		"bin.dat":               "\x00\x01\x02binary\xff",
		"a-b":                   "dash\n",
		"a/c":                   "slash\n",
		"a.d":                   "dot\n",
		"a0":                    "zero\n",
		"deep/er/still/f.txt":   "deep\n",
		"with space.txt":        "space\n",
		"quote\"name":           "q\n",
		"ignored.log":           "log\n",
		"build/out.o":           "obj\n",
		"src/keep.log":          "keep\n",
		".gitignore":            "*.log\n!src/keep.log\nbuild/\n",
		"sub/.gitignore":        "*.tmp\n",
		"sub/x.tmp":             "tmp\n",
		"sub/y.txt":             "y\n",
		"unicode-\u00e9t\u00e9": "utf8\n",
	}
	for p, c := range files {
		writeFile(t, dir, p, c)
	}
	os.Chmod(filepath.Join(dir, "README"), 0o755)
	os.Symlink("README", filepath.Join(dir, "link"))
	os.Symlink("../a/c", filepath.Join(dir, "deep", "uplink"))
	os.MkdirAll(filepath.Join(dir, "emptydir"), 0o755)
}

func TestAddAndWriteTreeMatchGit(t *testing.T) {
	h := newH(t)
	g, m := h.pair()
	populate(t, g)
	populate(t, m)
	h.git(g, "add", ".")
	h.mg(m, "add", ".")
	eq(t, "ls-files -s", h.git(g, "ls-files", "-s"), h.mg(m, "ls-files", "-s"))
	eq(t, "git ls-files on minigit index", h.git(g, "ls-files", "-s"), h.git(m, "ls-files", "-s"))
	eq(t, "minigit ls-files on git index", h.git(g, "ls-files", "-s"), h.mg(g, "ls-files", "-s"))
	eq(t, "write-tree", h.git(g, "write-tree"), h.mg(m, "write-tree"))
	tree := strings.TrimSpace(h.mg(m, "write-tree"))
	eq(t, "ls-tree -r -t", h.git(g, "ls-tree", "-r", "-t", tree), h.mg(m, "ls-tree", "-r", "-t", tree))
	h.fsck(m)
	// Git agrees the minigit index matches the work tree.
	eq(t, "git status on minigit repo", h.git(g, "status", "--porcelain"), h.git(m, "status", "--porcelain"))
	h.git(m, "update-index", "--refresh")

	// Modify, delete and add under a sub-directory pathspec, from inside it.
	for _, d := range []string{g, m} {
		writeFile(t, d, "deep/er/still/f.txt", "changed\n")
		writeFile(t, d, "deep/new.txt", "new\n")
		os.Remove(filepath.Join(d, "deep", "uplink"))
		writeFile(t, d, "README", "outside the pathspec\n")
	}
	h.git(filepath.Join(g, "deep"), "add", ".")
	h.mg(filepath.Join(m, "deep"), "add", ".")
	eq(t, "ls-files -s after sub-dir add", h.git(g, "ls-files", "-s"), h.mg(m, "ls-files", "-s"))
	eq(t, "ls-files from sub-dir", h.git(filepath.Join(g, "deep"), "ls-files"), h.mg(filepath.Join(m, "deep"), "ls-files"))

	// add -u stages the README edit but not new files; -A stages everything.
	for _, d := range []string{g, m} {
		writeFile(t, d, "untracked.txt", "u\n")
		os.Remove(filepath.Join(d, "a0"))
	}
	h.git(g, "add", "-u")
	h.mg(m, "add", "-u")
	eq(t, "ls-files -s after add -u", h.git(g, "ls-files", "-s"), h.mg(m, "ls-files", "-s"))
	h.git(g, "add", "-A")
	h.mg(m, "add", "-A")
	eq(t, "ls-files -s after add -A", h.git(g, "ls-files", "-s"), h.mg(m, "ls-files", "-s"))
	// Forcing an ignored file.
	h.fail(m, MG, "add", "ignored.log")
	h.git(g, "add", "-f", "ignored.log")
	h.mg(m, "add", "-f", "ignored.log")
	eq(t, "write-tree after add -f", h.git(g, "write-tree"), h.mg(m, "write-tree"))
	h.fsck(m)

	if e := h.fail(m, MG, "add", "does-not-exist"); !strings.Contains(e, "did not match any files") {
		t.Fatalf("unclear error: %s", e)
	}
	if e := h.fail(m, MG, "add", "../outside"); !strings.Contains(e, "outside repository") {
		t.Fatalf("unclear error: %s", e)
	}
}

func TestExecutableBitChange(t *testing.T) {
	h := newH(t)
	g, m := h.pair()
	same(t, []string{g, m}, "script", "echo hi\n")
	h.git(g, "add", ".")
	h.mg(m, "add", ".")
	for _, d := range []string{g, m} {
		os.Chmod(filepath.Join(d, "script"), 0o755)
	}
	h.git(g, "add", "script")
	h.mg(m, "add", "script")
	eq(t, "ls-files -s", h.git(g, "ls-files", "-s"), h.mg(m, "ls-files", "-s"))
}

func TestRm(t *testing.T) {
	h := newH(t)
	g, m := h.pair()
	for _, d := range []string{g, m} {
		populate(t, d)
	}
	h.git(g, "add", ".")
	h.mg(m, "add", ".")
	h.git(g, "commit", "-q", "-m", "base")
	h.git(m, "commit", "-q", "-m", "base") // minigit's own commit comes later

	eq(t, "rm file", h.git(g, "rm", "a0"), h.mg(m, "rm", "a0"))
	eq(t, "rm -r dir", h.git(g, "rm", "-r", "-q", "deep"), h.mg(m, "rm", "-r", "-q", "deep"))
	eq(t, "rm --cached", h.git(g, "rm", "--cached", "a.d"), h.mg(m, "rm", "--cached", "a.d"))
	eq(t, "ls-files after rm", h.git(g, "ls-files", "-s"), h.mg(m, "ls-files", "-s"))
	for _, p := range []string{"a0", "deep"} {
		if _, err := os.Lstat(filepath.Join(m, p)); !os.IsNotExist(err) {
			t.Fatalf("%s still on disk", p)
		}
	}
	if _, err := os.Stat(filepath.Join(m, "a.d")); err != nil {
		t.Fatal("--cached removed the file")
	}
	// Directory without -r.
	if e := h.fail(m, MG, "rm", "a"); !strings.Contains(e, "recursively without -r") {
		t.Fatalf("unclear error: %s", e)
	}
	// Local modifications and staged changes are protected.
	same(t, []string{g, m}, "README", "edited\n")
	h.fail(g, Git, "rm", "README")
	if e := h.fail(m, MG, "rm", "README"); !strings.Contains(e, "local modifications") {
		t.Fatalf("unclear error: %s", e)
	}
	h.git(g, "add", "README")
	h.mg(m, "add", "README")
	h.fail(g, Git, "rm", "README")
	if e := h.fail(m, MG, "rm", "README"); !strings.Contains(e, "changes staged in the index") {
		t.Fatalf("unclear error: %s", e)
	}
	same(t, []string{g, m}, "README", "edited again\n")
	if e := h.fail(m, MG, "rm", "--cached", "README"); !strings.Contains(e, "different from both") {
		t.Fatalf("unclear error: %s", e)
	}
	h.git(g, "rm", "-q", "-f", "README")
	h.mg(m, "rm", "-q", "-f", "README")
	eq(t, "ls-files after rm -f", h.git(g, "ls-files", "-s"), h.mg(m, "ls-files", "-s"))
	if e := h.fail(m, MG, "rm", "nothing-here"); !strings.Contains(e, "did not match any files") {
		t.Fatalf("unclear error: %s", e)
	}
	h.fsck(m)
}
