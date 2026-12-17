package repo

import (
	"fmt"
	"io"
	"os"

	"minigit/internal/index"
	"minigit/internal/object"
)

// AddOptions selects git add's behavior.
type AddOptions struct {
	Update bool // -u: only update tracked files
	Force  bool // -f: add ignored files too
	DryRun bool
	Out    io.Writer // where "add 'x'" lines go with -v or -n; nil for quiet
}

// Add stages the files selected by specs (repository-relative pathspecs;
// "" is the whole tree). Like git 2.x, it also stages the deletion of
// tracked files under the pathspecs that are gone from the work tree.
func (r *Repo) Add(specs []string, opt AddOptions) error {
	lk, err := r.LockIndex()
	if err != nil {
		return err
	}
	defer lk.Rollback()
	ix := lk.Index
	sec, nsec := r.IndexStamp()
	ign, err := r.NewIgnorer()
	if err != nil {
		return err
	}
	type found struct {
		files []WorkFile
	}
	results := make([]found, len(specs))
	for i, spec := range specs {
		files, err := r.WalkFiles(spec, nil)
		if err != nil {
			return err
		}
		// Ignored files are only added when tracked, named explicitly, or forced.
		var kept []WorkFile
		explicitIgnored := false
		for _, f := range files {
			if !opt.Force && ix.Get(f.Path) == nil && ign.IgnoredPath(f.Path) {
				if f.Path == spec {
					explicitIgnored = true
				}
				continue
			}
			kept = append(kept, f)
		}
		if explicitIgnored {
			return fmt.Errorf("the path '%s' is ignored by one of your .gitignore files; use -f to add it", spec)
		}
		tracked := spec == "" || ix.Has(spec) || ix.HasDir(spec)
		if len(files) == 0 && !tracked {
			if _, err := os.Lstat(r.Abs(spec)); err == nil && spec != "" {
				// An empty directory or only ignored files: nothing to do.
				results[i] = found{}
				continue
			}
			return fmt.Errorf("pathspec '%s' did not match any files", spec)
		}
		results[i] = found{files: kept}
	}
	say := func(verb, p string) {
		if opt.Out != nil {
			fmt.Fprintf(opt.Out, "%s '%s'\n", verb, p)
		}
	}
	for i, spec := range specs {
		onDisk := map[string]bool{}
		for _, f := range results[i].files {
			onDisk[f.Path] = true
			if opt.Update && ix.Get(f.Path) == nil {
				continue
			}
			if opt.DryRun {
				if e := ix.Get(f.Path); e == nil || !r.mustClean(e, f, sec, nsec) {
					say("add", f.Path)
				}
				continue
			}
			before := ix.Get(f.Path)
			var oldID object.ID
			if before != nil {
				oldID = before.ID
			}
			if err := r.Stage(ix, f.Path, f.Info, sec, nsec); err != nil {
				return err
			}
			if after := ix.Get(f.Path); before == nil || after.ID != oldID || after.Mode != before.Mode {
				say("add", f.Path)
			}
		}
		// Stage deletions of tracked files under the pathspec.
		var gone []string
		for _, e := range ix.Entries {
			if Matches(spec, e.Path) && !onDisk[e.Path] {
				if fi, err := os.Lstat(r.Abs(e.Path)); err == nil && !fi.IsDir() {
					continue // present but excluded (e.g. a different file type)
				}
				gone = append(gone, e.Path)
			}
		}
		for _, p := range gone {
			say("remove", p)
			if !opt.DryRun {
				ix.Remove(p)
			}
		}
	}
	if opt.DryRun {
		return nil
	}
	return lk.Commit()
}

func (r *Repo) mustClean(e *index.Entry, f WorkFile, sec, nsec uint32) bool {
	ok, err := r.EntryClean(e, f.Info, sec, nsec)
	return err == nil && ok
}

// RmOptions selects git rm's behavior.
type RmOptions struct {
	Cached    bool
	Force     bool
	Recursive bool
	Quiet     bool
	Out       io.Writer
}

// Rm removes the paths selected by specs from the index and, unless
// Cached, from the work tree, refusing to lose uncommitted changes
// unless Force.
func (r *Repo) Rm(specs []string, opt RmOptions) error {
	lk, err := r.LockIndex()
	if err != nil {
		return err
	}
	defer lk.Rollback()
	ix := lk.Index
	headTree, err := r.HeadTree()
	if err != nil {
		return err
	}
	head, err := r.TreeMap(headTree)
	if err != nil {
		return err
	}
	sec, nsec := r.IndexStamp()
	var targets []*index.Entry
	seen := map[string]bool{}
	for _, spec := range specs {
		matched := false
		for _, e := range ix.Entries {
			if !Matches(spec, e.Path) {
				continue
			}
			if e.Path != spec && !opt.Recursive {
				return fmt.Errorf("not removing '%s' recursively without -r", spec)
			}
			matched = true
			if !seen[e.Path] {
				seen[e.Path] = true
				targets = append(targets, e)
			}
		}
		if !matched {
			return fmt.Errorf("pathspec '%s' did not match any files", spec)
		}
	}
	if !opt.Force {
		var staged, local, both []string
		for _, e := range targets {
			h, inHead := head[e.Path]
			stagedDiff := !inHead || h.ID != e.ID || h.Mode != e.Mode
			worktreeDiff := false
			if fi, err := os.Lstat(r.Abs(e.Path)); err == nil && !fi.IsDir() {
				clean, err := r.EntryClean(e, fi, sec, nsec)
				if err != nil {
					return err
				}
				worktreeDiff = !clean
			}
			switch {
			case opt.Cached:
				if stagedDiff && worktreeDiff {
					both = append(both, e.Path)
				}
			case stagedDiff && worktreeDiff:
				both = append(both, e.Path)
			case stagedDiff && inHead:
				staged = append(staged, e.Path)
			case stagedDiff && !inHead:
				staged = append(staged, e.Path)
			case worktreeDiff:
				local = append(local, e.Path)
			}
		}
		if msg := rmRefusal(both, staged, local, opt.Cached); msg != "" {
			return fmt.Errorf("%s", msg)
		}
	}
	for _, e := range targets {
		if !opt.Quiet && opt.Out != nil {
			fmt.Fprintf(opt.Out, "rm '%s'\n", e.Path)
		}
		ix.Remove(e.Path)
	}
	if err := lk.Commit(); err != nil {
		return err
	}
	if !opt.Cached {
		for _, e := range targets {
			if err := os.Remove(r.Abs(e.Path)); err != nil && !os.IsNotExist(err) {
				return err
			}
			r.removeEmptyParents(e.Path)
		}
	}
	return nil
}

func rmRefusal(both, staged, local []string, cached bool) string {
	list := func(ps []string) string {
		s := ""
		for _, p := range ps {
			s += "\n    " + p
		}
		return s
	}
	switch {
	case len(both) > 0:
		return "the following file has staged content different from both the\nfile and the HEAD:" + list(both) +
			"\n(use -f to force removal)"
	case len(staged) > 0:
		return "the following file has changes staged in the index:" + list(staged) +
			"\n(use --cached to keep the file, or -f to force removal)"
	case len(local) > 0:
		return "the following file has local modifications:" + list(local) +
			"\n(use --cached to keep the file, or -f to force removal)"
	}
	return ""
}
