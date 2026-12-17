// Package repo ties the object database, refs, index and configuration of
// a Git repository together and implements the operations behind
// minigit's porcelain commands.
package repo

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"minigit/internal/config"
	"minigit/internal/object"
	"minigit/internal/odb"
	"minigit/internal/refs"
)

// Repo is an opened repository with a working tree.
type Repo struct {
	GitDir   string // absolute path of the .git directory
	WorkTree string // absolute path of the working tree root
	Objects  *odb.Store
	Refs     *refs.Store
	Config   *config.Config
}

// ErrNotRepo is returned when no repository encloses the directory.
var ErrNotRepo = errors.New("not a git repository (or any of the parent directories): .git")

func isGitDir(dir string) bool {
	for _, p := range []string{"HEAD", "objects", "refs"} {
		if _, err := os.Stat(filepath.Join(dir, p)); err != nil {
			return false
		}
	}
	return true
}

// Discover finds the repository containing dir by walking up to the
// filesystem root looking for a .git directory or a ".git" gitdir file.
func Discover(dir string) (*Repo, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		abs = real
	}
	for d := abs; ; d = filepath.Dir(d) {
		dotgit := filepath.Join(d, ".git")
		fi, err := os.Stat(dotgit)
		if err == nil {
			if fi.IsDir() && isGitDir(dotgit) {
				return Open(dotgit, d)
			}
			if fi.Mode().IsRegular() {
				data, err := os.ReadFile(dotgit)
				if err != nil {
					return nil, err
				}
				line := strings.TrimSpace(string(data))
				if !strings.HasPrefix(line, "gitdir:") {
					return nil, fmt.Errorf("invalid gitfile format: %s", dotgit)
				}
				gd := strings.TrimSpace(line[len("gitdir:"):])
				if !filepath.IsAbs(gd) {
					gd = filepath.Join(d, gd)
				}
				if !isGitDir(gd) {
					return nil, fmt.Errorf("not a git repository: %s", gd)
				}
				if _, err := os.Stat(filepath.Join(gd, "commondir")); err == nil {
					return nil, fmt.Errorf("%s is a linked worktree (git worktree), which minigit does not support", d)
				}
				return Open(gd, d)
			}
		}
		if filepath.Dir(d) == d {
			return nil, ErrNotRepo
		}
	}
}

// Open opens the repository with the given git directory and work tree.
func Open(gitDir, workTree string) (*Repo, error) {
	cfg := &config.Config{}
	for _, p := range config.GlobalPaths() {
		c, err := config.ParseFile(p)
		if err != nil {
			return nil, err
		}
		cfg.Merge(c)
	}
	local, err := config.ParseFile(filepath.Join(gitDir, "config"))
	if err != nil {
		return nil, err
	}
	if err := checkFormat(local); err != nil {
		return nil, err
	}
	cfg.Merge(local)
	if local.Bool("core.bare", false) {
		return nil, fmt.Errorf("%s is a bare repository, which minigit does not support", gitDir)
	}
	return &Repo{
		GitDir:   gitDir,
		WorkTree: workTree,
		Objects:  odb.New(filepath.Join(gitDir, "objects")),
		Refs:     refs.New(gitDir),
		Config:   cfg,
	}, nil
}

// checkFormat refuses repositories whose format minigit would misread.
func checkFormat(c *config.Config) error {
	v := 0
	if s, ok := c.Get("core.repositoryformatversion"); ok {
		n, err := strconv.Atoi(s)
		if err != nil {
			return fmt.Errorf("bad core.repositoryformatversion %q", s)
		}
		v = n
	}
	if v > 1 {
		return fmt.Errorf("expected git repo version <= 1, found %d", v)
	}
	if v == 0 {
		return nil
	}
	for _, k := range c.Keys("extensions.") {
		val, _ := c.Get(k)
		name := strings.TrimPrefix(k, "extensions.")
		switch {
		case name == "noop", name == "noop-v1", name == "worktreeconfig", name == "preciousobjects":
		case name == "objectformat" && strings.EqualFold(val, "sha1"):
		case name == "refstorage" && strings.EqualFold(val, "files"):
		default:
			return fmt.Errorf("repository uses extensions.%s = %s, which minigit does not support", name, val)
		}
	}
	return nil
}

// DefaultBranch returns the initial branch name configured by
// init.defaultBranch, or "master" as git does.
func DefaultBranch(cfg *config.Config) string {
	if b, ok := cfg.Get("init.defaultbranch"); ok && b != "" {
		return b
	}
	return "master"
}

const initConfig = `[core]
	repositoryformatversion = 0
	filemode = true
	bare = false
	logallrefupdates = true
`

// Init creates a repository in dir (or reinitializes an existing one) and
// reports whether it already existed.
func Init(dir, branch string) (gitDir string, existed bool, err error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", false, err
	}
	gitDir = filepath.Join(abs, ".git")
	existed = isGitDir(gitDir)
	for _, d := range []string{"objects/info", "objects/pack", "refs/heads", "refs/tags", "info"} {
		if err := os.MkdirAll(filepath.Join(gitDir, filepath.FromSlash(d)), 0o755); err != nil {
			return "", false, err
		}
	}
	if existed {
		return gitDir, true, nil
	}
	if branch == "" {
		cfg := &config.Config{}
		for _, p := range config.GlobalPaths() {
			c, err := config.ParseFile(p)
			if err != nil {
				return "", false, err
			}
			cfg.Merge(c)
		}
		branch = DefaultBranch(cfg)
	}
	ref := "refs/heads/" + branch
	if err := refs.CheckName(ref); err != nil {
		return "", false, fmt.Errorf("invalid initial branch name: '%s'", branch)
	}
	files := map[string]string{
		"HEAD":        "ref: " + ref + "\n",
		"config":      initConfig,
		"description": "Unnamed repository; edit this file 'description' to name the repository.\n",
		"info/exclude": "# git ls-files --others --exclude-from=.git/info/exclude\n" +
			"# Lines that start with '#' are comments.\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(gitDir, filepath.FromSlash(name)), []byte(content), 0o644); err != nil {
			return "", false, err
		}
	}
	return gitDir, false, nil
}

// ReadObject reads an object and checks its type.
func (r *Repo) ReadObject(id object.ID, want object.Type) ([]byte, error) {
	return r.Objects.ReadTyped(id, want)
}

// ReadCommit reads and decodes a commit.
func (r *Repo) ReadCommit(id object.ID) (*object.Commit, error) {
	data, err := r.Objects.ReadTyped(id, object.TypeCommit)
	if err != nil {
		return nil, err
	}
	c, err := object.DecodeCommit(data)
	if err != nil {
		return nil, fmt.Errorf("object %s: %v", id, err)
	}
	return c, nil
}

// ReadTree reads and decodes a tree.
func (r *Repo) ReadTree(id object.ID) (*object.Tree, error) {
	data, err := r.Objects.ReadTyped(id, object.TypeTree)
	if err != nil {
		return nil, err
	}
	t, err := object.DecodeTree(data)
	if err != nil {
		return nil, fmt.Errorf("object %s: %v", id, err)
	}
	return t, nil
}

// ReadTag reads and decodes an annotated tag.
func (r *Repo) ReadTag(id object.ID) (*object.Tag, error) {
	data, err := r.Objects.ReadTyped(id, object.TypeTag)
	if err != nil {
		return nil, err
	}
	t, err := object.DecodeTag(data)
	if err != nil {
		return nil, fmt.Errorf("object %s: %v", id, err)
	}
	return t, nil
}

// Peel follows annotated tags from id until it reaches an object of type
// want (or any non-tag object if want is TypeInvalid). For want ==
// TypeTree a commit is peeled to its tree.
func (r *Repo) Peel(id object.ID, want object.Type) (object.ID, object.Type, error) {
	for depth := 0; depth < 100; depth++ {
		t, _, err := r.Objects.Stat(id)
		if err != nil {
			return id, 0, err
		}
		if t == want || (want == object.TypeInvalid && t != object.TypeTag) {
			return id, t, nil
		}
		switch t {
		case object.TypeTag:
			tag, err := r.ReadTag(id)
			if err != nil {
				return id, 0, err
			}
			id = tag.Object
		case object.TypeCommit:
			if want != object.TypeTree {
				return id, t, fmt.Errorf("object %s is a commit, not a %s", id, want)
			}
			c, err := r.ReadCommit(id)
			if err != nil {
				return id, 0, err
			}
			return c.Tree, object.TypeTree, nil
		default:
			return id, t, fmt.Errorf("object %s is a %s, not a %s", id, t, want)
		}
	}
	return id, 0, fmt.Errorf("tag chain too long at %s", id)
}

// Head describes where HEAD points.
type Head struct {
	Branch string    // full ref name if HEAD is symbolic, e.g. refs/heads/main
	ID     object.ID // zero on an unborn branch
}

// Detached reports whether HEAD points directly at a commit.
func (h Head) Detached() bool { return h.Branch == "" }

// Unborn reports whether HEAD names a branch with no commits yet.
func (h Head) Unborn() bool { return h.ID.IsZero() }

// ShortBranch returns the branch name without refs/heads/.
func (h Head) ShortBranch() string { return strings.TrimPrefix(h.Branch, "refs/heads/") }

// ReadHead reads HEAD.
func (r *Repo) ReadHead() (Head, error) {
	ref, err := r.Refs.Read("HEAD")
	if err != nil {
		if refs.IsNotFound(err) {
			return Head{}, fmt.Errorf("HEAD is missing; the repository is corrupt")
		}
		return Head{}, err
	}
	if !ref.IsSymbolic() {
		return Head{ID: ref.ID}, nil
	}
	final, err := r.Refs.Follow("HEAD")
	if err != nil {
		return Head{}, err
	}
	id, err := r.Refs.Resolve(final)
	if err != nil && !refs.IsNotFound(err) {
		return Head{}, err
	}
	return Head{Branch: final, ID: id}, nil
}

// HeadTree returns the tree of the HEAD commit, or the zero ID on an
// unborn branch.
func (r *Repo) HeadTree() (object.ID, error) {
	h, err := r.ReadHead()
	if err != nil || h.Unborn() {
		return object.ZeroID, err
	}
	c, err := r.ReadCommit(h.ID)
	if err != nil {
		return object.ZeroID, err
	}
	return c.Tree, nil
}
