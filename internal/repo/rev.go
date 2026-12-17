package repo

import (
	"fmt"
	"strconv"
	"strings"

	"minigit/internal/object"
	"minigit/internal/odb"
	"minigit/internal/refs"
)

// RevError reports a revision that cannot be resolved.
type RevError struct {
	Rev    string
	Reason string
}

func (e *RevError) Error() string {
	if e.Reason != "" {
		return fmt.Sprintf("bad revision '%s': %s", e.Rev, e.Reason)
	}
	return fmt.Sprintf("bad revision '%s': unknown revision or path not in the working tree", e.Rev)
}

// DWIMRef expands a short ref name using git's search order and returns
// the full ref name that exists.
func (r *Repo) DWIMRef(name string) (string, bool) {
	if name == "HEAD" || name == "@" {
		return "HEAD", true
	}
	if strings.HasPrefix(name, "refs/") && r.Refs.Exists(name) {
		return name, true
	}
	for _, pat := range []string{"%s", "refs/%s", "refs/tags/%s", "refs/heads/%s", "refs/remotes/%s", "refs/remotes/%s/HEAD"} {
		full := fmt.Sprintf(pat, name)
		if refs.CheckName(full) != nil {
			continue
		}
		if full == name && !strings.HasPrefix(name, "refs/") && strings.ToUpper(name) != name {
			continue // only all-caps names like ORIG_HEAD live at the top level
		}
		if r.Refs.Exists(full) {
			return full, true
		}
	}
	return "", false
}

// ResolveRevision resolves a revision expression to an object ID. It
// supports full and abbreviated object names, ref names, HEAD and @, and
// the suffixes ^, ^N, ~N, ^{}, ^{type}.
func (r *Repo) ResolveRevision(rev string) (object.ID, error) {
	if rev == "" {
		return object.ZeroID, &RevError{Rev: rev, Reason: "empty revision"}
	}
	// Find where the base name ends and suffix operators begin.
	end := len(rev)
	for i := 0; i < len(rev); i++ {
		if rev[i] == '^' || rev[i] == '~' {
			end = i
			break
		}
	}
	id, err := r.resolveBase(rev, rev[:end])
	if err != nil {
		return id, err
	}
	s := rev[end:]
	for len(s) > 0 {
		op := s[0]
		s = s[1:]
		if op == '^' && strings.HasPrefix(s, "{") {
			close := strings.IndexByte(s, '}')
			if close < 0 {
				return id, &RevError{Rev: rev, Reason: "missing '}'"}
			}
			kind := s[1:close]
			s = s[close+1:]
			want := object.TypeInvalid
			if kind != "" && kind != "object" {
				if want, err = object.ParseType(kind); err != nil {
					return id, &RevError{Rev: rev, Reason: err.Error()}
				}
			}
			if kind == "object" {
				continue
			}
			if id, _, err = r.Peel(id, want); err != nil {
				return id, &RevError{Rev: rev, Reason: err.Error()}
			}
			continue
		}
		n := 1
		digits := 0
		for digits < len(s) && s[digits] >= '0' && s[digits] <= '9' {
			digits++
		}
		if digits > 0 {
			var err error
			if n, err = strconv.Atoi(s[:digits]); err != nil {
				return id, &RevError{Rev: rev, Reason: "number too large"}
			}
			s = s[digits:]
		}
		cid, _, err := r.Peel(id, object.TypeCommit)
		if err != nil {
			return id, &RevError{Rev: rev, Reason: err.Error()}
		}
		if op == '^' {
			if n == 0 {
				id = cid
				continue
			}
			c, err := r.ReadCommit(cid)
			if err != nil {
				return id, err
			}
			if n > len(c.Parents) {
				return id, &RevError{Rev: rev, Reason: fmt.Sprintf("commit %s has no parent %d", cid.Short(7), n)}
			}
			id = c.Parents[n-1]
			continue
		}
		for ; n > 0; n-- {
			c, err := r.ReadCommit(cid)
			if err != nil {
				return id, err
			}
			if len(c.Parents) == 0 {
				return id, &RevError{Rev: rev, Reason: fmt.Sprintf("commit %s has no parent", cid.Short(7))}
			}
			cid = c.Parents[0]
		}
		id = cid
	}
	return id, nil
}

func (r *Repo) resolveBase(rev, name string) (object.ID, error) {
	if name == "" {
		return object.ZeroID, &RevError{Rev: rev}
	}
	if len(name) == 40 && object.IsHex(name) {
		return object.ParseID(strings.ToLower(name))
	}
	if full, ok := r.DWIMRef(name); ok {
		id, err := r.Refs.Resolve(full)
		if err != nil {
			if refs.IsNotFound(err) && full == "HEAD" {
				return id, &RevError{Rev: rev, Reason: "HEAD does not point to a commit yet"}
			}
			return id, err
		}
		return id, nil
	}
	if len(name) >= 4 && object.IsHex(name) {
		ids, err := r.Objects.FindPrefix(name)
		if err != nil {
			return object.ZeroID, err
		}
		switch len(ids) {
		case 1:
			return ids[0], nil
		case 0:
			if len(r.Objects.Packs()) > 0 {
				return object.ZeroID, r.Objects.NotFoundPrefix(name)
			}
		default:
			return object.ZeroID, &RevError{Rev: rev, Reason: fmt.Sprintf("short object ID %s is ambiguous", name)}
		}
	}
	if name == "HEAD" {
		return object.ZeroID, &RevError{Rev: rev, Reason: "HEAD does not point to a commit yet"}
	}
	return object.ZeroID, &RevError{Rev: rev}
}

// ResolveCommit resolves rev and peels it to a commit.
func (r *Repo) ResolveCommit(rev string) (object.ID, error) {
	id, err := r.ResolveRevision(rev)
	if err != nil {
		return id, err
	}
	cid, _, err := r.Peel(id, object.TypeCommit)
	if err != nil {
		if odb.IsNotFound(err) {
			return cid, err
		}
		return cid, &RevError{Rev: rev, Reason: err.Error()}
	}
	return cid, nil
}

// ResolveTree resolves rev and peels it to a tree.
func (r *Repo) ResolveTree(rev string) (object.ID, error) {
	id, err := r.ResolveRevision(rev)
	if err != nil {
		return id, err
	}
	tid, _, err := r.Peel(id, object.TypeTree)
	if err != nil {
		if odb.IsNotFound(err) {
			return tid, err
		}
		return tid, &RevError{Rev: rev, Reason: err.Error()}
	}
	return tid, nil
}
