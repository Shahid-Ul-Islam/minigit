package cli

import (
	"fmt"
	"os"
	"strings"

	"minigit/internal/object"
	"minigit/internal/refs"
	"minigit/internal/repo"
)

func init() {
	register("branch", "minigit branch [--show-current | [-f] <name> [<start>] | (-d | -D) <name>... | -m [<old>] <new>]", cmdBranch)
	register("tag", "minigit tag [-l [<pattern>] | [-f] [-a] [-m <msg> | -F <file>] <name> [<object>] | -d <name>...]", cmdTag)
}

func cmdBranch(e *env, args []string) error {
	opts, rest := splitArgs(args)
	mode := "create"
	force := false
	for _, o := range expandShort(opts) {
		switch o {
		case "-d", "--delete":
			mode = "delete"
		case "-D":
			mode, force = "delete", true
		case "-f", "--force":
			force = true
		case "-m", "--move":
			mode = "move"
		case "-l", "--list":
			mode = "list"
		case "--show-current":
			mode = "show-current"
		default:
			return usagef("unknown option '%s'", o)
		}
	}
	r, err := openRepo()
	if err != nil {
		return err
	}
	head, err := r.ReadHead()
	if err != nil {
		return err
	}
	if mode == "create" && len(rest) == 0 {
		mode = "list"
	}
	switch mode {
	case "show-current":
		if !head.Detached() {
			fmt.Fprintln(e.stdout, head.ShortBranch())
		}
		return nil
	case "list":
		return listBranches(e, r, head, rest)
	case "delete":
		if len(rest) == 0 {
			return usagef("branch name required")
		}
		for _, name := range rest {
			ref := "refs/heads/" + name
			id, err := r.Refs.Resolve(ref)
			if err != nil {
				return fmt.Errorf("branch '%s' not found", name)
			}
			if ref == head.Branch {
				return fmt.Errorf("cannot delete branch '%s' used by worktree at '%s'", name, r.WorkTree)
			}
			if !force && !head.Unborn() {
				merged, err := r.IsAncestor(id, head.ID)
				if err != nil {
					return err
				}
				if !merged {
					return fmt.Errorf("the branch '%s' is not fully merged; if you are sure you want to delete it, run 'minigit branch -D %s'", name, name)
				}
			}
			if err := r.Refs.Delete(ref); err != nil {
				return err
			}
			fmt.Fprintf(e.stdout, "Deleted branch %s (was %s).\n", name, id.Short(7))
		}
		return nil
	case "move":
		var old, nw string
		switch len(rest) {
		case 1:
			if head.Detached() {
				return fmt.Errorf("cannot rename the current branch while not on any branch")
			}
			old, nw = head.ShortBranch(), rest[0]
		case 2:
			old, nw = rest[0], rest[1]
		default:
			return usagef("branch -m takes one or two names")
		}
		oldRef, newRef := "refs/heads/"+old, "refs/heads/"+nw
		if err := refs.CheckName(newRef); err != nil {
			return fmt.Errorf("'%s' is not a valid branch name", nw)
		}
		if r.Refs.Exists(newRef) && !force {
			return fmt.Errorf("a branch named '%s' already exists", nw)
		}
		id, err := r.Refs.Resolve(oldRef)
		switch {
		case err == nil:
			if err := r.Refs.Delete(oldRef); err != nil {
				return err
			}
			if err := r.Refs.Update(newRef, id); err != nil {
				return err
			}
		case oldRef == head.Branch && head.Unborn():
		default:
			return fmt.Errorf("no branch named '%s'", old)
		}
		if oldRef == head.Branch {
			return r.Refs.SetSymbolic("HEAD", newRef)
		}
		return nil
	}
	// create
	if len(rest) > 2 {
		return usagef("too many arguments")
	}
	name := rest[0]
	ref := "refs/heads/" + name
	if err := refs.CheckName(ref); err != nil || name == "HEAD" || strings.HasPrefix(name, "-") {
		return fmt.Errorf("'%s' is not a valid branch name", name)
	}
	start := "HEAD"
	if len(rest) == 2 {
		start = rest[1]
	}
	id, err := r.ResolveCommit(start)
	if err != nil {
		if start == "HEAD" && head.Unborn() {
			return fmt.Errorf("not a valid object name: '%s' (the current branch has no commits yet)", head.ShortBranch())
		}
		return err
	}
	if r.Refs.Exists(ref) {
		if !force {
			return fmt.Errorf("a branch named '%s' already exists", name)
		}
		if ref == head.Branch {
			return fmt.Errorf("cannot force update the current branch")
		}
	}
	return r.Refs.Update(ref, id)
}

func listBranches(e *env, r *repo.Repo, head repo.Head, patterns []string) error {
	all, err := r.Refs.List("refs/heads/")
	if err != nil {
		return err
	}
	if head.Detached() && len(patterns) == 0 {
		fmt.Fprintf(e.stdout, "* (HEAD detached at %s)\n", head.ID.Short(7))
	}
	for _, b := range all {
		name := strings.TrimPrefix(b.Name, "refs/heads/")
		if !matchesAnyGlob(patterns, name) {
			continue
		}
		mark := "  "
		if b.Name == head.Branch {
			mark = "* "
		}
		fmt.Fprintf(e.stdout, "%s%s\n", mark, name)
	}
	return nil
}

func matchesAnyGlob(patterns []string, name string) bool {
	if len(patterns) == 0 {
		return true
	}
	for _, p := range patterns {
		if repo.GlobMatch(p, name) {
			return true
		}
	}
	return false
}

func cmdTag(e *env, args []string) error {
	mode := "create"
	annotate, force := false, false
	var msgs []string
	file := ""
	cleanup := ""
	var rest []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if v, n, ok, err := optValue(args, i, "-m", "--message"); ok {
			if err != nil {
				return err
			}
			msgs = append(msgs, v)
			annotate = true
			i += n
			continue
		}
		if v, n, ok, err := optValue(args, i, "-F", "--file"); ok {
			if err != nil {
				return err
			}
			file = v
			annotate = true
			i += n
			continue
		}
		if v, n, ok, err := optValue(args, i, "", "--cleanup"); ok {
			if err != nil {
				return err
			}
			cleanup = v
			i += n
			continue
		}
		switch a {
		case "-a", "--annotate":
			annotate = true
		case "-f", "--force":
			force = true
		case "-d", "--delete":
			mode = "delete"
		case "-l", "--list":
			mode = "list"
		case "--":
			rest = append(rest, args[i+1:]...)
			i = len(args)
		default:
			if strings.HasPrefix(a, "-") {
				return usagef("unknown option '%s'", a)
			}
			rest = append(rest, a)
		}
	}
	r, err := openRepo()
	if err != nil {
		return err
	}
	if mode == "create" && len(rest) == 0 {
		if annotate {
			return usagef("tag name required")
		}
		mode = "list"
	}
	switch mode {
	case "list":
		all, err := r.Refs.List("refs/tags/")
		if err != nil {
			return err
		}
		for _, t := range all {
			name := strings.TrimPrefix(t.Name, "refs/tags/")
			if matchesAnyGlob(rest, name) {
				fmt.Fprintln(e.stdout, name)
			}
		}
		return nil
	case "delete":
		if len(rest) == 0 {
			return usagef("tag name required")
		}
		for _, name := range rest {
			ref := "refs/tags/" + name
			id, err := r.Refs.Resolve(ref)
			if err != nil {
				return fmt.Errorf("tag '%s' not found", name)
			}
			if err := r.Refs.Delete(ref); err != nil {
				return err
			}
			fmt.Fprintf(e.stdout, "Deleted tag '%s' (was %s)\n", name, id.Short(7))
		}
		return nil
	}
	if len(rest) > 2 {
		return usagef("too many arguments")
	}
	name := rest[0]
	ref := "refs/tags/" + name
	if err := refs.CheckName(ref); err != nil || strings.HasPrefix(name, "-") {
		return fmt.Errorf("'%s' is not a valid tag name", name)
	}
	target := "HEAD"
	if len(rest) == 2 {
		target = rest[1]
	}
	id, err := r.ResolveRevision(target)
	if err != nil {
		return err
	}
	if r.Refs.Exists(ref) && !force {
		return fmt.Errorf("tag '%s' already exists", name)
	}
	if annotate {
		if len(msgs) == 0 && file == "" {
			return usagef("an annotated tag needs -m or -F (minigit does not start an editor)")
		}
		msg := strings.Join(msgs, "\n\n")
		if file != "" {
			var data []byte
			if file == "-" {
				data, err = readAll(e)
			} else {
				data, err = os.ReadFile(file)
			}
			if err != nil {
				return fmt.Errorf("could not open or read '%s': %v", file, err)
			}
			msg = string(data)
		}
		mode := repo.CleanupStrip
		if cleanup != "" {
			if mode, err = repo.ParseCleanup(cleanup); err != nil {
				return usagef("%v", err)
			}
		}
		msg = repo.CleanupMessage(msg, mode)
		typ, _, err := r.Objects.Stat(id)
		if err != nil {
			return err
		}
		tagger, err := r.Ident("COMMITTER")
		if err != nil {
			return err
		}
		tag := &object.Tag{Object: id, Type: typ, Name: name, Tagger: &tagger, Message: msg}
		if id, err = r.Objects.Write(object.TypeTag, tag.Encode()); err != nil {
			return err
		}
	}
	return r.Refs.Update(ref, id)
}
