package interop

import (
	"fmt"
	"strings"
	"testing"
)

// mergeHistory builds, with git, a repository whose history has branches,
// merges and commits sharing timestamps, to exercise log ordering.
func mergeHistory(h *H, tiedDates bool) string {
	g := h.path(fmt.Sprintf("hist-%v", tiedDates))
	h.git(h.root, "init", "-q", "-b", "main", g)
	commit := func(file, msg string) {
		writeFile(h.t, g, file, msg+"\n")
		h.git(g, "add", file)
		h.git(g, "commit", "-q", "-m", msg)
		if !tiedDates {
			h.tick()
		}
	}
	commit("a", "root")
	commit("a", "main 1")
	h.git(g, "branch", "topic")
	h.git(g, "branch", "other")
	commit("a", "main 2")
	h.git(g, "checkout", "-q", "topic")
	commit("t", "topic 1")
	commit("t", "topic 2")
	h.git(g, "checkout", "-q", "other")
	commit("o", "other 1")
	h.git(g, "checkout", "-q", "main")
	h.git(g, "merge", "-q", "--no-ff", "-m", "merge topic", "topic")
	h.tick()
	h.git(g, "merge", "-q", "--no-ff", "-m", "merge other\n\nwith a body\n\n  indented", "other")
	h.tick()
	commit("a", "after merges")
	h.git(g, "tag", "-a", "-m", "release", "v1", "HEAD~1")
	h.git(g, "tag", "light", "topic")
	return g
}

func TestLogMatchesGit(t *testing.T) {
	h := newH(t)
	for _, tied := range []bool{false, true} {
		g := mergeHistory(h, tied)
		cases := [][]string{
			{"log"},
			{"log", "--oneline"},
			{"log", "-3"},
			{"log", "-n", "2", "topic"},
			{"log", "--oneline", "topic", "other"},
			{"log", "--oneline", "main..topic"},
			{"log", "--oneline", "topic..main"},
			{"log", "--oneline", "^other", "main"},
			{"log", "--format=%H %T %P|%an|%ae|%ad|%at|%cn|%ce|%cd|%ct|%s|%h %t %p"},
			{"log", "--format=%s%n%b--"},
			{"log", "--pretty=short"},
			{"log", "--pretty=full"},
			{"log", "--pretty=raw"},
			{"log", "v1"},
			{"log", "--oneline", "light"},
			{"log", "--oneline", "HEAD~2"},
		}
		for _, c := range cases {
			eq(t, fmt.Sprintf("%v (tied=%v)", c, tied), h.git(g, c...), h.mg(g, c...))
		}
	}
}

func TestBranchAndTagMatchGit(t *testing.T) {
	h := newH(t)
	g, m := h.pair()
	for i := 0; i < 3; i++ {
		same(t, []string{g, m}, "f", strings.Repeat("v", i+1))
		h.both(g, m, "add", "f")
		h.both(g, m, "commit", "-q", "-m", fmt.Sprintf("c%d", i))
		h.tick()
	}
	h.both(g, m, "branch", "feature")
	h.both(g, m, "branch", "old", "HEAD~2")
	h.both(g, m, "branch", "nested/name", "HEAD^")
	eq(t, "branch", h.git(g, "branch"), h.mg(m, "branch"))
	eq(t, "branch --show-current", h.git(g, "branch", "--show-current"), h.mg(m, "branch", "--show-current"))
	eq(t, "branch list pattern", h.git(g, "branch", "--list", "n*"), h.mg(m, "branch", "--list", "n*"))
	if e := h.fail(m, MG, "branch", "feature"); !strings.Contains(e, "already exists") {
		t.Fatalf("unclear error: %s", e)
	}
	if e := h.fail(m, MG, "branch", "bad..name"); !strings.Contains(e, "not a valid branch name") {
		t.Fatalf("unclear error: %s", e)
	}
	if e := h.fail(m, MG, "branch", "x", "nosuchrev"); !strings.Contains(e, "bad revision") {
		t.Fatalf("unclear error: %s", e)
	}
	h.both(g, m, "branch", "-f", "feature", "HEAD~1")
	h.both(g, m, "branch", "-m", "feature", "renamed")
	eq(t, "branch after rename", h.git(g, "branch"), h.mg(m, "branch"))
	eq(t, "renamed ref", h.git(g, "rev-parse", "renamed"), h.mg(m, "rev-parse", "renamed"))
	eq(t, "branch -d", h.git(g, "branch", "-d", "old"), h.mg(m, "branch", "-d", "old"))
	if e := h.fail(m, MG, "branch", "-d", "main"); !strings.Contains(e, "cannot delete branch 'main'") {
		t.Fatalf("unclear error: %s", e)
	}

	// Tags: lightweight, annotated (message cleaned like git), on a tree, deleted.
	h.both(g, m, "tag", "light")
	h.both(g, m, "tag", "-a", "-m", "release one\n\n# comment dropped\n  ", "v1", "HEAD~1")
	h.both(g, m, "tag", "-m", "implies -a", "v2")
	h.both(g, m, "tag", "-a", "-m", "", "empty-msg")
	h.both(g, m, "tag", "-a", "-m", "tag a tree", "treetag", "HEAD^{tree}")
	h.both(g, m, "tag", "-a", "-m", "tag a tag", "tagtag", "v1")
	for _, tg := range []string{"light", "v1", "v2", "empty-msg", "treetag", "tagtag", "v1^{}", "tagtag^{}"} {
		eq(t, "tag "+tg, h.git(g, "rev-parse", tg), h.mg(m, "rev-parse", tg))
	}
	eq(t, "tag list", h.git(g, "tag"), h.mg(m, "tag"))
	eq(t, "tag list pattern", h.git(g, "tag", "-l", "v*"), h.mg(m, "tag", "-l", "v*"))
	if e := h.fail(m, MG, "tag", "v1"); !strings.Contains(e, "already exists") {
		t.Fatalf("unclear error: %s", e)
	}
	h.tick()
	h.both(g, m, "tag", "-f", "-a", "-m", "moved", "v1")
	eq(t, "forced tag", h.git(g, "rev-parse", "v1"), h.mg(m, "rev-parse", "v1"))
	eq(t, "tag -d", h.git(g, "tag", "-d", "light"), h.mg(m, "tag", "-d", "light"))
	eq(t, "tag list after delete", h.git(g, "tag"), h.mg(m, "tag"))
	h.fsck(m)
	eq(t, "git log --decorate on minigit repo",
		h.git(g, "log", "--oneline", "--decorate", "--all"), h.git(m, "log", "--oneline", "--decorate", "--all"))
}

func TestBranchDeleteUnmerged(t *testing.T) {
	h := newH(t)
	g := mergeHistory(h, false)
	h.git(g, "branch", "-q", "side", "HEAD~1")
	h.git(g, "checkout", "-q", "side")
	writeFile(t, g, "side", "s\n")
	h.git(g, "add", "side")
	h.git(g, "commit", "-q", "-m", "side only")
	h.git(g, "checkout", "-q", "main")
	if e := h.fail(g, MG, "branch", "-d", "side"); !strings.Contains(e, "not fully merged") {
		t.Fatalf("unclear error: %s", e)
	}
	h.mg(g, "branch", "-D", "side")
	if h.runIn(g, Git, "", "rev-parse", "--verify", "-q", "side").code == 0 {
		t.Fatal("branch not deleted")
	}
	// Deleting a packed branch rewrites packed-refs in a form git accepts.
	h.git(g, "pack-refs", "--all")
	h.mg(g, "branch", "-d", "topic")
	h.git(g, "show-ref")
	if strings.Contains(h.git(g, "show-ref"), "refs/heads/topic") {
		t.Fatal("packed branch not deleted")
	}
	h.fsck(g)
}
