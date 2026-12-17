package cli

import (
	"fmt"
	"strconv"
	"strings"

	"minigit/internal/object"
	"minigit/internal/repo"
)

func init() {
	register("log", "minigit log [--oneline | --format=<fmt> | --pretty=<fmt>] [-n <n>] [<rev>... | <a>..<b> | ^<rev>]", cmdLog)
}

const gitDateFormat = "Mon Jan 2 15:04:05 2006 -0700"

func cmdLog(e *env, args []string) error {
	format := "medium"
	max := -1
	var revs []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if v, n, ok, err := optValue(args, i, "-n", "--max-count"); ok {
			if err != nil {
				return err
			}
			c, err := strconv.Atoi(v)
			if err != nil {
				return usagef("invalid count '%s'", v)
			}
			max = c
			i += n
			continue
		}
		switch {
		case a == "--oneline":
			format = "oneline"
		case strings.HasPrefix(a, "--format="):
			format = "format:" + strings.TrimPrefix(a, "--format=")
		case strings.HasPrefix(a, "--pretty="):
			format = strings.TrimPrefix(a, "--pretty=")
			if strings.HasPrefix(format, "tformat:") {
				format = "format:" + strings.TrimPrefix(format, "tformat:")
			}
		case a == "--no-decorate" || a == "--no-color":
		case len(a) > 1 && a[0] == '-' && isDigits(a[1:]):
			max, _ = strconv.Atoi(a[1:])
		case a == "--":
			if i+1 < len(args) {
				return usagef("path-limited log is not supported")
			}
		case strings.HasPrefix(a, "-"):
			return usagef("unknown option '%s'", a)
		default:
			revs = append(revs, a)
		}
	}
	switch {
	case format == "medium", format == "oneline", format == "short", format == "full", format == "raw":
	case strings.HasPrefix(format, "format:"):
	default:
		return usagef("unsupported format '%s'", format)
	}
	r, err := openRepo()
	if err != nil {
		return err
	}
	var include, exclude []object.ID
	if len(revs) == 0 {
		h, err := r.ReadHead()
		if err != nil {
			return err
		}
		if h.Unborn() {
			return fmt.Errorf("your current branch '%s' does not have any commits yet", h.ShortBranch())
		}
		include = append(include, h.ID)
	}
	for _, rev := range revs {
		if a, b, ok := strings.Cut(rev, ".."); ok && !strings.Contains(rev, "...") {
			if a == "" {
				a = "HEAD"
			}
			if b == "" {
				b = "HEAD"
			}
			ida, err := r.ResolveCommit(a)
			if err != nil {
				return err
			}
			idb, err := r.ResolveCommit(b)
			if err != nil {
				return err
			}
			exclude = append(exclude, ida)
			include = append(include, idb)
			continue
		}
		neg := strings.HasPrefix(rev, "^")
		id, err := r.ResolveCommit(strings.TrimPrefix(rev, "^"))
		if err != nil {
			return err
		}
		if neg {
			exclude = append(exclude, id)
		} else {
			include = append(include, id)
		}
	}
	n := 0
	return r.Walk(include, exclude, func(it repo.WalkItem) (bool, error) {
		if max >= 0 && n >= max {
			return false, nil
		}
		if n > 0 && (format == "medium" || format == "short" || format == "full" || format == "raw") {
			fmt.Fprintln(e.stdout)
		}
		n++
		printCommit(e, it.ID, it.Commit, format)
		return true, nil
	})
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// messageLines returns the message without trailing blank lines.
func messageLines(msg string) []string {
	lines := strings.Split(msg, "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	return lines
}

func printCommit(e *env, id object.ID, c *object.Commit, format string) {
	w := e.stdout
	switch {
	case format == "oneline":
		fmt.Fprintf(w, "%s %s\n", id.Short(7), repo.Subject(c.Message))
		return
	case strings.HasPrefix(format, "format:"):
		fmt.Fprintln(w, expandFormat(strings.TrimPrefix(format, "format:"), id, c))
		return
	case format == "raw":
		fmt.Fprintf(w, "commit %s\n", id)
		raw := string(c.Encode())
		hdr, msg, _ := strings.Cut(raw, "\n\n")
		fmt.Fprintln(w, hdr)
		fmt.Fprintln(w)
		for _, l := range messageLines(msg) {
			fmt.Fprintln(w, "    "+l)
		}
		return
	}
	fmt.Fprintf(w, "commit %s\n", id)
	if len(c.Parents) > 1 {
		var ps []string
		for _, p := range c.Parents {
			ps = append(ps, p.Short(7))
		}
		fmt.Fprintf(w, "Merge: %s\n", strings.Join(ps, " "))
	}
	switch format {
	case "medium":
		fmt.Fprintf(w, "Author: %s <%s>\n", c.Author.Name, c.Author.Email)
		fmt.Fprintf(w, "Date:   %s\n", c.Author.Time().Format(gitDateFormat))
	case "short":
		fmt.Fprintf(w, "Author: %s <%s>\n", c.Author.Name, c.Author.Email)
	case "full":
		fmt.Fprintf(w, "Author: %s <%s>\n", c.Author.Name, c.Author.Email)
		fmt.Fprintf(w, "Commit: %s <%s>\n", c.Committer.Name, c.Committer.Email)
	}
	fmt.Fprintln(w)
	lines := messageLines(c.Message)
	if format == "short" {
		fmt.Fprintf(w, "    %s\n", repo.Subject(c.Message))
		return
	}
	for _, l := range lines {
		fmt.Fprintln(w, "    "+l)
	}
}

// expandFormat implements a subset of git's --format placeholders.
func expandFormat(f string, id object.ID, c *object.Commit) string {
	var b strings.Builder
	parents := func(short bool) string {
		var ps []string
		for _, p := range c.Parents {
			if short {
				ps = append(ps, p.Short(7))
			} else {
				ps = append(ps, p.String())
			}
		}
		return strings.Join(ps, " ")
	}
	body := func() string {
		lines := messageLines(c.Message)
		i := 0
		for i < len(lines) && strings.TrimSpace(lines[i]) != "" {
			i++
		}
		for i < len(lines) && strings.TrimSpace(lines[i]) == "" {
			i++
		}
		if i >= len(lines) {
			return ""
		}
		return strings.Join(lines[i:], "\n") + "\n"
	}
	for i := 0; i < len(f); i++ {
		if f[i] != '%' || i+1 >= len(f) {
			b.WriteByte(f[i])
			continue
		}
		rest := f[i+1:]
		two := ""
		if len(rest) >= 2 {
			two = rest[:2]
		}
		switch {
		case rest[0] == '%':
			b.WriteByte('%')
			i++
		case rest[0] == 'n':
			b.WriteByte('\n')
			i++
		case rest[0] == 'H':
			b.WriteString(id.String())
			i++
		case rest[0] == 'h':
			b.WriteString(id.Short(7))
			i++
		case rest[0] == 'T':
			b.WriteString(c.Tree.String())
			i++
		case rest[0] == 't':
			b.WriteString(c.Tree.Short(7))
			i++
		case rest[0] == 'P':
			b.WriteString(parents(false))
			i++
		case rest[0] == 'p':
			b.WriteString(parents(true))
			i++
		case rest[0] == 's':
			b.WriteString(repo.Subject(c.Message))
			i++
		case rest[0] == 'b':
			b.WriteString(body())
			i++
		case rest[0] == 'B':
			b.WriteString(c.Message)
			i++
		case two == "an", two == "ae", two == "ad", two == "at", two == "cn", two == "ce", two == "cd", two == "ct", two == "aI", two == "cI":
			sig := c.Author
			if two[0] == 'c' {
				sig = c.Committer
			}
			switch two[1] {
			case 'n':
				b.WriteString(sig.Name)
			case 'e':
				b.WriteString(sig.Email)
			case 'd':
				b.WriteString(sig.Time().Format(gitDateFormat))
			case 't':
				b.WriteString(strconv.FormatInt(sig.When, 10))
			case 'I':
				b.WriteString(sig.Time().Format("2006-01-02T15:04:05-07:00"))
			}
			i += 2
		default:
			b.WriteByte('%')
		}
	}
	return b.String()
}
