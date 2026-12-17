package cli

import (
	"fmt"

	"minigit/internal/object"
	"minigit/internal/refs"
	"minigit/internal/repo"
)

func init() {
	register("checkout", "minigit checkout [-f] [-q] (<branch> | [--detach] <commit> | -b <new> [<start>] | [<tree-ish>] -- <path>...)", cmdCheckout)
}

func cmdCheckout(e *env, args []string) error {
	force, quiet, detach := false, false, false
	newBranch := ""
	forceNew := false
	var pos []string
	var paths []string
	dashdash := false
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			dashdash = true
			paths = append(paths, args[i+1:]...)
			i = len(args)
		case a == "-f" || a == "--force":
			force = true
		case a == "-q" || a == "--quiet":
			quiet = true
		case a == "--detach":
			detach = true
		case a == "-b" || a == "-B":
			if i+1 >= len(args) {
				return usagef("option '%s' requires a value", a)
			}
			forceNew = a == "-B"
			newBranch = args[i+1]
			i++
		case len(a) > 1 && a[0] == '-':
			return usagef("unknown option '%s'", a)
		default:
			pos = append(pos, a)
		}
	}
	r, err := openRepo()
	if err != nil {
		return err
	}
	say := func(format string, a ...any) {
		if !quiet {
			fmt.Fprintf(e.stderr, format, a...)
		}
	}
	// Path mode: checkout [<tree-ish>] -- <paths>, or checkout <path> when
	// the argument is not a revision.
	if !dashdash && newBranch == "" && !detach && len(pos) >= 1 {
		if _, err := r.ResolveCommit(pos[0]); err != nil {
			specs, perr := r.Pathspecs(pos)
			if perr == nil {
				ix, ierr := r.LoadIndex()
				if ierr == nil && (ix.Has(specs[0]) || ix.HasDir(specs[0])) {
					return r.RestorePaths(object.ZeroID, false, specs)
				}
			}
			return err
		}
		if len(pos) > 1 {
			dashdash = true
			paths = pos[1:]
			pos = pos[:1]
		}
	}
	if dashdash {
		if len(paths) == 0 {
			return usagef("no paths given after --")
		}
		if newBranch != "" || detach || len(pos) > 1 {
			return usagef("cannot switch branches while checking out paths")
		}
		specs, err := r.Pathspecs(paths)
		if err != nil {
			return err
		}
		if len(pos) == 0 {
			return r.RestorePaths(object.ZeroID, false, specs)
		}
		tree, err := r.ResolveTree(pos[0])
		if err != nil {
			return err
		}
		return r.RestorePaths(tree, true, specs)
	}
	if len(pos) > 1 {
		return usagef("too many arguments")
	}
	head, err := r.ReadHead()
	if err != nil {
		return err
	}
	if newBranch != "" {
		ref := "refs/heads/" + newBranch
		if err := refs.CheckName(ref); err != nil || newBranch == "HEAD" {
			return fmt.Errorf("'%s' is not a valid branch name", newBranch)
		}
		if r.Refs.Exists(ref) && !forceNew {
			return fmt.Errorf("a branch named '%s' already exists", newBranch)
		}
		start := object.ZeroID
		if len(pos) == 1 {
			if start, err = r.ResolveCommit(pos[0]); err != nil {
				return err
			}
		} else if !head.Unborn() {
			start = head.ID
		}
		if start.IsZero() {
			// New branch on an unborn HEAD: just repoint HEAD.
			if err := r.Refs.SetSymbolic("HEAD", ref); err != nil {
				return err
			}
			say("Switched to a new branch '%s'\n", newBranch)
			return nil
		}
		if err := r.Checkout(repo.CheckoutTarget{Branch: "", ID: start}, force); err != nil {
			return err
		}
		if err := r.Refs.Update(ref, start); err != nil {
			return err
		}
		if err := r.Refs.SetSymbolic("HEAD", ref); err != nil {
			return err
		}
		say("Switched to a new branch '%s'\n", newBranch)
		return nil
	}
	if len(pos) == 0 {
		if detach && !head.Unborn() {
			return r.Refs.Update("HEAD", head.ID)
		}
		return usagef("nothing to check out")
	}
	name := pos[0]
	branchRef := "refs/heads/" + name
	if !detach && refs.CheckName(branchRef) == nil && r.Refs.Exists(branchRef) {
		id, err := r.Refs.Resolve(branchRef)
		if err != nil {
			return err
		}
		if branchRef == head.Branch {
			say("Already on '%s'\n", name)
			if force {
				return r.Checkout(repo.CheckoutTarget{Branch: branchRef, ID: id}, true)
			}
			return nil
		}
		if err := r.Checkout(repo.CheckoutTarget{Branch: branchRef, ID: id}, force); err != nil {
			return err
		}
		say("Switched to branch '%s'\n", name)
		return nil
	}
	id, err := r.ResolveCommit(name)
	if err != nil {
		return err
	}
	if err := r.Checkout(repo.CheckoutTarget{ID: id}, force); err != nil {
		return err
	}
	c, err := r.ReadCommit(id)
	if err != nil {
		return err
	}
	if !head.Detached() || head.Unborn() {
		say("Note: switching to '%s'.\n\nYou are in 'detached HEAD' state.\n\n", name)
	}
	say("HEAD is now at %s %s\n", id.Short(7), repo.Subject(c.Message))
	return nil
}
