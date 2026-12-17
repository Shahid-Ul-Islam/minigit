package interop

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

var (
	// raceEnabled builds the minigit binary under test with -race. It is
	// opt-in through MINIGIT_RACE_BINARY=1 because a race-instrumented
	// binary takes about a second to start on macOS, which makes the
	// thousands of invocations in these tests impractically slow.
	raceEnabled = os.Getenv("MINIGIT_RACE_BINARY") == "1"
	minigitBin  string // path of the minigit binary under test
	gitBin      string // path of the real git, or "" if not installed
	buildErr    error
)

func TestMain(m *testing.M) {
	gitBin, _ = exec.LookPath("git")
	dir, err := os.MkdirTemp("", "minigit-bin-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	minigitBin = filepath.Join(dir, "minigit")
	goTool, err := exec.LookPath("go")
	if err != nil {
		goTool = filepath.Join(runtime.GOROOT(), "bin", "go")
	}
	args := []string{"build", "-o", minigitBin}
	if raceEnabled {
		args = append(args, "-race")
	}
	cmd := exec.Command(goTool, append(args, "minigit/cmd/minigit")...)
	if out, err := cmd.CombinedOutput(); err != nil {
		buildErr = fmt.Errorf("building minigit: %v\n%s", err, out)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// Tool names for run.
const (
	Git = "git"
	MG  = "minigit"
)

// H is a sandbox with a fixed environment shared by both tools.
type H struct {
	t    *testing.T
	root string
	env  []string
	date int64 // current commit timestamp, advanced by tick
	// extra environment variables, added after (and so overriding) the
	// defaults, including the dates.
	extra []string
}

// newH creates a sandbox, skipping the test if git is not installed.
func newH(t *testing.T) *H {
	t.Helper()
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	if gitBin == "" {
		t.Skip("git is not installed; skipping interop test (real git is the test oracle)")
	}
	root := t.TempDir()
	if real, err := filepath.EvalSymlinks(root); err == nil {
		root = real
	}
	home := filepath.Join(root, "home")
	os.MkdirAll(home, 0o755)
	// Keep git from packing objects behind the tests' back: minigit v1
	// reads only loose objects.
	os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[gc]\n\tauto = 0\n[maintenance]\n\tauto = false\n"), 0o644)
	h := &H{t: t, root: root, date: 1700000000}
	h.env = []string{
		"HOME=" + home,
		"PATH=" + os.Getenv("PATH"),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + filepath.Join(home, ".gitconfig"),
		"LC_ALL=C",
		"LANG=C",
		"TZ=UTC",
		"GIT_TERMINAL_PROMPT=0",
		"GIT_AUTHOR_NAME=A U Thor",
		"GIT_AUTHOR_EMAIL=author@example.com",
		"GIT_COMMITTER_NAME=C O Mitter",
		"GIT_COMMITTER_EMAIL=committer@example.com",
	}
	return h
}

// path returns an absolute path inside the sandbox.
func (h *H) path(rel ...string) string { return filepath.Join(append([]string{h.root}, rel...)...) }

// tick advances the fixed clock used for author and committer dates.
func (h *H) tick() { h.date += 60 }

func (h *H) dateEnv() []string {
	d := fmt.Sprintf("%d +0200", h.date)
	return []string{"GIT_AUTHOR_DATE=" + d, "GIT_COMMITTER_DATE=" + fmt.Sprintf("%d -0500", h.date+7)}
}

type result struct {
	out, err string
	code     int
}

// runIn runs tool with args in dir and returns its output and status.
func (h *H) runIn(dir, tool string, stdin string, args ...string) result {
	h.t.Helper()
	bin := gitBin
	if tool == MG {
		bin = minigitBin
	}
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Env = append(append(append([]string{}, h.env...), h.dateEnv()...), h.extra...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			h.t.Fatalf("running %s %v: %v", tool, args, err)
		}
		code = ee.ExitCode()
	}
	if raceEnabled && tool == MG && strings.Contains(errb.String(), "WARNING: DATA RACE") {
		h.t.Fatalf("data race in minigit %v:\n%s", args, errb.String())
	}
	return result{out.String(), errb.String(), code}
}

// run runs tool in dir and fails the test if it exits non-zero.
func (h *H) run(dir, tool string, args ...string) string {
	h.t.Helper()
	r := h.runIn(dir, tool, "", args...)
	if r.code != 0 {
		h.t.Fatalf("%s %s (in %s) exited %d:\n%s%s", tool, strings.Join(args, " "), dir, r.code, r.out, r.err)
	}
	return r.out
}

func (h *H) git(dir string, args ...string) string { h.t.Helper(); return h.run(dir, Git, args...) }
func (h *H) mg(dir string, args ...string) string  { h.t.Helper(); return h.run(dir, MG, args...) }

// fail runs tool expecting a non-zero exit and returns stderr.
func (h *H) fail(dir, tool string, args ...string) string {
	h.t.Helper()
	r := h.runIn(dir, tool, "", args...)
	if r.code == 0 {
		h.t.Fatalf("%s %s succeeded unexpectedly:\n%s", tool, strings.Join(args, " "), r.out)
	}
	return r.err
}

// fsck runs git fsck --full --strict on the repository at dir.
func (h *H) fsck(dir string) {
	h.t.Helper()
	r := h.runIn(dir, Git, "", "fsck", "--full", "--strict", "--no-dangling")
	var problems []string
	for _, line := range strings.Split(r.err, "\n") {
		// An empty repository legitimately has no refs.
		if line != "" && line != "notice: No default references" {
			problems = append(problems, line)
		}
	}
	if r.code != 0 || len(problems) > 0 {
		h.t.Fatalf("git fsck failed in %s (exit %d):\n%s%s", dir, r.code, r.out, r.err)
	}
}

// writeFile writes content to rel inside dir, creating parents.
func writeFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// pair creates two fresh repositories, one made by each tool.
func (h *H) pair() (gitDir, mgDir string) {
	h.t.Helper()
	gitDir, mgDir = h.path("g"), h.path("m")
	h.git(h.root, "init", "-q", "-b", "main", gitDir)
	h.mg(h.root, "init", "-q", "-b", "main", mgDir)
	return
}

// same writes the same file into both directories.
func same(t *testing.T, dirs []string, rel, content string) {
	t.Helper()
	for _, d := range dirs {
		writeFile(t, d, rel, content)
	}
}

func eq(t *testing.T, what, gitOut, mgOut string) {
	t.Helper()
	if gitOut != mgOut {
		t.Fatalf("%s differs\n--- git ---\n%s\n--- minigit ---\n%s", what, gitOut, mgOut)
	}
}
