package interop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// both runs the same command in the git repo with git and in the minigit
// repo with minigit, requiring both to succeed.
func (h *H) both(g, m string, args ...string) (string, string) {
	h.t.Helper()
	return h.git(g, args...), h.mg(m, args...)
}

func (h *H) sameHead(g, m string) {
	h.t.Helper()
	eq(h.t, "HEAD", h.git(g, "rev-parse", "HEAD"), h.mg(m, "rev-parse", "HEAD"))
	eq(h.t, "HEAD (read by git)", h.git(g, "rev-parse", "HEAD"), h.git(m, "rev-parse", "HEAD"))
}

func TestCommitHashesMatchGit(t *testing.T) {
	h := newH(t)
	g, m := h.pair()
	populate(t, g)
	populate(t, m)
	h.both(g, m, "add", ".")
	h.both(g, m, "commit", "-q", "-m", "initial commit")
	h.sameHead(g, m)
	gitFirst := h.git(g, "log", "-1", "--format=%H")
	if !strings.Contains(h.mg(m, "rev-parse", "main"), strings.TrimSpace(gitFirst)) {
		t.Fatal("branch not advanced")
	}

	messages := [][]string{
		{"-m", "  leading and trailing spaces  \n\n\n\nbody line   \n\n"},
		{"-m", "first paragraph", "-m", "second paragraph"},
		{"-m", "# not a comment with -m\nsecond"},
		{"--cleanup=strip", "-m", "# dropped comment\nkept"},
		{"--cleanup=verbatim", "-m", "verbatim  \n\n\n"},
		{"-m", "unicode: héllo ✓ — 漢字"},
	}
	for i, msg := range messages {
		h.tick()
		same(t, []string{g, m}, "README", strings.Repeat("x", i+1)+"\n")
		h.both(g, m, "add", "README")
		h.both(g, m, append([]string{"commit", "-q"}, msg...)...)
		h.sameHead(g, m)
	}

	// -F from a file and from stdin.
	h.tick()
	same(t, []string{g, m}, "msg.txt", "from a file\n\n\twith tab\n")
	same(t, []string{g, m}, "a0", "zero changed\n")
	h.both(g, m, "commit", "-q", "-a", "-F", "msg.txt")
	h.sameHead(g, m)
	h.tick()
	same(t, []string{g, m}, "a0", "stdin\n")
	h.both(g, m, "add", "a0")
	gr := h.runIn(g, Git, "message on stdin\n", "commit", "-q", "-F", "-")
	mr := h.runIn(m, MG, "message on stdin\n", "commit", "-q", "-F", "-")
	if gr.code != 0 || mr.code != 0 {
		t.Fatalf("commit -F -: %v %v %s", gr, mr, mr.err)
	}
	h.sameHead(g, m)

	// commit -a picks up modifications and deletions, not new files.
	h.tick()
	for _, d := range []string{g, m} {
		writeFile(t, d, "a.d", "changed\n")
		os.Remove(filepath.Join(d, "a-b"))
		writeFile(t, d, "brand-new", "n\n")
	}
	h.both(g, m, "commit", "-q", "-a", "-m", "commit -a")
	h.sameHead(g, m)

	// --author, --allow-empty, --amend.
	h.tick()
	h.both(g, m, "commit", "-q", "--allow-empty", "--author", "Other Person <other@example.com>", "-m", "empty")
	h.sameHead(g, m)
	h.tick()
	if e := h.fail(m, MG, "commit", "-q", "--amend", "-m", "x"); !strings.Contains(e, "would make it empty") {
		t.Fatalf("unclear error: %s", e)
	}
	h.both(g, m, "commit", "-q", "--amend", "--allow-empty", "-m", "amended message")
	h.sameHead(g, m)
	h.tick()
	same(t, []string{g, m}, "a0", "amend content\n")
	h.both(g, m, "add", "a0")
	h.both(g, m, "commit", "-q", "--amend", "--no-edit")
	h.sameHead(g, m)

	// Nothing to commit and empty messages fail in both.
	h.fail(g, Git, "commit", "-q", "-m", "nothing")
	h.fail(m, MG, "commit", "-q", "-m", "nothing")
	same(t, []string{g, m}, "a0", "again\n")
	h.both(g, m, "add", "a0")
	h.fail(g, Git, "commit", "-q", "-m", "  \n ")
	if e := h.fail(m, MG, "commit", "-q", "-m", "  \n "); !strings.Contains(e, "empty commit message") {
		t.Fatalf("unclear error: %s", e)
	}
	if e := h.fail(m, MG, "commit", "-q"); !strings.Contains(e, "no commit message") {
		t.Fatalf("unclear error: %s", e)
	}
	h.fsck(m)
}

func TestCommitDateFormatsMatchGit(t *testing.T) {
	h := newH(t)
	g, m := h.pair()
	dates := []string{
		"1700000000 +0200",
		"@1700000100 -0730",
		"@1700000200",
		"Thu, 07 Apr 2005 22:13:13 +0200",
		"2005-04-07T22:13:13",
		"2005-04-07 22:13:13 +0545",
		"2005-04-07T22:13:13Z",
	}
	for i, d := range dates {
		h.extra = []string{"TZ=America/New_York", "GIT_AUTHOR_DATE=" + d, "GIT_COMMITTER_DATE=" + d}
		same(t, []string{g, m}, "f", strings.Repeat("y", i+1))
		h.both(g, m, "add", "f")
		h.both(g, m, "commit", "-q", "-m", "date "+d)
		h.sameHead(g, m)
	}
	h.extra = []string{"GIT_AUTHOR_DATE=not a date"}
	same(t, []string{g, m}, "f", "z")
	h.both(g, m, "add", "f")
	if e := h.fail(m, MG, "commit", "-q", "-m", "x"); !strings.Contains(e, "invalid date format") {
		t.Fatalf("unclear error: %s", e)
	}
	// Identity from config when the environment does not set it.
	h.extra = []string{"GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL"}
	h.env = filterEnv(h.env, "GIT_AUTHOR_NAME", "GIT_AUTHOR_EMAIL")
	h.git(g, "config", "user.name", "Config Name")
	h.git(g, "config", "user.email", "config@example.com")
	h.git(m, "config", "user.name", "Config Name")
	h.git(m, "config", "user.email", "config@example.com")
	h.extra = nil
	h.both(g, m, "commit", "-q", "-m", "config identity")
	h.sameHead(g, m)
	if !strings.Contains(h.git(m, "log", "-1", "--format=%an <%ae>"), "Config Name <config@example.com>") {
		t.Fatal("config identity not used")
	}
	h.fsck(m)
}

func filterEnv(env []string, drop ...string) []string {
	var out []string
	for _, e := range env {
		keep := true
		for _, d := range drop {
			if strings.HasPrefix(e, d+"=") {
				keep = false
			}
		}
		if keep {
			out = append(out, e)
		}
	}
	return out
}

// TestInterleavedHistory alternates git and minigit commits in one
// repository and checks the result against a repository where git made
// every commit.
func TestInterleavedHistory(t *testing.T) {
	h := newH(t)
	mixed, pure := h.path("mixed"), h.path("pure")
	h.git(h.root, "init", "-q", "-b", "main", mixed)
	h.git(h.root, "init", "-q", "-b", "main", pure)
	for i := 0; i < 6; i++ {
		h.tick()
		content := strings.Repeat("line\n", i+1)
		same(t, []string{mixed, pure}, "dir/file"+string(rune('a'+i)), content)
		tool := Git
		if i%2 == 1 {
			tool = MG
		}
		h.run(mixed, tool, "add", ".")
		h.run(mixed, tool, "commit", "-q", "-m", "step")
		h.git(pure, "add", ".")
		h.git(pure, "commit", "-q", "-m", "step")
	}
	eq(t, "HEAD", h.git(pure, "rev-parse", "HEAD"), h.git(mixed, "rev-parse", "HEAD"))
	h.fsck(mixed)
}
