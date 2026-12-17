package interop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInitIsValidForGit(t *testing.T) {
	h := newH(t)
	_, m := h.pair()
	h.fsck(m)
	if got := h.git(m, "symbolic-ref", "HEAD"); got != "refs/heads/main\n" {
		t.Fatalf("HEAD = %q", got)
	}
	h.git(m, "status")
	if out := h.mg(m, "init"); !strings.HasPrefix(out, "Reinitialized existing Git repository in ") {
		t.Fatalf("reinit: %q", out)
	}
	// Default branch follows init.defaultBranch from the global config.
	f, _ := os.OpenFile(h.path("home", ".gitconfig"), os.O_APPEND|os.O_WRONLY, 0o644)
	f.WriteString("[init]\n\tdefaultBranch = trunk\n")
	f.Close()
	h.mg(h.root, "init", "-q", "d2")
	if got := h.git(h.path("d2"), "symbolic-ref", "HEAD"); got != "refs/heads/trunk\n" {
		t.Fatalf("HEAD = %q", got)
	}
}

func TestHashObjectMatchesGit(t *testing.T) {
	h := newH(t)
	g, m := h.pair()
	contents := map[string]string{
		"empty":   "",
		"text":    "hello\nworld\n",
		"nonl":    "no newline",
		"binary":  "\x00\x01\x02\xff\xfe binary \x00",
		"crlf":    "a\r\nb\r\n",
		"unicode": "héllo wörld ✓\n",
	}
	for name, c := range contents {
		same(t, []string{g, m}, name, c)
		eq(t, "hash-object "+name, h.git(g, "hash-object", "-w", name), h.mg(m, "hash-object", "-w", name))
	}
	// Each tool can read the other's objects.
	for name := range contents {
		id := strings.TrimSpace(h.git(g, "hash-object", name))
		eq(t, "cat-file -p (minigit on git repo)", h.git(g, "cat-file", "-p", id), h.mg(g, "cat-file", "-p", id))
		eq(t, "cat-file -p (git on minigit repo)", h.git(m, "cat-file", "-p", id), h.mg(m, "cat-file", "-p", id))
		eq(t, "cat-file -s", h.git(g, "cat-file", "-s", id), h.mg(g, "cat-file", "-s", id))
	}
	h.fsck(m)
	// Typed hashing validates the content.
	same(t, []string{g, m}, "commit.txt", "tree 4b825dc642cb6eb9a060e54bf8d69288fbee4904\nauthor A <a> 1 +0000\ncommitter A <a> 1 +0000\n\nm\n")
	eq(t, "hash-object -t commit", h.git(g, "hash-object", "-t", "commit", "commit.txt"), h.mg(m, "hash-object", "-t", "commit", "commit.txt"))
	same(t, []string{g, m}, "bad.txt", "not a commit\n")
	h.fail(m, MG, "hash-object", "-t", "commit", "bad.txt")
	r := h.runIn(m, MG, "from stdin\n", "hash-object", "--stdin")
	eq(t, "hash-object --stdin", h.runIn(g, Git, "from stdin\n", "hash-object", "--stdin").out, r.out)
}

// gitRepoWithHistory builds a repository with real git: nested trees, an
// executable, a symlink, two commits, a lightweight and an annotated tag.
func gitRepoWithHistory(h *H) string {
	g := h.path("src")
	h.git(h.root, "init", "-q", "-b", "main", g)
	writeFile(h.t, g, "README", "readme\n")
	writeFile(h.t, g, "src/main.go", "package main\n")
	writeFile(h.t, g, "src/deep/er/file.txt", "deep\n")
	writeFile(h.t, g, "tab\tname", "odd name\n")
	os.Chmod(filepath.Join(g, "README"), 0o755)
	os.Symlink("README", filepath.Join(g, "link"))
	h.git(g, "add", ".")
	h.git(g, "commit", "-q", "-m", "first")
	h.tick()
	writeFile(h.t, g, "README", "readme v2\n")
	h.git(g, "commit", "-q", "-a", "-m", "second\n\nwith a body")
	h.git(g, "tag", "light")
	h.git(g, "tag", "-a", "-m", "annotated", "v1.0", "HEAD~1")
	return g
}

func TestMinigitReadsGitObjects(t *testing.T) {
	h := newH(t)
	g := gitRepoWithHistory(h)
	all := strings.Fields(h.git(g, "rev-list", "--objects", "--all"))
	var ids []string
	for _, f := range all {
		if len(f) == 40 {
			ids = append(ids, f)
		}
	}
	ids = append(ids, strings.TrimSpace(h.git(g, "rev-parse", "v1.0")))
	for _, id := range ids {
		for _, opt := range []string{"-t", "-s", "-p"} {
			eq(t, "cat-file "+opt+" "+id, h.git(g, "cat-file", opt, id), h.mg(g, "cat-file", opt, id))
		}
	}
	for _, rev := range []string{"HEAD", "main", "light", "v1.0", "v1.0^{}", "v1.0^{tree}", "HEAD~1", "HEAD^", "HEAD^{tree}", "main~1^{commit}", "@"} {
		eq(t, "rev-parse "+rev, h.git(g, "rev-parse", rev), h.mg(g, "rev-parse", rev))
	}
	short := strings.TrimSpace(h.git(g, "rev-parse", "--short", "HEAD"))
	eq(t, "rev-parse short", h.git(g, "rev-parse", short), h.mg(g, "rev-parse", short))
	eq(t, "cat-file commit v1.0", h.git(g, "cat-file", "commit", "v1.0"), h.mg(g, "cat-file", "commit", "v1.0"))
}

func TestPackedRepositoryGivesClearError(t *testing.T) {
	h := newH(t)
	g := gitRepoWithHistory(h)
	h.git(g, "gc", "-q")
	// packed-refs is readable, so resolving refs still works...
	eq(t, "rev-parse on packed refs", h.git(g, "rev-parse", "HEAD", "v1.0"), h.mg(g, "rev-parse", "HEAD", "v1.0"))
	// ...but packed objects are reported, not misread.
	errOut := h.fail(g, MG, "cat-file", "-p", "HEAD")
	if !strings.Contains(errOut, "packfiles") || !strings.Contains(errOut, ".pack") {
		t.Fatalf("unclear error: %s", errOut)
	}
}

func TestCorruptObjectError(t *testing.T) {
	h := newH(t)
	g := gitRepoWithHistory(h)
	id := strings.TrimSpace(h.git(g, "rev-parse", "HEAD:README"))
	p := filepath.Join(g, ".git", "objects", id[:2], id[2:])
	os.Chmod(p, 0o644)
	os.WriteFile(p, []byte("garbage"), 0o644)
	if e := h.fail(g, MG, "cat-file", "-p", id); !strings.Contains(e, "corrupt") {
		t.Fatalf("unclear error: %s", e)
	}
	if e := h.fail(g, MG, "cat-file", "-p", "nosuchref"); !strings.Contains(e, "bad revision 'nosuchref'") {
		t.Fatalf("unclear error: %s", e)
	}
	if e := h.fail(g, MG, "cat-file", "-x", "HEAD"); !strings.Contains(e, "usage:") {
		t.Fatalf("unclear error: %s", e)
	}
	if e := h.fail(h.root, MG, "cat-file", "-p", "HEAD"); !strings.Contains(e, "not a git repository") {
		t.Fatalf("unclear error: %s", e)
	}
}

func TestUnsupportedRepositoryFormat(t *testing.T) {
	h := newH(t)
	g := h.path("sha256")
	r := h.runIn(h.root, Git, "", "init", "-q", "--object-format=sha256", g)
	if r.code != 0 {
		t.Skip("git without sha256 support")
	}
	if e := h.fail(g, MG, "rev-parse", "HEAD"); !strings.Contains(e, "objectformat") {
		t.Fatalf("unclear error: %s", e)
	}
}
