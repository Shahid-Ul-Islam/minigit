package cli

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strings"

	"minigit/internal/object"
	"minigit/internal/odb"
	"minigit/internal/quote"
	"minigit/internal/repo"
)

func init() {
	register("init", "minigit init [-b <branch>] [<directory>]", cmdInit)
	register("hash-object", "minigit hash-object [-t <type>] [-w] [--stdin] [<file>...]", cmdHashObject)
	register("cat-file", "minigit cat-file (-t | -s | -p | -e | <type>) <object>", cmdCatFile)
	register("rev-parse", "minigit rev-parse [--verify] [--short] <rev>...", cmdRevParse)
}

func openRepo() (*repo.Repo, error) {
	wd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	return repo.Discover(wd)
}

func cmdInit(e *env, args []string) error {
	branch := ""
	quiet := false
	var dirs []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-b" || a == "--initial-branch":
			if i+1 >= len(args) {
				return usagef("%s requires a value", a)
			}
			i++
			branch = args[i]
		case strings.HasPrefix(a, "--initial-branch="):
			branch = strings.TrimPrefix(a, "--initial-branch=")
		case a == "-q" || a == "--quiet":
			quiet = true
		case strings.HasPrefix(a, "-"):
			return usagef("unknown option '%s'", a)
		default:
			dirs = append(dirs, a)
		}
	}
	if len(dirs) > 1 {
		return usagef("too many arguments")
	}
	dir := "."
	if len(dirs) == 1 {
		dir = dirs[0]
	}
	gitDir, existed, err := repo.Init(dir, branch)
	if err != nil {
		return err
	}
	if !quiet {
		if existed {
			fmt.Fprintf(e.stdout, "Reinitialized existing Git repository in %s/\n", gitDir)
		} else {
			fmt.Fprintf(e.stdout, "Initialized empty Git repository in %s/\n", gitDir)
		}
	}
	return nil
}

// validateObject checks that content parses as an object of type t.
func validateObject(t object.Type, content []byte) error {
	var err error
	switch t {
	case object.TypeTree:
		_, err = object.DecodeTree(content)
	case object.TypeCommit:
		_, err = object.DecodeCommit(content)
	case object.TypeTag:
		_, err = object.DecodeTag(content)
	}
	return err
}

func cmdHashObject(e *env, args []string) error {
	typ := object.TypeBlob
	write, stdin := false, false
	var files []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "-t":
			if i+1 >= len(args) {
				return usagef("-t requires a type")
			}
			i++
			t, err := object.ParseType(args[i])
			if err != nil {
				return usagef("%v", err)
			}
			typ = t
		case a == "-w":
			write = true
		case a == "--stdin":
			stdin = true
		case a == "--":
			files = append(files, args[i+1:]...)
			i = len(args)
		case strings.HasPrefix(a, "-"):
			return usagef("unknown option '%s'", a)
		default:
			files = append(files, a)
		}
	}
	if !stdin && len(files) == 0 {
		return usagef("no input: give files or --stdin")
	}
	var r *repo.Repo
	if write {
		var err error
		if r, err = openRepo(); err != nil {
			return err
		}
	}
	hash := func(content []byte) error {
		if err := validateObject(typ, content); err != nil {
			return err
		}
		var id object.ID
		if write {
			var err error
			if id, err = r.Objects.Write(typ, content); err != nil {
				return err
			}
		} else {
			id = object.Hash(typ, content)
		}
		fmt.Fprintln(e.stdout, id)
		return nil
	}
	if stdin {
		data, err := io.ReadAll(e.stdin)
		if err != nil {
			return err
		}
		if err := hash(data); err != nil {
			return err
		}
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return fmt.Errorf("could not open '%s' for reading: %v", f, err)
		}
		if err := hash(data); err != nil {
			return err
		}
	}
	return nil
}

func cmdCatFile(e *env, args []string) error {
	if len(args) != 2 {
		return usagef("expected an option or type and one object")
	}
	mode, name := args[0], args[1]
	r, err := openRepo()
	if err != nil {
		return err
	}
	id, err := r.ResolveRevision(name)
	if err != nil {
		if mode == "-e" {
			return &exitError{code: 1}
		}
		return err
	}
	switch mode {
	case "-e":
		if _, _, err := r.Objects.Stat(id); err != nil {
			if odb.IsNotFound(err) && len(r.Objects.Packs()) == 0 {
				return &exitError{code: 1}
			}
			return err
		}
		return nil
	case "-t", "-s":
		t, size, err := r.Objects.Stat(id)
		if err != nil {
			return err
		}
		if mode == "-t" {
			fmt.Fprintln(e.stdout, t)
		} else {
			fmt.Fprintln(e.stdout, size)
		}
		return nil
	case "-p":
		t, data, err := r.Objects.Read(id)
		if err != nil {
			return err
		}
		if t == object.TypeTree {
			tr, err := object.DecodeTree(data)
			if err != nil {
				return fmt.Errorf("object %s: %v", id, err)
			}
			var buf bytes.Buffer
			for _, ent := range tr.Entries {
				fmt.Fprintf(&buf, "%s %s %s\t%s\n", ent.Mode, ent.Mode.ObjectType(), ent.ID, quote.C(ent.Name))
			}
			data = buf.Bytes()
		} else if err := validateObject(t, data); err != nil {
			return fmt.Errorf("object %s: %v", id, err)
		}
		_, err = e.stdout.Write(data)
		return err
	}
	if strings.HasPrefix(mode, "-") {
		return usagef("unknown option '%s'", mode)
	}
	want, err := object.ParseType(mode)
	if err != nil {
		return usagef("%v", err)
	}
	pid, _, err := r.Peel(id, want)
	if err != nil {
		return err
	}
	data, err := r.Objects.ReadTyped(pid, want)
	if err != nil {
		return err
	}
	_, err = e.stdout.Write(data)
	return err
}

func cmdRevParse(e *env, args []string) error {
	short := 0
	var revs []string
	for _, a := range args {
		switch {
		case a == "--verify" || a == "-q" || a == "--quiet":
		case a == "--short":
			short = 7
		case strings.HasPrefix(a, "--short="):
			fmt.Sscanf(strings.TrimPrefix(a, "--short="), "%d", &short)
			if short < 4 {
				short = 4
			}
		case a == "--show-toplevel" || a == "--git-dir" || a == "--abbrev-ref":
			revs = append(revs, a)
		case strings.HasPrefix(a, "-"):
			return usagef("unknown option '%s'", a)
		default:
			revs = append(revs, a)
		}
	}
	if len(revs) == 0 {
		return usagef("no revision given")
	}
	r, err := openRepo()
	if err != nil {
		return err
	}
	abbrevRef := false
	for _, rev := range revs {
		switch rev {
		case "--show-toplevel":
			fmt.Fprintln(e.stdout, r.WorkTree)
			continue
		case "--git-dir":
			fmt.Fprintln(e.stdout, r.GitDir)
			continue
		case "--abbrev-ref":
			abbrevRef = true
			continue
		}
		if abbrevRef {
			full, ok := r.DWIMRef(rev)
			if !ok {
				return &repo.RevError{Rev: rev}
			}
			if full == "HEAD" {
				h, err := r.ReadHead()
				if err != nil {
					return err
				}
				if !h.Detached() {
					full = h.Branch
				}
			}
			for _, p := range []string{"refs/heads/", "refs/tags/", "refs/remotes/", "refs/"} {
				if strings.HasPrefix(full, p) {
					full = strings.TrimPrefix(full, p)
					break
				}
			}
			fmt.Fprintln(e.stdout, full)
			continue
		}
		id, err := r.ResolveRevision(rev)
		if err != nil {
			return err
		}
		if short > 0 {
			fmt.Fprintln(e.stdout, id.Short(short))
		} else {
			fmt.Fprintln(e.stdout, id)
		}
	}
	return nil
}
