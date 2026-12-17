package cli

import (
	"bytes"
	"fmt"
	"io"
	"strconv"
	"strings"

	"minigit/internal/diff"
	"minigit/internal/object"
	"minigit/internal/quote"
	"minigit/internal/repo"
)

func init() {
	register("diff", "minigit diff [--cached] [-U<n>] [--name-only | --name-status | --stat] [--exit-code | --quiet] [<commit> [<commit>]] [-- <path>...]", cmdDiff)
}

// diffOptions controls how changes are printed.
type diffOptions struct {
	context  int
	format   string // "patch", "name-only", "name-status", "stat"
	quiet    bool
	exitCode bool
}

func cmdDiff(e *env, args []string) error {
	o := diffOptions{context: 3, format: "patch"}
	cached := false
	var revs, paths []string
	dashdash := false
	var free []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if dashdash {
			paths = append(paths, a)
			continue
		}
		if v, n, ok, err := optValue(args, i, "-U", "--unified"); ok {
			if err != nil {
				return err
			}
			c, err := strconv.Atoi(v)
			if err != nil || c < 0 {
				return usagef("invalid context length '%s'", v)
			}
			o.context = c
			i += n
			continue
		}
		switch a {
		case "--":
			dashdash = true
		case "--cached", "--staged":
			cached = true
		case "--name-only":
			o.format = "name-only"
		case "--name-status":
			o.format = "name-status"
		case "--stat":
			o.format = "stat"
		case "--quiet":
			o.quiet, o.exitCode = true, true
		case "--exit-code":
			o.exitCode = true
		case "-p", "--patch", "--no-color", "--no-ext-diff", "--no-renames":
		default:
			if strings.HasPrefix(a, "-") {
				return usagef("unknown option '%s'", a)
			}
			free = append(free, a)
		}
	}
	r, err := openRepo()
	if err != nil {
		return err
	}
	// Without "--", leading arguments that name revisions are revisions.
	for i, a := range free {
		if dashdash {
			revs = free
			break
		}
		if _, err := resolveDiffRev(r, a); err == nil {
			revs = append(revs, a)
			continue
		}
		paths = append(paths, free[i:]...)
		break
	}
	if len(revs) == 1 {
		if x, y, ok := strings.Cut(revs[0], ".."); ok {
			if x == "" {
				x = "HEAD"
			}
			if y == "" {
				y = "HEAD"
			}
			revs = []string{x, y}
		}
	}
	var specs []string
	if len(paths) > 0 {
		if specs, err = r.Pathspecs(paths); err != nil {
			return err
		}
	}
	ix, err := r.LoadIndex()
	if err != nil {
		return err
	}
	treeView := func(rev string) (*repo.View, error) {
		tid, err := resolveDiffRev(r, rev)
		if err != nil {
			return nil, err
		}
		return r.TreeView(tid)
	}
	headView := func() (*repo.View, error) {
		h, err := r.ReadHead()
		if err != nil {
			return nil, err
		}
		if h.Unborn() {
			return r.TreeView(object.ZeroID)
		}
		return treeView("HEAD")
	}
	var a, b *repo.View
	switch {
	case len(revs) > 2:
		return usagef("too many revisions")
	case len(revs) == 2:
		if cached {
			return usagef("--cached takes at most one revision")
		}
		if a, err = treeView(revs[0]); err != nil {
			return err
		}
		if b, err = treeView(revs[1]); err != nil {
			return err
		}
	case cached:
		if len(revs) == 1 {
			a, err = treeView(revs[0])
		} else {
			a, err = headView()
		}
		if err != nil {
			return err
		}
		b = repo.IndexView(ix)
	case len(revs) == 1:
		if a, err = treeView(revs[0]); err != nil {
			return err
		}
		if b, err = r.WorkView(ix); err != nil {
			return err
		}
	default:
		a = repo.IndexView(ix)
		if b, err = r.WorkView(ix); err != nil {
			return err
		}
	}
	changes := repo.Changes(a, b, specs)
	if !o.quiet {
		if err := printChanges(e.stdout, r, a, b, changes, o); err != nil {
			return err
		}
	}
	if o.exitCode && len(changes) > 0 {
		return &exitError{code: 1}
	}
	return nil
}

func resolveDiffRev(r *repo.Repo, rev string) (object.ID, error) {
	if x, y, ok := strings.Cut(rev, ".."); ok {
		if x != "" {
			if _, err := r.ResolveTree(x); err != nil {
				return object.ZeroID, err
			}
		}
		if y == "" {
			y = "HEAD"
		}
		return r.ResolveTree(y)
	}
	return r.ResolveTree(rev)
}

func kindOf(m object.Mode) int {
	switch {
	case m.IsSymlink():
		return 1
	case m.IsGitlink():
		return 2
	}
	return 0
}

func printChanges(w io.Writer, r *repo.Repo, a, b *repo.View, changes []repo.Change, o diffOptions) error {
	switch o.format {
	case "name-only":
		for _, c := range changes {
			fmt.Fprintln(w, quote.C(c.Path))
		}
		return nil
	case "name-status":
		for _, c := range changes {
			s := "M"
			switch {
			case c.Added():
				s = "A"
			case c.Deleted():
				s = "D"
			case kindOf(c.Old.Mode) != kindOf(c.New.Mode):
				s = "T"
			}
			fmt.Fprintf(w, "%s\t%s\n", s, quote.C(c.Path))
		}
		return nil
	case "stat":
		return printStat(w, r, a, b, changes)
	}
	var buf bytes.Buffer
	for _, c := range changes {
		// A change of file type is shown as a deletion and an addition.
		if !c.Added() && !c.Deleted() && kindOf(c.Old.Mode) != kindOf(c.New.Mode) {
			if err := writeFileDiff(&buf, r, a, b, repo.Change{Path: c.Path, Old: c.Old}, o.context); err != nil {
				return err
			}
			if err := writeFileDiff(&buf, r, a, b, repo.Change{Path: c.Path, New: c.New}, o.context); err != nil {
				return err
			}
			continue
		}
		if err := writeFileDiff(&buf, r, a, b, c, o.context); err != nil {
			return err
		}
	}
	_, err := w.Write(buf.Bytes())
	return err
}

// writeFileDiff writes one file's change in git's extended diff format.
func writeFileDiff(w *bytes.Buffer, r *repo.Repo, a, b *repo.View, c repo.Change, context int) error {
	aName, bName := quote.Prefixed("a/", c.Path), quote.Prefixed("b/", c.Path)
	fmt.Fprintf(w, "diff --git %s %s\n", aName, bName)
	var oldData, newData []byte
	var err error
	if !c.Added() {
		if oldData, err = r.Content(a, c.Old); err != nil {
			return err
		}
	}
	if !c.Deleted() {
		if newData, err = r.Content(b, c.New); err != nil {
			return err
		}
	}
	oldLabel, newLabel := aName, bName
	switch {
	case c.Added():
		fmt.Fprintf(w, "new file mode %06o\n", uint32(c.New.Mode))
		fmt.Fprintf(w, "index %s..%s\n", object.ZeroID.Short(7), c.New.ID.Short(7))
		oldLabel = "/dev/null"
		if len(newData) == 0 {
			return nil
		}
	case c.Deleted():
		fmt.Fprintf(w, "deleted file mode %06o\n", uint32(c.Old.Mode))
		fmt.Fprintf(w, "index %s..%s\n", c.Old.ID.Short(7), object.ZeroID.Short(7))
		newLabel = "/dev/null"
		if len(oldData) == 0 {
			return nil
		}
	default:
		if c.Old.Mode != c.New.Mode {
			fmt.Fprintf(w, "old mode %06o\nnew mode %06o\n", uint32(c.Old.Mode), uint32(c.New.Mode))
		}
		if c.Old.ID == c.New.ID {
			return nil
		}
		if c.Old.Mode == c.New.Mode {
			fmt.Fprintf(w, "index %s..%s %06o\n", c.Old.ID.Short(7), c.New.ID.Short(7), uint32(c.New.Mode))
		} else {
			fmt.Fprintf(w, "index %s..%s\n", c.Old.ID.Short(7), c.New.ID.Short(7))
		}
	}
	if diff.IsBinary(oldData) || diff.IsBinary(newData) {
		fmt.Fprintf(w, "Binary files %s and %s differ\n", oldLabel, newLabel)
		return nil
	}
	// Like git, end names containing a space with a tab so that GNU patch
	// does not take the rest of the line as a timestamp.
	tab := func(name string) string {
		if strings.Contains(name, " ") {
			return name + "\t"
		}
		return name
	}
	fmt.Fprintf(w, "--- %s\n+++ %s\n", tab(oldLabel), tab(newLabel))
	_, err = diff.Unified(w, oldData, newData, context)
	return err
}

// statLine is one file's entry in a diffstat.
type statLine struct {
	name             string
	add, del         int
	binary           bool
	sameContent      bool
	oldSize, newSize int
}

func collectStats(r *repo.Repo, a, b *repo.View, changes []repo.Change) ([]statLine, error) {
	var out []statLine
	for _, c := range changes {
		var oldData, newData []byte
		var err error
		if !c.Added() {
			if oldData, err = r.Content(a, c.Old); err != nil {
				return nil, err
			}
		}
		if !c.Deleted() {
			if newData, err = r.Content(b, c.New); err != nil {
				return nil, err
			}
		}
		s := statLine{name: c.Path, oldSize: len(oldData), newSize: len(newData),
			sameContent: !c.Added() && !c.Deleted() && c.Old.ID == c.New.ID && !b.FromDisk(c.Path)}
		if diff.IsBinary(oldData) || diff.IsBinary(newData) {
			s.binary = true
		} else {
			st := diff.Count(oldData, newData)
			s.add, s.del = st.Added, st.Deleted
		}
		out = append(out, s)
	}
	return out, nil
}

// summaryLine formats git's " N files changed, X insertions(+), Y
// deletions(-)" line.
func summaryLine(stats []statLine) string {
	add, del := 0, 0
	for _, s := range stats {
		add += s.add
		del += s.del
	}
	plural := func(n int, one, many string) string {
		if n == 1 {
			return one
		}
		return many
	}
	out := fmt.Sprintf(" %d %s changed", len(stats), plural(len(stats), "file", "files"))
	if add > 0 || del == 0 {
		out += fmt.Sprintf(", %d %s(+)", add, plural(add, "insertion", "insertions"))
	}
	if del > 0 || add == 0 {
		out += fmt.Sprintf(", %d %s(-)", del, plural(del, "deletion", "deletions"))
	}
	return out
}

func printStat(w io.Writer, r *repo.Repo, a, b *repo.View, changes []repo.Change) error {
	stats, err := collectStats(r, a, b, changes)
	if err != nil || len(stats) == 0 {
		return err
	}
	width := 0
	maxChange := 0
	for _, s := range stats {
		if n := len(quote.C(s.name)); n > width {
			width = n
		}
		if s.add+s.del > maxChange {
			maxChange = s.add + s.del
		}
	}
	countWidth := len(strconv.Itoa(maxChange))
	for _, s := range stats {
		if s.binary && countWidth < 3 {
			countWidth = 3 // room for "Bin"
		}
	}
	for _, s := range stats {
		if s.binary && s.sameContent {
			// Mode-only change: git prints no sizes.
			fmt.Fprintf(w, " %-*s | %*s\n", width, quote.C(s.name), countWidth, "Bin")
			continue
		}
		if s.binary {
			fmt.Fprintf(w, " %-*s | %*s %d -> %d bytes\n", width, quote.C(s.name), countWidth, "Bin", s.oldSize, s.newSize)
			continue
		}
		if s.add+s.del == 0 {
			fmt.Fprintf(w, " %-*s | %*d\n", width, quote.C(s.name), countWidth, 0)
			continue
		}
		bar := strings.Repeat("+", s.add) + strings.Repeat("-", s.del)
		if len(bar) > 50 {
			scale := float64(50) / float64(maxChange)
			bar = strings.Repeat("+", int(float64(s.add)*scale+0.5)) + strings.Repeat("-", int(float64(s.del)*scale+0.5))
		}
		fmt.Fprintf(w, " %-*s | %*d %s\n", width, quote.C(s.name), countWidth, s.add+s.del, bar)
	}
	fmt.Fprintln(w, summaryLine(stats))
	return nil
}
