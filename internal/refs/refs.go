// Package refs implements Git's files ref backend: HEAD and other symbolic
// refs, loose refs under refs/, and the packed-refs file.
package refs

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"minigit/internal/lockfile"
	"minigit/internal/object"
)

// Store reads and writes refs in a git directory.
type Store struct {
	gitDir string
}

// New returns the ref store of gitDir.
func New(gitDir string) *Store { return &Store{gitDir: gitDir} }

// Ref is a ref name and the value stored in it. Exactly one of Target (a
// symbolic ref) or ID is meaningful.
type Ref struct {
	Name   string
	Target string
	ID     object.ID
	Peeled object.ID // from packed-refs "^" lines, if known
}

// IsSymbolic reports whether the ref points at another ref.
func (r Ref) IsSymbolic() bool { return r.Target != "" }

// NotFoundError reports a ref that does not exist.
type NotFoundError struct{ Name string }

func (e *NotFoundError) Error() string { return fmt.Sprintf("ref '%s' does not exist", e.Name) }

// IsNotFound reports whether err is a missing-ref error.
func IsNotFound(err error) bool {
	var nf *NotFoundError
	return errors.As(err, &nf)
}

// CheckName validates a full ref name such as "refs/heads/main" according
// to git check-ref-format's rules. HEAD-like names (all caps with
// underscores, no slash) are allowed too.
func CheckName(name string) error {
	bad := func(why string) error { return fmt.Errorf("'%s' is not a valid ref name: %s", name, why) }
	if name == "" {
		return bad("empty")
	}
	if name == "@" {
		return bad("'@' alone is reserved")
	}
	if strings.HasSuffix(name, "/") || strings.HasPrefix(name, "/") {
		return bad("cannot begin or end with '/'")
	}
	if strings.HasSuffix(name, ".") {
		return bad("cannot end with '.'")
	}
	for _, s := range []string{"..", "@{", "//"} {
		if strings.Contains(name, s) {
			return bad("cannot contain '" + s + "'")
		}
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c < 0x20 || c == 0x7f || strings.IndexByte(" ~^:?*[\\", c) >= 0 {
			return bad(fmt.Sprintf("cannot contain %q", c))
		}
	}
	for _, comp := range strings.Split(name, "/") {
		if strings.HasPrefix(comp, ".") {
			return bad("components cannot begin with '.'")
		}
		if strings.HasSuffix(comp, ".lock") {
			return bad("components cannot end with '.lock'")
		}
	}
	return nil
}

func (s *Store) loosePath(name string) string {
	return filepath.Join(s.gitDir, filepath.FromSlash(name))
}

// readLoose reads a loose ref file. ok is false if it does not exist.
func (s *Store) readLoose(name string) (Ref, bool, error) {
	data, err := os.ReadFile(s.loosePath(name))
	if err != nil {
		if os.IsNotExist(err) || isDirErr(s.loosePath(name)) {
			return Ref{}, false, nil
		}
		return Ref{}, false, err
	}
	r, err := parseRefContent(name, data)
	return r, err == nil, err
}

func isDirErr(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

func parseRefContent(name string, data []byte) (Ref, error) {
	s := strings.TrimRight(string(data), "\n\r \t")
	if strings.HasPrefix(s, "ref:") {
		target := strings.TrimLeft(s[4:], " \t")
		if err := CheckName(target); err != nil {
			return Ref{}, fmt.Errorf("ref %s is corrupt: bad symbolic target: %v", name, err)
		}
		return Ref{Name: name, Target: target}, nil
	}
	if len(s) < 40 {
		return Ref{}, fmt.Errorf("ref %s is corrupt: %q is not an object name", name, s)
	}
	id, err := object.ParseID(s[:40])
	if err != nil || (len(s) > 40 && s[40] != ' ' && s[40] != '\t') {
		return Ref{}, fmt.Errorf("ref %s is corrupt: %q is not an object name", name, s)
	}
	return Ref{Name: name, ID: id}, nil
}

// packed reads the packed-refs file.
func (s *Store) packed() ([]Ref, error) {
	data, err := os.ReadFile(filepath.Join(s.gitDir, "packed-refs"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return ParsePacked(data)
}

// ParsePacked parses the content of a packed-refs file.
func ParsePacked(data []byte) ([]Ref, error) {
	var out []Ref
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(nil, 1<<20)
	lineNo := 0
	for sc.Scan() {
		lineNo++
		line := sc.Text()
		if line == "" || line[0] == '#' {
			continue
		}
		if line[0] == '^' {
			if len(out) == 0 {
				return nil, fmt.Errorf("packed-refs line %d: peeled line without a ref", lineNo)
			}
			id, err := object.ParseID(strings.TrimSpace(line[1:]))
			if err != nil {
				return nil, fmt.Errorf("packed-refs line %d: %v", lineNo, err)
			}
			out[len(out)-1].Peeled = id
			continue
		}
		if len(line) < 42 || line[40] != ' ' {
			return nil, fmt.Errorf("packed-refs line %d is malformed", lineNo)
		}
		id, err := object.ParseID(line[:40])
		if err != nil {
			return nil, fmt.Errorf("packed-refs line %d: %v", lineNo, err)
		}
		name := line[41:]
		if err := CheckName(name); err != nil {
			return nil, fmt.Errorf("packed-refs line %d: %v", lineNo, err)
		}
		out = append(out, Ref{Name: name, ID: id})
	}
	return out, sc.Err()
}

// Read returns the ref stored under name without following symbolic refs.
func (s *Store) Read(name string) (Ref, error) {
	r, ok, err := s.readLoose(name)
	if err != nil {
		return Ref{}, err
	}
	if ok {
		return r, nil
	}
	if strings.HasPrefix(name, "refs/") {
		ps, err := s.packed()
		if err != nil {
			return Ref{}, err
		}
		for _, p := range ps {
			if p.Name == name {
				return p, nil
			}
		}
	}
	return Ref{}, &NotFoundError{Name: name}
}

// Exists reports whether a ref named name exists.
func (s *Store) Exists(name string) bool {
	_, err := s.Read(name)
	return err == nil
}

const maxSymrefDepth = 5

// Follow follows symbolic refs starting at name and returns the name of
// the final, non-symbolic ref. That ref need not exist (an unborn branch).
func (s *Store) Follow(name string) (string, error) {
	for i := 0; i < maxSymrefDepth; i++ {
		r, err := s.Read(name)
		if IsNotFound(err) {
			return name, nil
		}
		if err != nil {
			return "", err
		}
		if !r.IsSymbolic() {
			return name, nil
		}
		name = r.Target
	}
	return "", fmt.Errorf("symbolic ref loop or chain too deep at %s", name)
}

// Resolve follows symbolic refs and returns the object ID name points to.
func (s *Store) Resolve(name string) (object.ID, error) {
	final, err := s.Follow(name)
	if err != nil {
		return object.ZeroID, err
	}
	r, err := s.Read(final)
	if err != nil {
		if IsNotFound(err) && final != name {
			return object.ZeroID, &NotFoundError{Name: final}
		}
		return object.ZeroID, err
	}
	return r.ID, nil
}

// List returns all refs under prefix (such as "refs/heads/"), loose and
// packed, sorted by name. Loose refs take precedence over packed ones.
func (s *Store) List(prefix string) ([]Ref, error) {
	seen := map[string]Ref{}
	ps, err := s.packed()
	if err != nil {
		return nil, err
	}
	for _, p := range ps {
		if strings.HasPrefix(p.Name, prefix) {
			seen[p.Name] = p
		}
	}
	root := filepath.Join(s.gitDir, "refs")
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(s.gitDir, path)
		name := filepath.ToSlash(rel)
		if !strings.HasPrefix(name, prefix) || strings.HasSuffix(name, ".lock") || CheckName(name) != nil {
			return nil
		}
		r, ok, err := s.readLoose(name)
		if err != nil {
			return err
		}
		if ok {
			seen[name] = r
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	out := make([]Ref, 0, len(seen))
	for _, r := range seen {
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// checkConflicts refuses to create name if it would collide with an
// existing ref as a file/directory prefix (refs/heads/a vs refs/heads/a/b).
func (s *Store) checkConflicts(name string) error {
	all, err := s.List("refs/")
	if err != nil {
		return err
	}
	for _, r := range all {
		if r.Name == name {
			continue
		}
		if strings.HasPrefix(r.Name, name+"/") || strings.HasPrefix(name, r.Name+"/") {
			return fmt.Errorf("cannot create ref '%s': '%s' exists", name, r.Name)
		}
	}
	return nil
}

func (s *Store) write(name string, content string) error {
	if name != "HEAD" {
		if err := CheckName(name); err != nil {
			return err
		}
		if strings.HasPrefix(name, "refs/") {
			if err := s.checkConflicts(name); err != nil {
				return err
			}
		}
	}
	l, err := lockfile.Acquire(s.loosePath(name))
	if err != nil {
		return err
	}
	if _, err := l.Write([]byte(content)); err != nil {
		l.Rollback()
		return err
	}
	return l.Commit()
}

// Update points the ref name (not following symbolic refs) at id.
func (s *Store) Update(name string, id object.ID) error {
	return s.write(name, id.String()+"\n")
}

// UpdateThrough updates the ref that name finally resolves to (so updating
// HEAD on a branch updates the branch).
func (s *Store) UpdateThrough(name string, id object.ID) error {
	final, err := s.Follow(name)
	if err != nil {
		return err
	}
	return s.Update(final, id)
}

// SetSymbolic makes name a symbolic ref pointing at target.
func (s *Store) SetSymbolic(name, target string) error {
	if err := CheckName(target); err != nil {
		return err
	}
	return s.write(name, "ref: "+target+"\n")
}

// Delete removes a ref, both its loose file and any packed-refs entry.
func (s *Store) Delete(name string) error {
	found := false
	p := s.loosePath(name)
	if _, err := os.Stat(p); err == nil {
		if err := os.Remove(p); err != nil {
			return err
		}
		found = true
		// Remove now-empty parent directories below refs/.
		stop := filepath.Join(s.gitDir, "refs")
		for d := filepath.Dir(p); d != stop && strings.HasPrefix(d, stop); d = filepath.Dir(d) {
			if os.Remove(d) != nil {
				break
			}
		}
	}
	ps, err := s.packed()
	if err != nil {
		return err
	}
	keep := ps[:0:0]
	for _, r := range ps {
		if r.Name == name {
			found = true
			continue
		}
		keep = append(keep, r)
	}
	if len(keep) != len(ps) {
		if err := s.writePacked(keep); err != nil {
			return err
		}
	}
	if !found {
		return &NotFoundError{Name: name}
	}
	return nil
}

func (s *Store) writePacked(rs []Ref) error {
	l, err := lockfile.Acquire(filepath.Join(s.gitDir, "packed-refs"))
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	buf.WriteString("# pack-refs with: peeled fully-peeled sorted \n")
	for _, r := range rs {
		fmt.Fprintf(&buf, "%s %s\n", r.ID, r.Name)
		if !r.Peeled.IsZero() {
			fmt.Fprintf(&buf, "^%s\n", r.Peeled)
		}
	}
	if _, err := l.Write(buf.Bytes()); err != nil {
		l.Rollback()
		return err
	}
	return l.Commit()
}
