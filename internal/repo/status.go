package repo

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"minigit/internal/index"
	"minigit/internal/object"
)

// StatusEntry is a changed tracked path. Staged compares HEAD with the
// index and Unstaged compares the index with the work tree; each is one of
// ' ', 'M', 'A', 'D', 'T' (type change) or, for unmerged paths, the
// two-letter code split across both.
type StatusEntry struct {
	Path     string
	Staged   byte
	Unstaged byte
}

// Status is the state of the work tree and index relative to HEAD.
type Status struct {
	Head      Head
	Entries   []StatusEntry
	Untracked []string // directories end in "/"
}

// UntrackedMode selects how untracked files are reported.
type UntrackedMode int

// Untracked file modes, as in git status -u.
const (
	UntrackedNormal UntrackedMode = iota // collapse wholly untracked directories
	UntrackedAll                         // list every file
	UntrackedNo                          // do not look for untracked files
)

func kind(m object.Mode) int {
	switch {
	case m.IsSymlink():
		return 1
	case m.IsGitlink():
		return 2
	}
	return 0
}

// unmergedCode maps the stages present for a path to git's XY code.
func unmergedCode(stages [4]bool) (byte, byte) {
	switch {
	case stages[1] && stages[2] && stages[3]:
		return 'U', 'U'
	case !stages[1] && stages[2] && stages[3]:
		return 'A', 'A'
	case stages[1] && stages[2]:
		return 'U', 'D'
	case stages[1] && stages[3]:
		return 'D', 'U'
	case stages[2]:
		return 'A', 'U'
	case stages[3]:
		return 'U', 'A'
	}
	return 'D', 'D'
}

// Status computes the repository status. Index entries found clean by
// content but with stale stat data are refreshed in the index file when
// its lock can be taken.
func (r *Repo) Status(mode UntrackedMode) (*Status, error) {
	head, err := r.ReadHead()
	if err != nil {
		return nil, err
	}
	var headTree object.ID
	if !head.Unborn() {
		c, err := r.ReadCommit(head.ID)
		if err != nil {
			return nil, err
		}
		headTree = c.Tree
	}
	headMap, err := r.TreeMap(headTree)
	if err != nil {
		return nil, err
	}
	lk, lockErr := r.LockIndex()
	var ix *index.Index
	if lockErr == nil {
		defer lk.Rollback()
		ix = lk.Index
	} else if ix, err = r.LoadIndex(); err != nil {
		return nil, err
	}
	sec, nsec := r.IndexStamp()
	st := &Status{Head: head}
	byPath := map[string]*StatusEntry{}
	get := func(p string) *StatusEntry {
		e := byPath[p]
		if e == nil {
			e = &StatusEntry{Path: p, Staged: ' ', Unstaged: ' '}
			byPath[p] = e
		}
		return e
	}
	refreshed := false
	var stages map[string]*[4]bool
	for _, e := range ix.Entries {
		if e.Stage != 0 {
			if stages == nil {
				stages = map[string]*[4]bool{}
			}
			if stages[e.Path] == nil {
				stages[e.Path] = &[4]bool{}
			}
			stages[e.Path][e.Stage] = true
			continue
		}
		// Staged: HEAD versus index.
		h, inHead := headMap[e.Path]
		switch {
		case e.ExtFlags&index.ExtIntentToAdd != 0:
		case !inHead:
			get(e.Path).Staged = 'A'
		case kind(h.Mode) != kind(e.Mode):
			get(e.Path).Staged = 'T'
		case h.ID != e.ID || h.Mode != e.Mode:
			get(e.Path).Staged = 'M'
		}
		// Unstaged: index versus work tree.
		fi, err := r.Lstat(e.Path)
		if IsLoop(err) {
			fmt.Fprintf(os.Stderr, "warning: %v\n", err)
			continue
		}
		if err != nil || fi.IsDir() || !(fi.Mode().IsRegular() || fi.Mode()&os.ModeSymlink != 0) {
			if err != nil && !os.IsNotExist(err) && !isNotDir(err) {
				return nil, err
			}
			get(e.Path).Unstaged = 'D'
			continue
		}
		if e.ExtFlags&index.ExtIntentToAdd != 0 {
			get(e.Path).Unstaged = 'A'
			continue
		}
		if kind(index.ModeFromFileInfo(fi)) != kind(e.Mode) {
			get(e.Path).Unstaged = 'T'
			continue
		}
		statOK := e.StatMatches(fi) && !e.IsRacy(sec, nsec)
		clean, err := r.EntryClean(e, fi, sec, nsec)
		if err != nil {
			return nil, err
		}
		if !clean {
			get(e.Path).Unstaged = 'M'
		} else if !statOK && lockErr == nil && !e.IsRacy(sec, nsec) {
			e.SetStat(fi)
			e.Mode = r.workMode(fi, e)
			refreshed = true
		}
	}
	for p, s := range stages {
		x, y := unmergedCode(*s)
		e := get(p)
		e.Staged, e.Unstaged = x, y
	}
	for p := range headMap {
		if !ix.Has(p) {
			get(p).Staged = 'D'
		}
	}
	for _, e := range byPath {
		st.Entries = append(st.Entries, *e)
	}
	sort.Slice(st.Entries, func(i, j int) bool { return st.Entries[i].Path < st.Entries[j].Path })
	if mode != UntrackedNo {
		if st.Untracked, err = r.untracked(ix, mode); err != nil {
			return nil, err
		}
	}
	if refreshed {
		if err := lk.Commit(); err != nil {
			return nil, err
		}
	}
	return st, nil
}

// untracked lists files that are neither tracked nor ignored. In normal
// mode a directory holding no tracked files is reported once as "dir/".
func (r *Repo) untracked(ix *index.Index, mode UntrackedMode) ([]string, error) {
	ign, err := r.NewIgnorer()
	if err != nil {
		return nil, err
	}
	files, err := r.WalkFiles("", ign)
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	var out []string
	for _, f := range files {
		if ix.Has(f.Path) {
			continue
		}
		name := f.Path
		if mode == UntrackedNormal {
			parts := strings.Split(f.Path, "/")
			for i := 1; i < len(parts); i++ {
				d := strings.Join(parts[:i], "/")
				if !ix.HasDir(d) {
					name = d + "/"
					break
				}
			}
		}
		// Like git's index_name_is_other, a collapsed directory "d/" is not
		// reported when "d" itself is a tracked path (a file replaced by a
		// directory shows only as deleted).
		if strings.HasSuffix(name, "/") && ix.Has(strings.TrimSuffix(name, "/")) {
			continue
		}
		if !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out, nil
}

// Clean reports whether nothing is staged or modified.
func (s *Status) Clean() bool { return len(s.Entries) == 0 }
