package interop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// sameStatus compares status output in several formats, from the root
// and from a sub-directory. Rename detection is off in git because minigit
// does not detect renames.
func (h *H) sameStatus(g, m, what string) {
	h.t.Helper()
	for _, args := range [][]string{
		{"status", "--porcelain", "--no-renames"},
		{"status", "-s", "-b", "--no-renames"},
		{"status", "--porcelain", "-uall", "--no-renames"},
		{"status", "--porcelain", "-uno", "--no-renames"},
	} {
		eq(h.t, what+": "+strings.Join(args, " "), h.git(g, args...), h.mg(m, args...))
	}
	for _, sub := range []string{"dir", "dir/sub"} {
		gs, ms := filepath.Join(g, sub), filepath.Join(m, sub)
		if _, err := os.Stat(gs); err != nil {
			continue
		}
		eq(h.t, what+": status -s in "+sub, h.git(gs, "status", "-s", "--no-renames"), h.mg(ms, "status", "-s", "--no-renames"))
		eq(h.t, what+": porcelain in "+sub, h.git(gs, "status", "--porcelain", "--no-renames"), h.mg(ms, "status", "--porcelain", "--no-renames"))
	}
}

func TestStatusMatchesGit(t *testing.T) {
	h := newH(t)
	g, m := h.pair()
	dirs := []string{g, m}
	h.sameStatus(g, m, "empty repo")
	for _, d := range dirs {
		populate(t, d)
		writeFile(t, d, "dir/sub/tracked", "t\n")
		writeFile(t, d, "dir/other", "o\n")
	}
	h.sameStatus(g, m, "unborn with untracked files")
	h.both(g, m, "add", "README", "a-b", "dir")
	h.sameStatus(g, m, "unborn with staged files")
	h.both(g, m, "add", ".")
	h.both(g, m, "commit", "-q", "-m", "base")
	h.sameStatus(g, m, "clean")

	// Every kind of change, staged and unstaged, plus untracked layouts.
	for _, d := range dirs {
		writeFile(t, d, "README", "unstaged edit\n")
		writeFile(t, d, "a.d", "staged edit\n")
		writeFile(t, d, "a0", "staged then edited\n")
		os.Remove(filepath.Join(d, "empty"))
		os.Chmod(filepath.Join(d, "a-b"), 0o755)
		os.Remove(filepath.Join(d, "link"))
		writeFile(t, d, "link", "symlink became a file\n")
		writeFile(t, d, "dir/new-untracked", "n\n")
		writeFile(t, d, "dir/sub/deeper/untracked", "n\n")
		writeFile(t, d, "wholly/untracked/tree/f", "w\n")
		writeFile(t, d, "only-ignored/x.log", "l\n")
		writeFile(t, d, "new-staged", "s\n")
		writeFile(t, d, "quoted\tname", "q\n")
		writeFile(t, d, "sub/z.tmp", "ignored by sub/.gitignore\n")
	}
	h.both(g, m, "add", "a.d", "a0", "new-staged")
	h.both(g, m, "rm", "-q", "--cached", "bin.dat")
	h.both(g, m, "rm", "-q", "deep/er/still/f.txt")
	for _, d := range dirs {
		writeFile(t, d, "a0", "edited after staging\n")
	}
	h.sameStatus(g, m, "mixed changes")

	// Same-size, same-second edits must still be detected (racy git).
	h.both(g, m, "add", "-A")
	h.both(g, m, "commit", "-q", "-m", "second")
	for _, d := range dirs {
		writeFile(t, d, "a.d", "STAGED EDIT\n")
	}
	h.sameStatus(g, m, "racy same-size edit")

	// Detached HEAD.
	h.both(g, m, "add", "-A")
	h.both(g, m, "commit", "-q", "-m", "third")
	h.both(g, m, "checkout", "-q", "HEAD~1")
	h.sameStatus(g, m, "detached")
}

func TestStatusLongFormat(t *testing.T) {
	h := newH(t)
	_, m := h.pair()
	if out := h.mg(m, "status"); !strings.Contains(out, "No commits yet") || !strings.Contains(out, "nothing to commit") {
		t.Fatalf("unborn status:\n%s", out)
	}
	writeFile(t, m, "a", "a\n")
	writeFile(t, m, "b", "b\n")
	h.mg(m, "add", "a")
	out := h.mg(m, "status")
	for _, want := range []string{"On branch main", "Changes to be committed:", "\tnew file:   a", "Untracked files:", "\tb"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in:\n%s", want, out)
		}
	}
	h.mg(m, "add", "b")
	h.mg(m, "commit", "-q", "-m", "x")
	if out := h.mg(m, "status"); !strings.Contains(out, "nothing to commit, working tree clean") {
		t.Fatalf("clean status:\n%s", out)
	}
}

// TestStatusFileReplacedByDirectory covers a case the random generator
// found: when a tracked file "d" is replaced on disk by a directory "d/",
// git reports only the deletion, not "?? d/", unless -uall is given.
func TestStatusFileReplacedByDirectory(t *testing.T) {
	h := newH(t)
	g, m := h.pair()
	dirs := []string{g, m}
	same(t, dirs, "d", "file\n")
	same(t, dirs, "keep", "k\n")
	h.both(g, m, "add", ".")
	h.both(g, m, "commit", "-q", "-m", "base")
	for _, d := range dirs {
		os.Remove(filepath.Join(d, "d"))
		writeFile(t, d, "d/inside/f", "now a directory\n")
	}
	h.sameStatus(g, m, "file replaced by directory")
}

// TestStatusThroughSymlinkedParents covers cases the random generator
// found: a tracked path whose parent directory was replaced by a symlink
// (to a real directory, or to itself).
func TestStatusThroughSymlinkedParents(t *testing.T) {
	h := newH(t)
	g, m := h.pair()
	dirs := []string{g, m}
	same(t, dirs, "real/f", "f\n")
	same(t, dirs, "linked/f", "f\n")
	same(t, dirs, "loop/f", "f\n")
	h.both(g, m, "add", ".")
	h.both(g, m, "commit", "-q", "-m", "base")
	for _, d := range dirs {
		os.RemoveAll(filepath.Join(d, "linked"))
		os.Symlink("real", filepath.Join(d, "linked")) // linked/f still resolves
		os.RemoveAll(filepath.Join(d, "loop"))
		os.Symlink("loop", filepath.Join(d, "loop")) // loop/f fails with ELOOP
	}
	h.sameStatus(g, m, "symlinked parents")
	eq(t, "diff --name-status", h.git(g, "diff", "--name-status"), h.mg(m, "diff", "--name-status"))
}
