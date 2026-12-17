package interop

import (
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDiffOutputMatchesGit compares minigit's diff output byte for byte
// with git's for changes whose minimal diff is unambiguous.
func TestDiffOutputMatchesGit(t *testing.T) {
	h := newH(t)
	g, m := h.pair()
	dirs := []string{g, m}
	for _, d := range dirs {
		writeFile(t, d, "code.c", "#include <stdio.h>\n\nint main(void)\n{\n\tint a = 1;\n\tint b = 2;\n\tint c = 3;\n\tint d = 4;\n\tint e = 5;\n\treturn a;\n}\n\nstatic int helper(void)\n{\n\treturn 42;\n}\n")
		writeFile(t, d, "nonl", "no newline at end")
		writeFile(t, d, "gone", "will be deleted\n")
		writeFile(t, d, "empty-gone", "")
		writeFile(t, d, "mode", "mode change only\n")
		writeFile(t, d, "mode2", "mode and content\n")
		writeFile(t, d, "bin", "\x00binary\x01")
		writeFile(t, d, "bin-mode", "\x00binary mode change only")
		writeFile(t, d, "with space", "space\n")
		writeFile(t, d, "dir/nested", "a\nb\nc\n")
		writeFile(t, d, "becomes-link", "regular\n")
		os.Symlink("code.c", filepath.Join(d, "link"))
	}
	h.both(g, m, "add", ".")
	h.both(g, m, "commit", "-q", "-m", "base")
	h.tick()
	for _, d := range dirs {
		writeFile(t, d, "code.c", "#include <stdio.h>\n\nint main(void)\n{\n\tint a = 1;\n\tint b = 20;\n\tint c = 3;\n\tint d = 4;\n\tint e = 5;\n\treturn a;\n}\n\nstatic int helper(void)\n{\n\treturn 43;\n}\n")
		writeFile(t, d, "nonl", "no newline at end, changed")
		os.Remove(filepath.Join(d, "gone"))
		os.Remove(filepath.Join(d, "empty-gone"))
		os.Chmod(filepath.Join(d, "mode"), 0o755)
		os.Chmod(filepath.Join(d, "mode2"), 0o755)
		writeFile(t, d, "mode2", "mode and content changed\n")
		writeFile(t, d, "bin", "\x00binary\x02")
		os.Chmod(filepath.Join(d, "bin-mode"), 0o755)
		writeFile(t, d, "with space", "space changed\n")
		writeFile(t, d, "dir/nested", "a\nB\nc\nd\n")
		writeFile(t, d, "added", "brand new\n")
		writeFile(t, d, "added-empty", "")
		os.Remove(filepath.Join(d, "link"))
		os.Symlink("nonl", filepath.Join(d, "link"))
		os.Remove(filepath.Join(d, "becomes-link"))
		os.Symlink("code.c", filepath.Join(d, "becomes-link"))
	}
	// The work tree against the index: "added" is untracked and not shown.
	// minigit does not detect renames, so git's rename detection is off.
	compare := func(what string, args ...string) {
		t.Helper()
		gitArgs := append([]string{args[0], "--no-renames"}, args[1:]...)
		eq(t, what, h.git(g, gitArgs...), h.mg(m, args...))
	}
	compare("diff", "diff")
	compare("diff -U1", "diff", "-U1")
	compare("diff -U0", "diff", "-U0")
	compare("diff --name-status", "diff", "--name-status")
	compare("diff --name-only", "diff", "--name-only")
	compare("diff --stat", "diff", "--stat")
	compare("diff -- dir", "diff", "--", "dir")
	h.both(g, m, "add", "-A")
	compare("diff --cached", "diff", "--cached")
	compare("diff HEAD", "diff", "HEAD")
	h.both(g, m, "commit", "-q", "-m", "second")
	compare("diff HEAD~1 HEAD", "diff", "HEAD~1", "HEAD")
	compare("diff HEAD~1..HEAD", "diff", "HEAD~1..HEAD")
	compare("diff HEAD HEAD~1", "diff", "HEAD", "HEAD~1")
	compare("diff --stat HEAD~1 HEAD", "diff", "--stat", "HEAD~1", "HEAD")
	compare("diff clean", "diff")
	if r := h.runIn(m, MG, "", "diff", "--exit-code", "HEAD~1"); r.code != 1 {
		t.Fatalf("--exit-code with changes: %d", r.code)
	}
	if r := h.runIn(m, MG, "", "diff", "--quiet"); r.code != 0 || r.out != "" {
		t.Fatalf("--quiet without changes: %+v", r)
	}
}

// TestDiffAppliesWithGitApply generates random edits, diffs them with
// minigit, and checks that git apply turns the old tree into the new one.
func TestDiffAppliesWithGitApply(t *testing.T) {
	h := newH(t)
	seeds := 40
	if testing.Short() {
		seeds = 8
	}
	for seed := 0; seed < seeds; seed++ {
		rng := rand.New(rand.NewSource(int64(seed)))
		m := h.path(fmt.Sprintf("apply-%d", seed))
		h.mg(h.root, "init", "-q", "-b", "main", m)
		files := map[string][]string{}
		names := []string{"a.txt", "b/c.txt", "b/d/e.txt", "f", "g.md"}
		for _, n := range names {
			files[n] = randomText(rng, rng.Intn(30))
			writeFile(t, m, n, strings.Join(files[n], ""))
		}
		h.mg(m, "add", ".")
		h.mg(m, "commit", "-q", "-m", "old")
		h.tick()
		for _, n := range names {
			switch rng.Intn(6) {
			case 0:
				os.Remove(filepath.Join(m, filepath.FromSlash(n)))
			case 1:
				// unchanged
			default:
				lines := mutate(rng, files[n])
				writeFile(t, m, n, strings.Join(lines, ""))
			}
		}
		writeFile(t, m, fmt.Sprintf("new-%d.txt", seed), strings.Join(randomText(rng, 1+rng.Intn(10)), ""))
		h.mg(m, "add", "-A")
		h.mg(m, "commit", "-q", "--allow-empty", "-m", "new")
		patch := h.mg(m, "diff", "HEAD~1", "HEAD")
		for _, ctx := range []string{"-U3", "-U0", "-U1"} {
			p := patch
			if ctx != "-U3" {
				p = h.mg(m, "diff", ctx, "HEAD~1", "HEAD")
			}
			target := h.path(fmt.Sprintf("target-%d%s", seed, ctx))
			h.git(h.root, "clone", "-q", m, target)
			h.git(target, "checkout", "-q", "HEAD~1")
			patchFile := h.path(fmt.Sprintf("patch-%d%s", seed, ctx))
			os.WriteFile(patchFile, []byte(p), 0o644)
			args := []string{"apply", "--index"}
			if ctx == "-U0" {
				args = append(args, "--unidiff-zero")
			}
			r := h.runIn(target, Git, "", append(args, patchFile)...)
			if r.code != 0 {
				t.Fatalf("seed %d %s: git apply failed: %s\npatch:\n%s", seed, ctx, r.err, p)
			}
			eq(t, fmt.Sprintf("seed %d %s: tree after git apply", seed, ctx),
				h.git(m, "rev-parse", "HEAD^{tree}"), h.git(target, "write-tree"))
		}
	}
}

var words = []string{"alpha", "beta", "gamma", "delta", "{", "}", "", "return x;", "int y = 0;", "  indented", "\t\ttabbed", "same", "same", "same"}

func randomText(rng *rand.Rand, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = words[rng.Intn(len(words))] + "\n"
	}
	if n > 0 && rng.Intn(5) == 0 {
		out[n-1] = strings.TrimSuffix(out[n-1], "\n") + "no-eol"
	}
	return out
}

// mutate applies random line insertions, deletions and replacements.
func mutate(rng *rand.Rand, lines []string) []string {
	out := append([]string{}, lines...)
	if len(out) > 0 && !strings.HasSuffix(out[len(out)-1], "\n") {
		out[len(out)-1] += "\n"
	}
	for k := rng.Intn(6); k >= 0; k-- {
		pos := 0
		if len(out) > 0 {
			pos = rng.Intn(len(out) + 1)
		}
		switch rng.Intn(3) {
		case 0:
			out = append(out[:pos], append([]string{words[rng.Intn(len(words))] + "\n"}, out[pos:]...)...)
		case 1:
			if pos < len(out) {
				out = append(out[:pos], out[pos+1:]...)
			}
		default:
			if pos < len(out) {
				out[pos] = fmt.Sprintf("changed %d\n", rng.Intn(100))
			}
		}
	}
	if len(out) > 0 && rng.Intn(4) == 0 {
		out[len(out)-1] = strings.TrimSuffix(out[len(out)-1], "\n")
	}
	return out
}
