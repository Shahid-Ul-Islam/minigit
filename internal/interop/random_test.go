package interop

import (
	"fmt"
	"io/fs"
	"math/rand"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// seedCount returns how many random repositories to generate:
// MINIGIT_SEEDS if set, else 300 (25 with -short).
func seedCount() int {
	if s := os.Getenv("MINIGIT_SEEDS"); s != "" {
		if n, err := strconv.Atoi(s); err == nil {
			return n
		}
	}
	if testing.Short() {
		return 25
	}
	return 300
}

// TestRandomRepositories drives git and minigit through the same random
// histories and requires identical results at every step.
func TestRandomRepositories(t *testing.T) {
	if gitBin == "" {
		t.Skip("git is not installed; skipping interop test (real git is the test oracle)")
	}
	first := 0
	if s := os.Getenv("MINIGIT_FIRST_SEED"); s != "" {
		first, _ = strconv.Atoi(s)
	}
	for seed := first; seed < first+seedCount(); seed++ {
		seed := seed
		t.Run(fmt.Sprintf("seed-%d", seed), func(t *testing.T) {
			t.Parallel()
			g := &gen{h: newH(t), rng: rand.New(rand.NewSource(int64(seed)))}
			g.run()
		})
	}
}

type gen struct {
	h        *H
	rng      *rand.Rand
	g, m     string
	commits  []string // every commit made, for later checks
	branches []string
	nBranch  int
	nTag     int
}

var (
	dirNames  = []string{"src", "lib", "docs", "a", "b", "deep", "x"}
	fileNames = []string{"main.go", "util.c", "readme", "notes.txt", "data.bin", "empty", "f", "g", "x", "run.sh", "a.b", "a-b", "z"}
)

func (s *gen) both() []string { return []string{s.g, s.m} }

// randomPath picks a path of depth 0 to 3.
func (s *gen) randomPath() string {
	var parts []string
	for d := s.rng.Intn(4); d > 0; d-- {
		parts = append(parts, dirNames[s.rng.Intn(len(dirNames))])
	}
	return strings.Join(append(parts, fileNames[s.rng.Intn(len(fileNames))]), "/")
}

// files lists the files and symlinks in the (identical) work trees.
func (s *gen) files() []string {
	var out []string
	filepath.WalkDir(s.m, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Name() == ".git" {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(s.m, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(out)
	return out
}

func (s *gen) content() string {
	switch s.rng.Intn(8) {
	case 0:
		return ""
	case 1:
		b := make([]byte, 1+s.rng.Intn(200))
		s.rng.Read(b)
		b[s.rng.Intn(len(b))] = 0
		return string(b)
	default:
		lines := randomText(s.rng, 1+s.rng.Intn(25))
		return strings.Join(lines, "")
	}
}

// place makes room for a file at rel in dir: files or symlinks in the way
// of its parent directories are removed, as is a directory at rel itself.
func place(dir, rel string) string {
	parts := strings.Split(rel, "/")
	cur := dir
	for _, p := range parts[:len(parts)-1] {
		cur = filepath.Join(cur, p)
		if fi, err := os.Lstat(cur); err == nil && !fi.IsDir() {
			os.Remove(cur)
		}
	}
	full := filepath.Join(dir, filepath.FromSlash(rel))
	if fi, err := os.Lstat(full); err == nil && fi.IsDir() {
		os.RemoveAll(full)
	} else if err == nil {
		os.Remove(full)
	}
	os.MkdirAll(filepath.Dir(full), 0o755)
	return full
}

// mutateTree applies one random file-system change to both work trees.
func (s *gen) mutateTree() {
	files := s.files()
	pick := func() string { return files[s.rng.Intn(len(files))] }
	op := s.rng.Intn(10)
	if len(files) == 0 {
		op = 0
	}
	switch op {
	case 0, 1: // new file (possibly replacing a file or directory)
		p, c := s.randomPath(), s.content()
		for _, d := range s.both() {
			os.WriteFile(place(d, p), []byte(c), 0o644)
		}
	case 2, 3: // edit
		p := pick()
		data, err := os.ReadFile(filepath.Join(s.m, p))
		if err != nil {
			return // a symlink to nowhere or a directory
		}
		var c string
		if s.rng.Intn(5) == 0 {
			c = s.content()
		} else {
			c = strings.Join(mutate(s.rng, strings.SplitAfter(string(data), "\n")), "")
		}
		for _, d := range s.both() {
			full := filepath.Join(d, p)
			if fi, err := os.Lstat(full); err == nil && fi.Mode()&fs.ModeSymlink != 0 {
				return
			}
			os.WriteFile(full, []byte(c), 0o644)
		}
	case 4: // delete
		p := pick()
		for _, d := range s.both() {
			os.Remove(filepath.Join(d, p))
		}
	case 5: // rename
		from, to := pick(), s.randomPath()
		if from == to || strings.HasPrefix(to, from+"/") {
			return
		}
		for _, d := range s.both() {
			src := filepath.Join(d, filepath.FromSlash(from))
			tmp := filepath.Join(d, ".git", "gen-rename")
			if os.Rename(src, tmp) != nil {
				return
			}
			os.Rename(tmp, place(d, to))
		}
	case 6: // toggle the executable bit
		p := pick()
		for _, d := range s.both() {
			full := filepath.Join(d, p)
			if fi, err := os.Lstat(full); err == nil && fi.Mode().IsRegular() {
				os.Chmod(full, fi.Mode().Perm()^0o111)
			}
		}
	case 7: // symlink
		p, target := s.randomPath(), fileNames[s.rng.Intn(len(fileNames))]
		for _, d := range s.both() {
			os.Symlink(target, place(d, p))
		}
	case 8: // turn a file into a directory holding a file
		p := pick()
		c := s.content()
		for _, d := range s.both() {
			os.WriteFile(place(d, p+"/inner"), []byte(c), 0o644)
		}
	case 9: // remove a whole directory
		p := pick()
		if i := strings.IndexByte(p, '/'); i > 0 {
			for _, d := range s.both() {
				os.RemoveAll(filepath.Join(d, p[:i]))
			}
		}
	}
}

func (s *gen) compare(what string, args ...string) {
	s.h.t.Helper()
	gitArgs := args
	if args[0] == "status" || args[0] == "diff" {
		gitArgs = append([]string{args[0], "--no-renames"}, args[1:]...)
	}
	eq(s.h.t, what, s.h.git(s.g, gitArgs...), s.h.mg(s.m, args...))
}

// commit stages everything and commits with both tools.
func (s *gen) commit() {
	h := s.h
	s.compare("status before add", "status", "--porcelain")
	s.compare("diff before add", "diff", "--name-status")
	if s.rng.Intn(3) == 0 {
		// Stage a single path first, then the rest.
		if files := s.files(); len(files) > 0 {
			p := files[s.rng.Intn(len(files))]
			h.both(s.g, s.m, "add", "--", p)
			s.compare("ls-files after single add", "ls-files", "-s")
		}
	}
	h.both(s.g, s.m, "add", "-A")
	s.compare("ls-files after add", "ls-files", "-s")
	s.compare("status after add", "status", "--porcelain")
	s.compare("diff --cached", "diff", "--cached", "--name-status")
	msg := []string{"update", "  padded message  \n\n\nwith body\n", "fix: thing\n\nmore", "#hash start"}[s.rng.Intn(4)]
	h.tick()
	gr := h.runIn(s.g, Git, "", "commit", "-q", "-m", msg)
	mr := h.runIn(s.m, MG, "", "commit", "-q", "-m", msg)
	if gr.code != mr.code {
		h.t.Fatalf("commit exit codes differ: git %d (%s), minigit %d (%s)", gr.code, gr.out+gr.err, mr.code, mr.out+mr.err)
	}
	if gr.code == 0 {
		h.sameHead(s.g, s.m)
		s.commits = append(s.commits, strings.TrimSpace(h.git(s.g, "rev-parse", "HEAD")))
	}
}

// switchBranch creates or checks out a branch, or detaches HEAD.
func (s *gen) switchBranch() {
	h := s.h
	if len(s.commits) == 0 {
		return
	}
	switch s.rng.Intn(4) {
	case 0: // new branch at an older commit
		s.nBranch++
		name := fmt.Sprintf("topic%d", s.nBranch)
		if s.rng.Intn(2) == 0 {
			name = "feature/" + name
		}
		start := s.commits[s.rng.Intn(len(s.commits))]
		h.both(s.g, s.m, "branch", name, start)
		s.branches = append(s.branches, name)
	case 1: // checkout -b
		s.nBranch++
		name := fmt.Sprintf("work%d", s.nBranch)
		h.both(s.g, s.m, "checkout", "-q", "-b", name)
		s.branches = append(s.branches, name)
		return
	case 2: // detach at a random commit
		h.both(s.g, s.m, "checkout", "-q", s.commits[s.rng.Intn(len(s.commits))])
		h.sameState(s.g, s.m, "detached checkout")
		return
	}
	targets := append([]string{"main"}, s.branches...)
	target := targets[s.rng.Intn(len(targets))]
	if h.runIn(s.g, Git, "", "rev-parse", "-q", "--verify", "refs/heads/"+target).code != 0 {
		return // main is unborn
	}
	h.both(s.g, s.m, "checkout", "-q", target)
	h.sameState(s.g, s.m, "checkout "+target)
}

func (s *gen) tag() {
	if len(s.commits) == 0 {
		return
	}
	s.nTag++
	name := fmt.Sprintf("v%d", s.nTag)
	at := s.commits[s.rng.Intn(len(s.commits))]
	if s.rng.Intn(2) == 0 {
		s.h.both(s.g, s.m, "tag", name, at)
	} else {
		s.h.both(s.g, s.m, "tag", "-a", "-m", "release "+name, name, at)
	}
}

func (s *gen) run() {
	h := s.h
	s.g, s.m = h.pair()
	steps := 6 + s.rng.Intn(10)
	for i := 0; i < steps; i++ {
		for k := 1 + s.rng.Intn(5); k > 0; k-- {
			s.mutateTree()
		}
		s.commit()
		switch s.rng.Intn(5) {
		case 0, 1:
			s.switchBranch()
		case 2:
			s.tag()
		}
	}
	s.finalChecks()
}

func (s *gen) finalChecks() {
	h, t := s.h, s.h.t
	// Same refs, as seen by git in both repositories and by minigit.
	eq(t, "show-ref", h.git(s.g, "show-ref"), h.git(s.m, "show-ref"))
	refs := strings.Fields(h.git(s.g, "for-each-ref", "--format=%(refname)"))
	for _, r := range refs {
		eq(t, "rev-parse "+r, h.git(s.g, "rev-parse", r), h.mg(s.m, "rev-parse", r))
	}
	h.fsck(s.m)

	// minigit reading the repository git wrote.
	for _, r := range append([]string{"HEAD"}, refs...) {
		eq(t, "log of "+r+" in the git repository",
			h.git(s.g, "log", "--format=%H %T %P %an %s", r), h.mg(s.g, "log", "--format=%H %T %P %an %s", r))
	}
	eq(t, "status of the git repository", h.git(s.g, "status", "--porcelain", "--no-renames"), h.mg(s.g, "status", "--porcelain"))
	eq(t, "ls-files of the git repository", h.git(s.g, "ls-files", "-s"), h.mg(s.g, "ls-files", "-s"))
	if len(s.commits) == 0 {
		return
	}
	c := s.commits[s.rng.Intn(len(s.commits))]
	eq(t, "ls-tree -r of the git repository", h.git(s.g, "ls-tree", "-r", c), h.mg(s.g, "ls-tree", "-r", c))

	// minigit's diff between two random commits applies with git apply.
	if len(s.commits) < 2 {
		return
	}
	a, b := s.commits[s.rng.Intn(len(s.commits))], s.commits[s.rng.Intn(len(s.commits))]
	s.compare("diff --name-status between commits", "diff", "--name-status", a, b)
	s.compare("diff --stat between commits", "diff", "--stat", a, b)
	patch := h.mg(s.m, "diff", a, b)
	if patch == "" {
		return // same tree: nothing to apply
	}
	if strings.Contains(patch, "\nBinary files ") || strings.HasPrefix(patch, "Binary files ") {
		return // binary patches need --binary, which minigit does not write
	}
	patchFile := h.path("patch")
	os.WriteFile(patchFile, []byte(patch), 0o644)
	saved := h.extra
	h.extra = append(append([]string{}, saved...), "GIT_INDEX_FILE="+h.path("apply-index"))
	h.git(s.g, "read-tree", a)
	if r := h.runIn(s.g, Git, "", "apply", "--cached", patchFile); r.code != 0 {
		t.Fatalf("git apply --cached failed: %s\n%s", r.err, patch)
	}
	tree := h.git(s.g, "write-tree")
	h.extra = saved
	eq(t, "tree after git apply", h.git(s.g, "rev-parse", b+"^{tree}"), tree)
}
