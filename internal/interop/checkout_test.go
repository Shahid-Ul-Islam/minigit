package interop

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// snapshot describes every file, symlink and directory in a work tree
// (outside .git) with its type, permissions and content.
func snapshot(t *testing.T, dir string) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if rel == "." {
			return nil
		}
		if d.Name() == ".git" {
			return filepath.SkipDir
		}
		fi, err := os.Lstat(p)
		if err != nil {
			return err
		}
		switch {
		case fi.Mode()&fs.ModeSymlink != 0:
			target, _ := os.Readlink(p)
			lines = append(lines, fmt.Sprintf("L %s -> %s", rel, target))
		case fi.IsDir():
			lines = append(lines, "D "+rel)
		default:
			data, _ := os.ReadFile(p)
			lines = append(lines, fmt.Sprintf("F %s %v %q", rel, fi.Mode().Perm()&0o100 != 0, data))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// sameState checks that two repositories agree on HEAD, index, work tree
// and (from git's point of view) status.
func (h *H) sameState(g, m, what string) {
	h.t.Helper()
	eq(h.t, what+": HEAD", h.git(g, "rev-parse", "HEAD"), h.git(m, "rev-parse", "HEAD"))
	eq(h.t, what+": symbolic HEAD", h.runIn(g, Git, "", "symbolic-ref", "-q", "HEAD").out,
		h.runIn(m, Git, "", "symbolic-ref", "-q", "HEAD").out)
	eq(h.t, what+": index", h.git(g, "ls-files", "-s"), h.git(m, "ls-files", "-s"))
	eq(h.t, what+": work tree", snapshot(h.t, g), snapshot(h.t, m))
	eq(h.t, what+": git status", h.git(g, "status", "--porcelain"), h.git(m, "status", "--porcelain"))
}

// twoBranches creates the same two-branch history in both repositories;
// "main" and "other" differ in every way checkout has to handle.
func twoBranches(h *H) (g, m string) {
	g, m = h.pair()
	dirs := []string{g, m}
	for _, d := range dirs {
		writeFile(h.t, d, "common", "same everywhere\n")
		writeFile(h.t, d, "modified", "main version\n")
		writeFile(h.t, d, "deleted-on-other", "bye\n")
		writeFile(h.t, d, "becomes-dir", "a file on main\n")
		writeFile(h.t, d, "dir-becomes-file/x", "x\n")
		writeFile(h.t, d, "dir-becomes-file/sub/y", "y\n")
		writeFile(h.t, d, "exec", "#!/bin/sh\n")
		writeFile(h.t, d, "deep/a/b/c", "deep\n")
		os.Symlink("common", filepath.Join(d, "link"))
	}
	h.both(g, m, "add", ".")
	h.both(g, m, "commit", "-q", "-m", "main")
	h.tick()
	h.both(g, m, "checkout", "-q", "-b", "other")
	for _, d := range dirs {
		writeFile(h.t, d, "modified", "other version\n")
		os.Remove(filepath.Join(d, "deleted-on-other"))
		os.Remove(filepath.Join(d, "becomes-dir"))
		writeFile(h.t, d, "becomes-dir/inner", "now a dir\n")
		os.RemoveAll(filepath.Join(d, "dir-becomes-file"))
		writeFile(h.t, d, "dir-becomes-file", "now a file\n")
		os.Chmod(filepath.Join(d, "exec"), 0o755)
		os.Remove(filepath.Join(d, "link"))
		os.Symlink("modified", filepath.Join(d, "link"))
		os.RemoveAll(filepath.Join(d, "deep"))
		writeFile(h.t, d, "added-on-other", "new\n")
	}
	h.both(g, m, "add", "-A")
	h.both(g, m, "commit", "-q", "-m", "other")
	h.tick()
	h.sameState(g, m, "after setup")
	return g, m
}

func TestCheckoutSwitchesLikeGit(t *testing.T) {
	h := newH(t)
	g, m := twoBranches(h)
	for i, target := range []string{"main", "other", "main", "HEAD~0", "other"} {
		h.both(g, m, "checkout", "-q", target)
		h.sameState(g, m, fmt.Sprintf("checkout %s (#%d)", target, i))
	}
	// Detached HEAD at a commit and at a tag, then commit there.
	h.both(g, m, "tag", "-a", "-m", "t", "v1", "main")
	h.both(g, m, "checkout", "-q", "v1")
	h.sameState(g, m, "checkout tag")
	if out := h.mg(m, "branch"); !strings.HasPrefix(out, "* (HEAD detached at ") {
		t.Fatalf("branch while detached: %q", out)
	}
	same(t, []string{g, m}, "detached-file", "d\n")
	h.both(g, m, "add", "detached-file")
	h.both(g, m, "commit", "-q", "-m", "detached commit")
	h.sameState(g, m, "commit on detached HEAD")
	h.both(g, m, "checkout", "-q", "-b", "from-detached")
	h.sameState(g, m, "checkout -b from detached")
	h.both(g, m, "checkout", "-q", "--detach", "other")
	h.sameState(g, m, "checkout --detach")
	h.both(g, m, "checkout", "-q", "-b", "new-from-main", "main")
	h.sameState(g, m, "checkout -b with start point")
	h.fsck(m)
}

func TestCheckoutCarriesAndProtectsLocalChanges(t *testing.T) {
	h := newH(t)
	g, m := twoBranches(h)
	dirs := []string{g, m}
	// A local edit to a file both branches share is carried across.
	same(t, dirs, "common", "locally edited\n")
	h.both(g, m, "checkout", "-q", "main")
	h.sameState(g, m, "carried unstaged change")
	// A staged change to a shared file is carried too.
	h.both(g, m, "add", "common")
	h.both(g, m, "checkout", "-q", "other")
	h.sameState(g, m, "carried staged change")
	h.both(g, m, "commit", "-q", "-m", "commit common")
	h.tick()

	// A local edit to a file that differs between branches blocks the switch.
	same(t, dirs, "modified", "local edit\n")
	h.fail(g, Git, "checkout", "-q", "main")
	if e := h.fail(m, MG, "checkout", "-q", "main"); !strings.Contains(e, "local changes to the following files would be overwritten") ||
		!strings.Contains(e, "\tmodified") {
		t.Fatalf("unclear error: %s", e)
	}
	h.sameState(g, m, "refused switch left everything alone")
	h.both(g, m, "checkout", "-q", "--", "modified")
	h.sameState(g, m, "checkout -- path")

	// An untracked file where the target has a tracked one blocks the switch.
	same(t, dirs, "deleted-on-other", "untracked now\n")
	h.fail(g, Git, "checkout", "-q", "main")
	if e := h.fail(m, MG, "checkout", "-q", "main"); !strings.Contains(e, "untracked working tree files would be overwritten") {
		t.Fatalf("unclear error: %s", e)
	}
	os.Remove(filepath.Join(g, "deleted-on-other"))
	os.Remove(filepath.Join(m, "deleted-on-other"))

	// An untracked file inside a directory that would become a file.
	same(t, dirs, "becomes-dir/untracked", "u\n")
	h.fail(g, Git, "checkout", "-q", "main")
	h.fail(m, MG, "checkout", "-q", "main")
	os.Remove(filepath.Join(g, "becomes-dir", "untracked"))
	os.Remove(filepath.Join(m, "becomes-dir", "untracked"))

	// A locally deleted file that the switch changes is fine.
	os.Remove(filepath.Join(g, "modified"))
	os.Remove(filepath.Join(m, "modified"))
	h.both(g, m, "checkout", "-q", "main")
	h.sameState(g, m, "switch over a deleted file")

	// -f discards local changes.
	same(t, dirs, "modified", "will be discarded\n")
	h.both(g, m, "checkout", "-q", "-f", "other")
	h.sameState(g, m, "checkout -f")

	// Restoring paths from another commit updates index and work tree.
	h.both(g, m, "checkout", "main", "--", "modified", "deep")
	h.sameState(g, m, "checkout <rev> -- paths")
	if e := h.fail(m, MG, "checkout", "--", "no-such-file"); !strings.Contains(e, "did not match any file") {
		t.Fatalf("unclear error: %s", e)
	}
	if e := h.fail(m, MG, "checkout", "no-such-branch"); !strings.Contains(e, "bad revision") {
		t.Fatalf("unclear error: %s", e)
	}
	h.fsck(m)
}

func TestCheckoutReadsGitRepository(t *testing.T) {
	h := newH(t)
	g := mergeHistory(h, false)
	clone := h.path("copy")
	h.git(h.root, "clone", "-q", "--no-local", g, clone)
	// The clone is packed; minigit reports that instead of misreading it.
	if e := h.fail(clone, MG, "checkout", "-q", "origin/topic~1"); !strings.Contains(e, "packfiles") {
		t.Fatalf("unclear error: %s", e)
	}
	// On the loose original, minigit can walk the history git made.
	for _, rev := range []string{"topic", "other", "v1", "main"} {
		h.mg(g, "checkout", "-q", rev)
		eq(t, "HEAD after checkout "+rev, h.git(g, "rev-parse", rev+"^{commit}"), h.git(g, "rev-parse", "HEAD"))
		if st := h.git(g, "status", "--porcelain"); st != "" {
			t.Fatalf("git sees changes after minigit checkout %s:\n%s", rev, st)
		}
	}
	h.fsck(g)
}

// TestCheckoutReplacesDirectoryOfEmptyDirs covers a case the random
// generator found: a tracked directory becomes a file on the target
// branch, and the work tree still holds empty sub-directories inside it.
func TestCheckoutReplacesDirectoryOfEmptyDirs(t *testing.T) {
	h := newH(t)
	g, m := h.pair()
	dirs := []string{g, m}
	same(t, dirs, "x", "file\n")
	h.both(g, m, "add", ".")
	h.both(g, m, "commit", "-q", "-m", "x is a file")
	h.both(g, m, "checkout", "-q", "-b", "dir")
	for _, d := range dirs {
		os.Remove(filepath.Join(d, "x"))
		writeFile(t, d, "x/sub/f", "now a directory\n")
	}
	h.both(g, m, "add", "-A")
	h.both(g, m, "commit", "-q", "-m", "x is a directory")
	for _, d := range dirs {
		os.MkdirAll(filepath.Join(d, "x", "empty", "nested"), 0o755)
	}
	h.both(g, m, "checkout", "-q", "main")
	h.sameState(g, m, "directory with empty sub-directories replaced by a file")
	// Real files inside the directory still block the switch.
	h.both(g, m, "checkout", "-q", "dir")
	same(t, dirs, "x/untracked", "keep me\n")
	h.fail(g, Git, "checkout", "-q", "main")
	h.fail(m, MG, "checkout", "-q", "main")
}
