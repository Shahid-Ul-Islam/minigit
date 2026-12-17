package repo

import (
	"os"
	"sort"

	"minigit/internal/index"
	"minigit/internal/object"
)

// View is one side of a diff: a set of files with modes and blob IDs,
// whose content comes from the object database or the work tree.
type View struct {
	Entries map[string]FlatEntry
	work    map[string][]byte // work tree content, when read from disk
}

// TreeView is the content of a tree (zero ID: empty).
func (r *Repo) TreeView(tree object.ID) (*View, error) {
	m, err := r.TreeMap(tree)
	if err != nil {
		return nil, err
	}
	return &View{Entries: m}, nil
}

// IndexView is the stage-0 content of the index.
func IndexView(ix *index.Index) *View {
	v := &View{Entries: map[string]FlatEntry{}}
	for _, e := range ix.Entries {
		if e.Stage == 0 {
			v.Entries[e.Path] = FlatEntry{Path: e.Path, Mode: e.Mode, ID: e.ID}
		}
	}
	return v
}

// WorkView is the work tree content of the paths tracked in ix. Files
// whose stat data shows them unchanged are not read.
func (r *Repo) WorkView(ix *index.Index) (*View, error) {
	v := &View{Entries: map[string]FlatEntry{}, work: map[string][]byte{}}
	sec, nsec := r.IndexStamp()
	for _, e := range ix.Entries {
		if e.Stage != 0 {
			continue
		}
		fi, err := r.Lstat(e.Path)
		if IsLoop(err) {
			// git skips such paths; treat them as unchanged.
			v.Entries[e.Path] = FlatEntry{Path: e.Path, Mode: e.Mode, ID: e.ID}
			continue
		}
		if err != nil || fi.IsDir() || !(fi.Mode().IsRegular() || fi.Mode()&os.ModeSymlink != 0) {
			continue // deleted in the work tree
		}
		mode := r.workMode(fi, e)
		if mode == e.Mode && e.StatMatches(fi) && !e.IsRacy(sec, nsec) {
			v.Entries[e.Path] = FlatEntry{Path: e.Path, Mode: e.Mode, ID: e.ID}
			continue
		}
		data, err := r.ReadWorkFile(e.Path, fi)
		if err != nil {
			return nil, err
		}
		v.Entries[e.Path] = FlatEntry{Path: e.Path, Mode: mode, ID: object.Hash(object.TypeBlob, data)}
		v.work[e.Path] = data
	}
	return v, nil
}

// FromDisk reports whether the view's entry for path was read from the
// work tree, in which case git does not consider its object ID known.
func (v *View) FromDisk(path string) bool {
	_, ok := v.work[path]
	return ok
}

// Content returns the content of a file in the view.
func (r *Repo) Content(v *View, e FlatEntry) ([]byte, error) {
	if data, ok := v.work[e.Path]; ok {
		return data, nil
	}
	return r.ReadObject(e.ID, object.TypeBlob)
}

// Change is a path that differs between two views. A missing side has a
// zero Mode.
type Change struct {
	Path     string
	Old, New FlatEntry
}

// Added reports whether the path exists only on the new side.
func (c Change) Added() bool { return c.Old.Mode == 0 }

// Deleted reports whether the path exists only on the old side.
func (c Change) Deleted() bool { return c.New.Mode == 0 }

// Changes lists the paths selected by specs (nil for all) that differ
// between a and b, sorted by path.
func Changes(a, b *View, specs []string) []Change {
	var out []Change
	seen := map[string]bool{}
	consider := func(p string) {
		if seen[p] || (specs != nil && !MatchesAny(specs, p)) {
			return
		}
		seen[p] = true
		x, xok := a.Entries[p]
		y, yok := b.Entries[p]
		if xok && yok && x.ID == y.ID && x.Mode == y.Mode {
			return
		}
		out = append(out, Change{Path: p, Old: x, New: y})
	}
	for p := range a.Entries {
		consider(p)
	}
	for p := range b.Entries {
		consider(p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}
