package cli

import (
	"fmt"
	"strings"

	"minigit/internal/quote"
	"minigit/internal/repo"
)

func init() {
	register("status", "minigit status [-s | --porcelain] [-b] [-u<mode>]", cmdStatus)
}

func cmdStatus(e *env, args []string) error {
	format := "long"
	branch := false
	mode := repo.UntrackedNormal
	for _, a := range args {
		switch {
		case a == "-s" || a == "--short":
			format = "short"
		case a == "--porcelain" || a == "--porcelain=v1" || a == "--porcelain=1":
			format = "porcelain"
		case a == "-b" || a == "--branch":
			branch = true
		case a == "-sb" || a == "-bs":
			format, branch = "short", true
		case a == "--long":
			format = "long"
		case a == "--no-renames" || a == "--no-ahead-behind":
		case a == "-u" || a == "-uall" || a == "--untracked-files" || a == "--untracked-files=all":
			mode = repo.UntrackedAll
		case a == "-unormal" || a == "--untracked-files=normal":
			mode = repo.UntrackedNormal
		case a == "-uno" || a == "--untracked-files=no":
			mode = repo.UntrackedNo
		default:
			return usagef("unknown option '%s'", a)
		}
	}
	r, err := openRepo()
	if err != nil {
		return err
	}
	st, err := r.Status(mode)
	if err != nil {
		return err
	}
	prefix := ""
	if format != "porcelain" {
		if prefix, err = r.Prefix(); err != nil {
			return err
		}
	}
	if format == "long" {
		return printLongStatus(e, st, func(p string) string { return quote.C(repo.Relative(prefix, p)) })
	}
	name := func(p string) string { return quote.CSpace(repo.Relative(prefix, p)) }
	if branch {
		switch {
		case st.Head.Detached():
			fmt.Fprintln(e.stdout, "## HEAD (no branch)")
		case st.Head.Unborn():
			fmt.Fprintf(e.stdout, "## No commits yet on %s\n", st.Head.ShortBranch())
		default:
			fmt.Fprintf(e.stdout, "## %s\n", st.Head.ShortBranch())
		}
	}
	for _, ent := range st.Entries {
		fmt.Fprintf(e.stdout, "%c%c %s\n", ent.Staged, ent.Unstaged, name(ent.Path))
	}
	for _, u := range st.Untracked {
		dir := strings.HasSuffix(u, "/")
		n := name(strings.TrimSuffix(u, "/"))
		if dir && !strings.HasSuffix(n, "/") {
			n += "/"
		}
		fmt.Fprintf(e.stdout, "?? %s\n", n)
	}
	return nil
}

func printLongStatus(e *env, st *repo.Status, name func(string) string) error {
	w := e.stdout
	switch {
	case st.Head.Detached():
		fmt.Fprintf(w, "HEAD detached at %s\n", st.Head.ID.Short(7))
	default:
		fmt.Fprintf(w, "On branch %s\n", st.Head.ShortBranch())
	}
	if st.Head.Unborn() {
		fmt.Fprintf(w, "\nNo commits yet\n\n")
	}
	label := map[byte]string{'M': "modified:   ", 'A': "new file:   ", 'D': "deleted:    ", 'T': "typechange: "}
	var staged, unstaged, unmerged []string
	for _, ent := range st.Entries {
		if isUnmerged(ent) {
			unmerged = append(unmerged, fmt.Sprintf("\tboth modified:   %s", name(ent.Path)))
			continue
		}
		if ent.Staged != ' ' {
			staged = append(staged, "\t"+label[ent.Staged]+name(ent.Path))
		}
		if ent.Unstaged != ' ' {
			unstaged = append(unstaged, "\t"+label[ent.Unstaged]+name(ent.Path))
		}
	}
	section := func(title string, hints []string, lines []string) {
		if len(lines) == 0 {
			return
		}
		fmt.Fprintf(w, "%s:\n", title)
		for _, h := range hints {
			fmt.Fprintf(w, "  (%s)\n", h)
		}
		for _, l := range lines {
			fmt.Fprintln(w, l)
		}
		fmt.Fprintln(w)
	}
	section("Unmerged paths", []string{"minigit cannot resolve merges yet"}, unmerged)
	section("Changes to be committed", []string{"use \"minigit rm --cached <file>...\" or \"minigit checkout HEAD -- <file>...\" to unstage"}, staged)
	section("Changes not staged for commit", []string{
		"use \"minigit add <file>...\" to update what will be committed",
		"use \"minigit checkout -- <file>...\" to discard changes in working directory"}, unstaged)
	var untracked []string
	for _, u := range st.Untracked {
		n := name(strings.TrimSuffix(u, "/"))
		if strings.HasSuffix(u, "/") && !strings.HasSuffix(n, "/") {
			n += "/"
		}
		untracked = append(untracked, "\t"+n)
	}
	section("Untracked files", []string{"use \"minigit add <file>...\" to include in what will be committed"}, untracked)
	switch {
	case len(staged) > 0 || len(unmerged) > 0:
	case len(unstaged) > 0:
		fmt.Fprintf(w, "no changes added to commit (use \"minigit add\" and/or \"minigit commit -a\")\n")
	case len(untracked) > 0:
		fmt.Fprintf(w, "nothing added to commit but untracked files present (use \"minigit add\" to track)\n")
	case st.Head.Unborn():
		fmt.Fprintf(w, "nothing to commit (create/copy files and use \"minigit add\" to track)\n")
	default:
		fmt.Fprintf(w, "nothing to commit, working tree clean\n")
	}
	return nil
}

func isUnmerged(e repo.StatusEntry) bool {
	switch string([]byte{e.Staged, e.Unstaged}) {
	case "UU", "AA", "DD", "AU", "UA", "UD", "DU":
		return true
	}
	return false
}
