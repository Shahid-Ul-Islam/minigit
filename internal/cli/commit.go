package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"minigit/internal/object"
	"minigit/internal/quote"
	"minigit/internal/repo"
)

func init() {
	register("commit", "minigit commit [-a] [-q] (-m <msg> | -F <file>) [--amend] [--no-edit] [--allow-empty] [--author=<a>] [--cleanup=<mode>]", cmdCommit)
}

// optValue handles "-x value", "-xvalue", "--long value" and "--long=value"
// forms. It returns the value, the number of extra arguments consumed and
// whether args[i] was this option.
func optValue(args []string, i int, short, long string) (string, int, bool, error) {
	a := args[i]
	switch {
	case (short != "" && a == short) || (long != "" && a == long):
		if i+1 >= len(args) {
			return "", 0, true, usagef("option '%s' requires a value", a)
		}
		return args[i+1], 1, true, nil
	case long != "" && strings.HasPrefix(a, long+"="):
		return a[len(long)+1:], 0, true, nil
	case short != "" && len(a) > len(short) && strings.HasPrefix(a, short) && !strings.HasPrefix(a, "--"):
		return a[len(short):], 0, true, nil
	}
	return "", 0, false, nil
}

func cmdCommit(e *env, args []string) error {
	var o repo.CommitOptions
	var msgs []string
	file := ""
	quiet, noEdit := false, false
	cleanup := ""
	for i := 0; i < len(args); i++ {
		a := args[i]
		if v, n, ok, err := optValue(args, i, "-m", "--message"); ok {
			if err != nil {
				return err
			}
			msgs = append(msgs, v)
			i += n
			continue
		}
		if v, n, ok, err := optValue(args, i, "-F", "--file"); ok {
			if err != nil {
				return err
			}
			file = v
			i += n
			continue
		}
		if v, n, ok, err := optValue(args, i, "", "--author"); ok {
			if err != nil {
				return err
			}
			sig, err := repo.ParseAuthor(v)
			if err != nil {
				return err
			}
			o.Author = sig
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
		case "-a", "--all":
			o.All = true
		case "-q", "--quiet":
			quiet = true
		case "--allow-empty":
			o.AllowEmpty = true
		case "--allow-empty-message":
			o.AllowEmptyMsg = true
		case "--amend":
			o.Amend = true
		case "--no-edit":
			noEdit = true
		case "--reset-author":
			o.ResetAuthorDate = true
		case "-am":
			o.All = true
			if i+1 >= len(args) {
				return usagef("option '-m' requires a value")
			}
			msgs = append(msgs, args[i+1])
			i++
		default:
			if strings.HasPrefix(a, "-") {
				return usagef("unknown option '%s'", a)
			}
			return usagef("committing specific paths is not supported; stage them with add first")
		}
	}
	if len(msgs) > 0 && file != "" {
		return usagef("only one of -m and -F can be used")
	}
	switch {
	case len(msgs) > 0:
		o.Message = strings.Join(msgs, "\n\n")
		o.HaveMessage = true
	case file != "":
		var data []byte
		var err error
		if file == "-" {
			data, err = io.ReadAll(e.stdin)
		} else {
			data, err = os.ReadFile(file)
		}
		if err != nil {
			return fmt.Errorf("could not read log file '%s': %v", file, err)
		}
		o.Message = string(data)
		o.HaveMessage = true
	case o.Amend && noEdit:
	case o.Amend:
		return usagef("--amend without -m or -F needs --no-edit (minigit does not start an editor)")
	default:
		return usagef("no commit message given; use -m or -F (minigit does not start an editor)")
	}
	if cleanup != "" {
		m, err := repo.ParseCleanup(cleanup)
		if err != nil {
			return usagef("%v", err)
		}
		o.Cleanup = m
	}
	r, err := openRepo()
	if err != nil {
		return err
	}
	res, err := r.Commit(o)
	if errors.Is(err, repo.ErrNothingToCommit) {
		fmt.Fprintln(e.stdout, "nothing to commit (use \"minigit add\" to stage changes, or --allow-empty)")
		return &exitError{code: 1}
	}
	if errors.Is(err, repo.ErrEmptyMessage) {
		fmt.Fprintln(e.stderr, err)
		return &exitError{code: 1}
	}
	if err != nil {
		return err
	}
	if !quiet {
		return printCommitSummary(e, r, res)
	}
	return nil
}

func printCommitSummary(e *env, r *repo.Repo, res *repo.CommitResult) error {
	where := res.Branch
	if where == "" {
		where = "detached HEAD"
	}
	if res.Root {
		where += " (root-commit)"
	}
	fmt.Fprintf(e.stdout, "[%s %s] %s\n", where, res.ID.Short(7), res.Subject)
	var parentTree object.ID
	if !res.Parent.IsZero() {
		pc, err := r.ReadCommit(res.Parent)
		if err != nil {
			return err
		}
		parentTree = pc.Tree
	}
	a, err := r.TreeView(parentTree)
	if err != nil {
		return err
	}
	b, err := r.TreeView(res.Tree)
	if err != nil {
		return err
	}
	changes := repo.Changes(a, b, nil)
	stats, err := collectStats(r, a, b, changes)
	if err != nil {
		return err
	}
	fmt.Fprintln(e.stdout, summaryLine(stats))
	for _, c := range changes {
		switch {
		case c.Added():
			fmt.Fprintf(e.stdout, " create mode %06o %s\n", uint32(c.New.Mode), quote.C(c.Path))
		case c.Deleted():
			fmt.Fprintf(e.stdout, " delete mode %06o %s\n", uint32(c.Old.Mode), quote.C(c.Path))
		case c.Old.Mode != c.New.Mode:
			fmt.Fprintf(e.stdout, " mode change %06o => %06o %s\n", uint32(c.Old.Mode), uint32(c.New.Mode), quote.C(c.Path))
		}
	}
	return nil
}
