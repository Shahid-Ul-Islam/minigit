package repo

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"minigit/internal/index"
	"minigit/internal/object"
)

// ConflictError lists paths whose local state would be lost by a checkout.
type ConflictError struct {
	Changed   []string // tracked files with local changes
	Untracked []string // untracked files in the way
	Op        string
}

func (e *ConflictError) Error() string {
	var b strings.Builder
	if len(e.Changed) > 0 {
		fmt.Fprintf(&b, "Your local changes to the following files would be overwritten by %s:\n", e.Op)
		for _, p := range e.Changed {
			fmt.Fprintf(&b, "\t%s\n", p)
		}
		fmt.Fprintf(&b, "Please commit your changes or stash them before you switch branches.\n")
	}
	if len(e.Untracked) > 0 {
		fmt.Fprintf(&b, "The following untracked working tree files would be overwritten by %s:\n", e.Op)
		for _, p := range e.Untracked {
			fmt.Fprintf(&b, "\t%s\n", p)
		}
		fmt.Fprintf(&b, "Please move or remove them before you switch branches.\n")
	}
	b.WriteString("Aborting")
	return b.String()
}

func sameEntry(a *index.Entry, f FlatEntry, ok bool) bool {
	if a == nil || !ok {
		return a == nil && !ok
	}
	return a.ID == f.ID && a.Mode == f.Mode
}

func sameFlat(a FlatEntry, aok bool, b FlatEntry, bok bool) bool {
	if !aok || !bok {
		return aok == bok
	}
	return a.ID == b.ID && a.Mode == b.Mode
}

// SwitchTrees updates the index and work tree from tree oldTree (the
// current HEAD) to newTree with git's two-way merge rules: paths that do
// not differ between the trees keep their local changes, and the switch
// is refused if it would overwrite uncommitted changes or untracked files.
func (r *Repo) SwitchTrees(oldTree, newTree object.ID, force bool) error {
	lk, err := r.LockIndex()
	if err != nil {
		return err
	}
	defer lk.Rollback()
	ix := lk.Index
	if ix.Unmerged() && !force {
		return fmt.Errorf("you need to resolve your current index first")
	}
	oldMap, err := r.TreeMap(oldTree)
	if err != nil {
		return err
	}
	newMap, err := r.TreeMap(newTree)
	if err != nil {
		return err
	}
	for p := range newMap {
		if err := index.CheckPath(p); err != nil {
			return fmt.Errorf("refusing to check out tree with %v", err)
		}
	}
	sec, nsec := r.IndexStamp()
	paths := map[string]bool{}
	for p := range oldMap {
		paths[p] = true
	}
	for p := range newMap {
		paths[p] = true
	}
	for _, p := range ix.Paths() {
		paths[p] = true
	}
	var writes []FlatEntry
	var removes []string
	conflict := &ConflictError{Op: "checkout"}
	for p := range paths {
		h, hok := oldMap[p]
		m, mok := newMap[p]
		i := ix.Get(p)
		if force {
			if mok {
				writes = append(writes, m)
			} else if i != nil || hok {
				removes = append(removes, p)
			}
			continue
		}
		staged := !sameEntry(i, h, hok)
		switch {
		case sameFlat(h, hok, m, mok):
			// The target does not touch this path: keep whatever is local.
			continue
		case staged && sameEntry(i, m, mok):
			// The index already holds the target version.
			continue
		case staged:
			conflict.Changed = append(conflict.Changed, p)
			continue
		}
		// Unstaged path that the switch changes: the work tree must be clean.
		fi, err := r.Lstat(p)
		switch {
		case err == nil && fi.IsDir():
			if mok {
				if dirty, err := r.dirHasUntracked(p, ix); err != nil {
					return err
				} else if dirty {
					conflict.Untracked = append(conflict.Untracked, p)
					continue
				}
			}
		case err == nil && i != nil:
			clean, err := r.EntryClean(i, fi, sec, nsec)
			if err != nil {
				return err
			}
			if !clean {
				conflict.Changed = append(conflict.Changed, p)
				continue
			}
		case err == nil && i == nil && mok:
			conflict.Untracked = append(conflict.Untracked, p)
			continue
		case err != nil && !os.IsNotExist(err) && !isNotDir(err):
			return err
		}
		if mok {
			writes = append(writes, m)
		} else {
			removes = append(removes, p)
		}
	}
	// A new file whose parent is an untracked file or symlink would clobber it.
	if !force {
		for _, w := range writes {
			for d := path.Dir(w.Path); d != "."; d = path.Dir(d) {
				fi, err := os.Lstat(r.Abs(d))
				if err != nil || fi.IsDir() {
					continue
				}
				if ix.Get(d) == nil {
					conflict.Untracked = append(conflict.Untracked, d)
				} else if _, keep := newMap[d]; keep {
					return fmt.Errorf("tree has both a file and a directory at %s", d)
				}
			}
		}
	}
	if len(conflict.Changed)+len(conflict.Untracked) > 0 {
		sort.Strings(conflict.Changed)
		conflict.Untracked = dedupSorted(conflict.Untracked)
		return conflict
	}
	// Apply: removals deepest-first, then writes.
	sort.Sort(sort.Reverse(sort.StringSlice(removes)))
	for _, p := range removes {
		ix.Remove(p)
		if err := os.Remove(r.Abs(p)); err != nil && !os.IsNotExist(err) && !isNotDir(err) {
			if fi, serr := os.Lstat(r.Abs(p)); serr == nil && fi.IsDir() {
				continue // an untracked directory now sits there; leave it
			}
			return err
		}
		r.removeEmptyParents(p)
	}
	sort.Slice(writes, func(a, b int) bool { return writes[a].Path < writes[b].Path })
	for _, w := range writes {
		e, err := r.checkoutFile(w)
		if err != nil {
			return err
		}
		ix.Add(e)
	}
	return lk.Commit()
}

func isNotDir(err error) bool {
	pe, ok := err.(*fs.PathError)
	return ok && strings.Contains(pe.Err.Error(), "not a directory")
}

func dedupSorted(s []string) []string {
	sort.Strings(s)
	out := s[:0]
	for i, v := range s {
		if i == 0 || v != s[i-1] {
			out = append(out, v)
		}
	}
	return out
}

// dirHasUntracked reports whether directory p contains files that are not
// tracked in ix (and so would be lost if p were replaced by a file).
func (r *Repo) dirHasUntracked(p string, ix *index.Index) (bool, error) {
	files, err := r.WalkFiles(p, nil)
	if err != nil {
		return false, err
	}
	for _, f := range files {
		if ix.Get(f.Path) == nil {
			return true, nil
		}
	}
	return false, nil
}

// checkoutFile writes a blob to the work tree and returns its index entry.
func (r *Repo) checkoutFile(f FlatEntry) (*index.Entry, error) {
	if f.Mode.IsGitlink() {
		return nil, fmt.Errorf("cannot check out submodule %s: submodules are not supported", f.Path)
	}
	data, err := r.ReadObject(f.ID, object.TypeBlob)
	if err != nil {
		return nil, err
	}
	abs := r.Abs(f.Path)
	if err := r.prepareParents(f.Path); err != nil {
		return nil, err
	}
	// Replace whatever is there: a file, a symlink, or a directory that
	// holds nothing but (possibly nested) empty directories.
	if fi, err := os.Lstat(abs); err == nil {
		if fi.IsDir() {
			if err := removeEmptyTree(abs); err != nil {
				return nil, fmt.Errorf("cannot replace directory %s with a file: %v", f.Path, err)
			}
		} else if err := os.Remove(abs); err != nil {
			return nil, err
		}
	}
	switch {
	case f.Mode.IsSymlink():
		if err := os.Symlink(filepath.FromSlash(string(data)), abs); err != nil {
			return nil, err
		}
	default:
		perm := os.FileMode(0o666)
		if f.Mode == object.ModeExec {
			perm = 0o777
		}
		if err := os.WriteFile(abs, data, perm); err != nil {
			return nil, err
		}
	}
	fi, err := os.Lstat(abs)
	if err != nil {
		return nil, err
	}
	e := &index.Entry{Path: f.Path, ID: f.ID}
	e.SetStat(fi)
	e.Mode = f.Mode.Normalize()
	return e, nil
}

// removeEmptyTree removes dir if it contains only directories.
func removeEmptyTree(dir string) error {
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			return fmt.Errorf("it contains %s", p)
		}
		return nil
	})
	if err != nil {
		return err
	}
	return os.RemoveAll(dir)
}

// prepareParents creates the directories above p, removing files or
// symlinks that sit where a directory is needed (the caller has checked
// that they are tracked and being replaced).
func (r *Repo) prepareParents(p string) error {
	parts := strings.Split(p, "/")
	cur := r.WorkTree
	for _, c := range parts[:len(parts)-1] {
		cur = filepath.Join(cur, c)
		fi, err := os.Lstat(cur)
		if err == nil && fi.IsDir() {
			continue
		}
		if err == nil {
			if err := os.Remove(cur); err != nil {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		if err := os.Mkdir(cur, 0o777); err != nil {
			return err
		}
	}
	return nil
}

// CheckoutTarget is what a checkout switches to.
type CheckoutTarget struct {
	Branch string    // full ref name to attach HEAD to, or "" to detach
	ID     object.ID // commit to check out (zero for an unborn branch)
}

// Checkout switches the work tree, index and HEAD to target.
func (r *Repo) Checkout(target CheckoutTarget, force bool) error {
	head, err := r.ReadHead()
	if err != nil {
		return err
	}
	var oldTree, newTree object.ID
	if !head.Unborn() {
		c, err := r.ReadCommit(head.ID)
		if err != nil {
			return err
		}
		oldTree = c.Tree
	}
	if !target.ID.IsZero() {
		c, err := r.ReadCommit(target.ID)
		if err != nil {
			return err
		}
		newTree = c.Tree
	}
	if oldTree != newTree || force {
		if err := r.SwitchTrees(oldTree, newTree, force); err != nil {
			return err
		}
	}
	if target.Branch != "" {
		return r.Refs.SetSymbolic("HEAD", target.Branch)
	}
	return r.Refs.Update("HEAD", target.ID)
}

// RestorePaths copies the entries selected by specs into the work tree:
// from the index when tree is zero, otherwise from tree (also updating the
// index), overwriting local changes as git checkout [<tree-ish>] -- <paths>
// does.
func (r *Repo) RestorePaths(tree object.ID, fromTree bool, specs []string) error {
	lk, err := r.LockIndex()
	if err != nil {
		return err
	}
	defer lk.Rollback()
	ix := lk.Index
	var sources []FlatEntry
	if fromTree {
		flat, err := r.FlattenTree(tree)
		if err != nil {
			return err
		}
		sources = flat
	} else {
		for _, e := range ix.Entries {
			if e.Stage == 0 {
				sources = append(sources, FlatEntry{Path: e.Path, Mode: e.Mode, ID: e.ID})
			}
		}
	}
	for _, spec := range specs {
		matched := false
		for _, s := range sources {
			if Matches(spec, s.Path) {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("pathspec '%s' did not match any file(s) known to git", spec)
		}
	}
	for _, s := range sources {
		if !MatchesAny(specs, s.Path) {
			continue
		}
		if err := index.CheckPath(s.Path); err != nil {
			return err
		}
		e, err := r.checkoutFile(s)
		if err != nil {
			return err
		}
		ix.Add(e)
	}
	return lk.Commit()
}
