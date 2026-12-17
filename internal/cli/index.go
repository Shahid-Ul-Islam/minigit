package cli

import (
	"fmt"
	"strings"

	"minigit/internal/object"
	"minigit/internal/quote"
	"minigit/internal/repo"
)

func init() {
	register("add", "minigit add [-A | -u] [-f] [-n] [-v] [--] <pathspec>...", cmdAdd)
	register("rm", "minigit rm [-r] [--cached] [-f] [-q] [--] <pathspec>...", cmdRm)
	register("ls-files", "minigit ls-files [-s]", cmdLsFiles)
	register("ls-tree", "minigit ls-tree [-r] [-t] [--name-only] <tree-ish>", cmdLsTree)
	register("write-tree", "minigit write-tree", cmdWriteTree)
}

// splitArgs separates option arguments from paths, honoring "--".
func splitArgs(args []string) (opts, paths []string) {
	for i, a := range args {
		if a == "--" {
			return opts, append(paths, args[i+1:]...)
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			opts = append(opts, a)
		} else {
			paths = append(paths, a)
		}
	}
	return opts, paths
}

// expandShort turns "-rf" into "-r", "-f".
func expandShort(opts []string) []string {
	var out []string
	for _, o := range opts {
		if len(o) > 2 && o[0] == '-' && o[1] != '-' {
			for _, c := range o[1:] {
				out = append(out, "-"+string(c))
			}
			continue
		}
		out = append(out, o)
	}
	return out
}

func cmdAdd(e *env, args []string) error {
	opts, paths := splitArgs(args)
	var o repo.AddOptions
	all, verbose := false, false
	for _, a := range expandShort(opts) {
		switch a {
		case "-A", "--all":
			all = true
		case "-u", "--update":
			o.Update = true
		case "-f", "--force":
			o.Force = true
		case "-n", "--dry-run":
			o.DryRun = true
		case "-v", "--verbose":
			verbose = true
		default:
			return usagef("unknown option '%s'", a)
		}
	}
	r, err := openRepo()
	if err != nil {
		return err
	}
	if verbose || o.DryRun {
		o.Out = e.stdout
	}
	if len(paths) == 0 {
		if !all && !o.Update {
			fmt.Fprintln(e.stderr, "Nothing specified, nothing added.")
			return nil
		}
		paths = []string{":/"}
	}
	var specs []string
	for _, p := range paths {
		if p == ":/" {
			specs = append(specs, "")
			continue
		}
		s, err := r.Pathspec(p)
		if err != nil {
			return err
		}
		specs = append(specs, s)
	}
	return r.Add(specs, o)
}

func cmdRm(e *env, args []string) error {
	opts, paths := splitArgs(args)
	var o repo.RmOptions
	for _, a := range expandShort(opts) {
		switch a {
		case "-r":
			o.Recursive = true
		case "--cached":
			o.Cached = true
		case "-f", "--force":
			o.Force = true
		case "-q", "--quiet":
			o.Quiet = true
		default:
			return usagef("unknown option '%s'", a)
		}
	}
	if len(paths) == 0 {
		return usagef("no pathspec given")
	}
	r, err := openRepo()
	if err != nil {
		return err
	}
	specs, err := r.Pathspecs(paths)
	if err != nil {
		return err
	}
	o.Out = e.stdout
	return r.Rm(specs, o)
}

func cmdLsFiles(e *env, args []string) error {
	opts, paths := splitArgs(args)
	stage := false
	for _, a := range opts {
		switch a {
		case "-s", "--stage":
			stage = true
		case "-c", "--cached":
		default:
			return usagef("unknown option '%s'", a)
		}
	}
	r, err := openRepo()
	if err != nil {
		return err
	}
	prefix, err := r.Prefix()
	if err != nil {
		return err
	}
	specs := []string{strings.TrimSuffix(prefix, "/")}
	if len(paths) > 0 {
		if specs, err = r.Pathspecs(paths); err != nil {
			return err
		}
	}
	ix, err := r.LoadIndex()
	if err != nil {
		return err
	}
	for _, ent := range ix.Entries {
		if !repo.MatchesAny(specs, ent.Path) {
			continue
		}
		name := quote.C(repo.Relative(prefix, ent.Path))
		if stage {
			fmt.Fprintf(e.stdout, "%06o %s %d\t%s\n", uint32(ent.Mode), ent.ID, ent.Stage, name)
		} else {
			fmt.Fprintln(e.stdout, name)
		}
	}
	return nil
}

func cmdLsTree(e *env, args []string) error {
	opts, rest := splitArgs(args)
	recursive, showTrees, nameOnly := false, false, false
	for _, a := range expandShort(opts) {
		switch a {
		case "-r":
			recursive = true
		case "-t":
			showTrees = true
		case "--name-only", "--name-status":
			nameOnly = true
		default:
			return usagef("unknown option '%s'", a)
		}
	}
	if len(rest) != 1 {
		return usagef("expected one tree-ish")
	}
	r, err := openRepo()
	if err != nil {
		return err
	}
	tid, err := r.ResolveTree(rest[0])
	if err != nil {
		return err
	}
	var walk func(id object.ID, prefix string) error
	walk = func(id object.ID, prefix string) error {
		t, err := r.ReadTree(id)
		if err != nil {
			return err
		}
		for _, ent := range t.Entries {
			p := prefix + ent.Name
			if ent.Mode.IsDir() && recursive {
				if showTrees {
					printTreeLine(e, ent, p, nameOnly)
				}
				if err := walk(ent.ID, p+"/"); err != nil {
					return err
				}
				continue
			}
			printTreeLine(e, ent, p, nameOnly)
		}
		return nil
	}
	return walk(tid, "")
}

func printTreeLine(e *env, ent object.TreeEntry, p string, nameOnly bool) {
	if nameOnly {
		fmt.Fprintln(e.stdout, quote.C(p))
		return
	}
	fmt.Fprintf(e.stdout, "%s %s %s\t%s\n", ent.Mode, ent.Mode.ObjectType(), ent.ID, quote.C(p))
}

func cmdWriteTree(e *env, args []string) error {
	if len(args) != 0 {
		return usagef("write-tree takes no arguments")
	}
	r, err := openRepo()
	if err != nil {
		return err
	}
	ix, err := r.LoadIndex()
	if err != nil {
		return err
	}
	id, err := r.WriteTree(ix)
	if err != nil {
		return err
	}
	fmt.Fprintln(e.stdout, id)
	return nil
}
