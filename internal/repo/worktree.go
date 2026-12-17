package repo

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"minigit/internal/index"
	"minigit/internal/object"
)

// IndexPath returns the path of the index file.
func (r *Repo) IndexPath() string { return filepath.Join(r.GitDir, "index") }

// LoadIndex reads the index.
func (r *Repo) LoadIndex() (*index.Index, error) { return index.Read(r.IndexPath()) }

// LockIndex locks and reads the index for modification.
func (r *Repo) LockIndex() (*index.Locked, error) { return index.Lock(r.IndexPath()) }

// IndexStamp returns the modification time of the index file, used to
// detect racily-clean entries.
func (r *Repo) IndexStamp() (sec, nsec uint32) {
	fi, err := os.Stat(r.IndexPath())
	if err != nil {
		return 0, 0
	}
	t := fi.ModTime()
	return uint32(t.Unix()), uint32(t.Nanosecond())
}

// Abs returns the filesystem path of a repository-relative path.
func (r *Repo) Abs(rel string) string {
	return filepath.Join(r.WorkTree, filepath.FromSlash(rel))
}

// Prefix returns the current directory relative to the work tree root as
// "" or "dir/sub/".
func (r *Repo) Prefix() (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(wd); err == nil {
		wd = real
	}
	rel, err := filepath.Rel(r.WorkTree, wd)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("current directory is outside the work tree")
	}
	if rel == "." {
		return "", nil
	}
	return filepath.ToSlash(rel) + "/", nil
}

// Pathspec converts a command-line path, relative to the current
// directory, to a clean repository-relative path ("" for the root).
func (r *Repo) Pathspec(arg string) (string, error) {
	prefix, err := r.Prefix()
	if err != nil {
		return "", err
	}
	p := path.Clean(prefix + filepath.ToSlash(arg))
	if filepath.IsAbs(arg) {
		rel, err := filepath.Rel(r.WorkTree, filepath.Clean(arg))
		if err != nil {
			return "", err
		}
		p = path.Clean(filepath.ToSlash(rel))
	}
	if p == "." {
		return "", nil
	}
	if p == ".." || strings.HasPrefix(p, "../") {
		return "", fmt.Errorf("'%s' is outside repository at '%s'", arg, r.WorkTree)
	}
	if p == ".git" || strings.HasPrefix(p, ".git/") {
		return "", fmt.Errorf("'%s' is inside the .git directory", arg)
	}
	return p, nil
}

// Pathspecs converts several command-line paths.
func (r *Repo) Pathspecs(args []string) ([]string, error) {
	out := make([]string, 0, len(args))
	for _, a := range args {
		p, err := r.Pathspec(a)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// Matches reports whether repository path p is selected by pathspec spec
// (spec itself, or anything beneath it; "" selects everything).
func Matches(spec, p string) bool {
	return spec == "" || p == spec || strings.HasPrefix(p, spec+"/")
}

// MatchesAny reports whether p is selected by any of specs.
func MatchesAny(specs []string, p string) bool {
	for _, s := range specs {
		if Matches(s, p) {
			return true
		}
	}
	return false
}

// Relative renders repository path p relative to prefix (the current
// directory), as git does for human-readable output.
func Relative(prefix, p string) string {
	if prefix == "" {
		return p
	}
	dir := strings.TrimSuffix(prefix, "/")
	up := ""
	for {
		if p == dir {
			if up == "" {
				return "./"
			}
			return up
		}
		if strings.HasPrefix(p, dir+"/") {
			return up + p[len(dir)+1:]
		}
		up += "../"
		i := strings.LastIndexByte(dir, '/')
		if i < 0 {
			return up + p
		}
		dir = dir[:i]
	}
}

// Lstat stats the work tree entry for repository path p the way git sees
// it: if any leading component is not a real directory (a file, or a
// symlink even to a directory), the path does not exist. This also keeps
// symlink loops and links out of the tree from being followed.
//
// As in git, the full path is examined first, so a symlink loop above it
// yields an ELOOP error (see IsLoop) rather than "does not exist".
func (r *Repo) Lstat(p string) (fs.FileInfo, error) {
	if _, err := os.Lstat(r.Abs(p)); IsLoop(err) {
		return nil, err
	}
	cur := r.WorkTree
	parts := strings.Split(p, "/")
	for _, c := range parts[:len(parts)-1] {
		cur = filepath.Join(cur, c)
		fi, err := os.Lstat(cur)
		if err != nil {
			return nil, &fs.PathError{Op: "lstat", Path: r.Abs(p), Err: fs.ErrNotExist}
		}
		if !fi.IsDir() {
			return nil, &fs.PathError{Op: "lstat", Path: r.Abs(p), Err: fs.ErrNotExist}
		}
	}
	return os.Lstat(r.Abs(p))
}

// IsLoop reports whether err is a symlink-loop error. git skips such
// paths (with a warning) instead of reporting them as changed.
func IsLoop(err error) bool { return errors.Is(err, syscall.ELOOP) }

// WorkFile is a file found in the working tree.
type WorkFile struct {
	Path string
	Info fs.FileInfo
}

// isNestedRepo reports whether dir (absolute) is the root of another
// repository, which git leaves alone.
func isNestedRepo(dir string) bool {
	_, err := os.Lstat(filepath.Join(dir, ".git"))
	return err == nil
}

// WalkFiles lists the regular files and symlinks below repository path
// root ("" for the whole tree), in index order, skipping .git directories,
// nested repositories and ignored paths when ign is non-nil.
func (r *Repo) WalkFiles(root string, ign *Ignorer) ([]WorkFile, error) {
	var out []WorkFile
	fi, err := r.Lstat(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	if !fi.IsDir() {
		if fi.Mode().IsRegular() || fi.Mode()&fs.ModeSymlink != 0 {
			out = append(out, WorkFile{Path: root, Info: fi})
		}
		return out, nil
	}
	var walk func(dir string) error
	walk = func(dir string) error {
		ents, err := os.ReadDir(r.Abs(dir))
		if err != nil {
			return err
		}
		for _, d := range ents {
			name := d.Name()
			if strings.EqualFold(name, ".git") {
				continue
			}
			p := name
			if dir != "" {
				p = dir + "/" + name
			}
			info, err := d.Info()
			if err != nil {
				if os.IsNotExist(err) {
					continue
				}
				return err
			}
			if info.IsDir() {
				if isNestedRepo(r.Abs(p)) || (ign != nil && ign.Ignored(p, true)) {
					continue
				}
				if err := walk(p); err != nil {
					return err
				}
				continue
			}
			if !info.Mode().IsRegular() && info.Mode()&fs.ModeSymlink == 0 {
				continue
			}
			if ign != nil && ign.Ignored(p, false) {
				continue
			}
			out = append(out, WorkFile{Path: p, Info: info})
		}
		return nil
	}
	if err := walk(root); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// ReadWorkFile returns the blob content of a working tree file: the file
// content, or the link target for a symlink.
func (r *Repo) ReadWorkFile(p string, fi fs.FileInfo) ([]byte, error) {
	if fi.Mode()&fs.ModeSymlink != 0 {
		target, err := os.Readlink(r.Abs(p))
		if err != nil {
			return nil, err
		}
		return []byte(filepath.ToSlash(target)), nil
	}
	return os.ReadFile(r.Abs(p))
}

// HashWorkFile computes the blob ID a working tree file would have.
func (r *Repo) HashWorkFile(p string, fi fs.FileInfo) (object.ID, error) {
	data, err := r.ReadWorkFile(p, fi)
	if err != nil {
		return object.ZeroID, err
	}
	return object.Hash(object.TypeBlob, data), nil
}

// workMode returns the index mode for a working tree file, honoring
// core.fileMode = false by keeping the mode already staged.
func (r *Repo) workMode(fi fs.FileInfo, old *index.Entry) object.Mode {
	m := index.ModeFromFileInfo(fi)
	if m != object.ModeSymlink && !r.Config.Bool("core.filemode", true) {
		if old != nil && old.Mode.IsRegular() {
			return old.Mode
		}
		return object.ModeFile
	}
	return m
}

// EntryClean reports whether the working tree file matches index entry e,
// using cached stat data where it is trustworthy and the content otherwise.
func (r *Repo) EntryClean(e *index.Entry, fi fs.FileInfo, stampSec, stampNsec uint32) (bool, error) {
	if r.workMode(fi, e) != e.Mode {
		return false, nil
	}
	if e.StatMatches(fi) && !e.IsRacy(stampSec, stampNsec) {
		return true, nil
	}
	if uint32(fi.Size()) != e.Size && e.Size != 0 {
		return false, nil
	}
	id, err := r.HashWorkFile(e.Path, fi)
	if err != nil {
		return false, err
	}
	return id == e.ID, nil
}

// Stage writes the working tree file p as a blob and records it in ix.
// An unchanged file (by stat data) is not rehashed.
func (r *Repo) Stage(ix *index.Index, p string, fi fs.FileInfo, stampSec, stampNsec uint32) error {
	if err := index.CheckPath(p); err != nil {
		return err
	}
	old := ix.Get(p)
	if old != nil && old.Mode == r.workMode(fi, old) && old.StatMatches(fi) && !old.IsRacy(stampSec, stampNsec) &&
		old.ExtFlags&index.ExtIntentToAdd == 0 {
		return nil
	}
	data, err := r.ReadWorkFile(p, fi)
	if err != nil {
		return err
	}
	id, err := r.Objects.Write(object.TypeBlob, data)
	if err != nil {
		return err
	}
	e := &index.Entry{Path: p, ID: id}
	e.SetStat(fi)
	e.Mode = r.workMode(fi, old)
	ix.Add(e)
	return nil
}

// WriteTree writes the tree objects for the stage-0 entries of ix and
// returns the root tree ID.
func (r *Repo) WriteTree(ix *index.Index) (object.ID, error) {
	if ix.Unmerged() {
		return object.ZeroID, fmt.Errorf("the index has unmerged entries; cannot write a tree")
	}
	for _, e := range ix.Entries {
		if e.ExtFlags&index.ExtIntentToAdd != 0 {
			return object.ZeroID, fmt.Errorf("'%s' is only marked intent-to-add; add it before committing", e.Path)
		}
	}
	id, _, err := r.writeTreeLevel(ix.Entries, "")
	return id, err
}

// writeTreeLevel writes the tree for the entries under dir (all of which
// start with dir) and returns its ID and the number of entries consumed.
func (r *Repo) writeTreeLevel(entries []*index.Entry, dir string) (object.ID, int, error) {
	t := &object.Tree{}
	i := 0
	for i < len(entries) {
		e := entries[i]
		if !strings.HasPrefix(e.Path, dir) {
			break
		}
		rest := e.Path[len(dir):]
		if slash := strings.IndexByte(rest, '/'); slash >= 0 {
			name := rest[:slash]
			sub, n, err := r.writeTreeLevel(entries[i:], dir+name+"/")
			if err != nil {
				return object.ZeroID, 0, err
			}
			t.Entries = append(t.Entries, object.TreeEntry{Mode: object.ModeDir, Name: name, ID: sub})
			i += n
			continue
		}
		t.Entries = append(t.Entries, object.TreeEntry{Mode: e.Mode.Normalize(), Name: rest, ID: e.ID})
		i++
	}
	t.Sort()
	id, err := r.Objects.Write(object.TypeTree, t.Encode())
	return id, i, err
}

// FlatEntry is a file in a flattened tree.
type FlatEntry struct {
	Path string
	Mode object.Mode
	ID   object.ID
}

// FlattenTree lists every non-tree entry reachable from tree id, with full
// paths, in index order. A zero id is the empty tree.
func (r *Repo) FlattenTree(id object.ID) ([]FlatEntry, error) {
	var out []FlatEntry
	if id.IsZero() {
		return out, nil
	}
	var walk func(id object.ID, prefix string, depth int) error
	walk = func(id object.ID, prefix string, depth int) error {
		if depth > 4096 {
			return fmt.Errorf("tree %s nests too deeply", id)
		}
		t, err := r.ReadTree(id)
		if err != nil {
			return err
		}
		for _, e := range t.Entries {
			p := prefix + e.Name
			if e.Mode.IsDir() {
				if err := walk(e.ID, p+"/", depth+1); err != nil {
					return err
				}
				continue
			}
			out = append(out, FlatEntry{Path: p, Mode: e.Mode, ID: e.ID})
		}
		return nil
	}
	if err := walk(id, "", 0); err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

// TreeMap flattens a tree into a map keyed by path.
func (r *Repo) TreeMap(id object.ID) (map[string]FlatEntry, error) {
	flat, err := r.FlattenTree(id)
	if err != nil {
		return nil, err
	}
	m := make(map[string]FlatEntry, len(flat))
	for _, f := range flat {
		m[f.Path] = f
	}
	return m, nil
}

// removeEmptyParents deletes now-empty directories above repository path
// p, stopping at the work tree root.
func (r *Repo) removeEmptyParents(p string) {
	for d := path.Dir(p); d != "." && d != "/"; d = path.Dir(d) {
		if os.Remove(r.Abs(d)) != nil {
			return
		}
	}
}
