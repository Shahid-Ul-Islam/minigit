package repo

import (
	"bufio"
	"bytes"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// pattern is one line of a gitignore-style file.
type pattern struct {
	pat      string
	neg      bool
	dirOnly  bool
	anchored bool   // contains a slash: match the whole path relative to base
	base     string // directory of the .gitignore file, "" or "a/b/"
}

// Ignorer decides which untracked paths git ignores, following
// per-directory .gitignore files, .git/info/exclude and core.excludesFile.
type Ignorer struct {
	r      *Repo
	global [][]pattern // info/exclude, then core.excludesFile (lower precedence)
	perDir map[string][]pattern
	icase  bool
}

// NewIgnorer loads the repository-wide exclude files.
func (r *Repo) NewIgnorer() (*Ignorer, error) {
	ig := &Ignorer{r: r, perDir: map[string][]pattern{}, icase: r.Config.Bool("core.ignorecase", false)}
	ig.global = append(ig.global, parseIgnoreFile(filepath.Join(r.GitDir, "info", "exclude"), ""))
	excludes, ok := r.Config.Get("core.excludesfile")
	if ok {
		if strings.HasPrefix(excludes, "~/") {
			home, _ := os.UserHomeDir()
			excludes = filepath.Join(home, excludes[2:])
		}
	} else {
		xdg := os.Getenv("XDG_CONFIG_HOME")
		if xdg == "" {
			if home, err := os.UserHomeDir(); err == nil {
				xdg = filepath.Join(home, ".config")
			}
		}
		if xdg != "" {
			excludes = filepath.Join(xdg, "git", "ignore")
		}
	}
	if excludes != "" {
		ig.global = append(ig.global, parseIgnoreFile(excludes, ""))
	}
	return ig, nil
}

func parseIgnoreFile(file, base string) []pattern {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	return ParseIgnore(data, base)
}

// ParseIgnore parses gitignore content whose file lives in directory base
// ("" for the top level, else "dir/").
func ParseIgnore(data []byte, base string) []pattern {
	var out []pattern
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		line := strings.TrimSuffix(sc.Text(), "\r")
		if line == "" || line[0] == '#' {
			continue
		}
		// Trailing spaces are dropped unless escaped with a backslash.
		for strings.HasSuffix(line, " ") && !strings.HasSuffix(line, "\\ ") {
			line = line[:len(line)-1]
		}
		if line == "" {
			continue
		}
		p := pattern{base: base}
		if line[0] == '!' {
			p.neg = true
			line = line[1:]
		} else if strings.HasPrefix(line, `\!`) || strings.HasPrefix(line, `\#`) {
			line = line[1:]
		}
		if strings.HasSuffix(line, "/") {
			p.dirOnly = true
			line = strings.TrimRight(line, "/")
		}
		if line == "" {
			continue
		}
		if strings.Contains(line, "/") {
			p.anchored = true
			line = strings.TrimPrefix(line, "/")
		}
		p.pat = line
		out = append(out, p)
	}
	return out
}

func (ig *Ignorer) dirPatterns(dir string) []pattern {
	if ps, ok := ig.perDir[dir]; ok || ig.r == nil {
		return ps
	}
	base := ""
	if dir != "" {
		base = dir + "/"
	}
	ps := parseIgnoreFile(ig.r.Abs(path.Join(dir, ".gitignore")), base)
	ig.perDir[dir] = ps
	return ps
}

// match returns (matched, ignored) for the last pattern in ps matching p.
func (ig *Ignorer) match(ps []pattern, p string, isDir bool) (bool, bool) {
	for i := len(ps) - 1; i >= 0; i-- {
		pt := ps[i]
		if pt.dirOnly && !isDir {
			continue
		}
		if !strings.HasPrefix(p, pt.base) {
			continue
		}
		rel := p[len(pt.base):]
		pat := pt.pat
		if ig.icase {
			rel, pat = strings.ToLower(rel), strings.ToLower(pat)
		}
		var ok bool
		if pt.anchored {
			ok = Wildmatch(pat, rel)
		} else {
			ok = Wildmatch(pat, path.Base(rel))
		}
		if ok {
			return true, !pt.neg
		}
	}
	return false, false
}

// Ignored reports whether repository path p is ignored by its own
// patterns, assuming none of its parent directories is ignored.
func (ig *Ignorer) Ignored(p string, isDir bool) bool {
	// Per-directory files, deepest first, take precedence.
	dir := path.Dir(p)
	if dir == "." {
		dir = ""
	}
	for {
		if m, ign := ig.match(ig.dirPatterns(dir), p, isDir); m {
			return ign
		}
		if dir == "" {
			break
		}
		if dir = path.Dir(dir); dir == "." {
			dir = ""
		}
	}
	for _, ps := range ig.global {
		if m, ign := ig.match(ps, p, isDir); m {
			return ign
		}
	}
	return false
}

// IgnoredPath reports whether the file p is ignored, either itself or
// because one of its parent directories is.
func (ig *Ignorer) IgnoredPath(p string) bool {
	parts := strings.Split(p, "/")
	for i := 1; i < len(parts); i++ {
		if ig.Ignored(strings.Join(parts[:i], "/"), true) {
			return true
		}
	}
	return ig.Ignored(p, false)
}

// Wildmatch matches text against a gitignore glob in pathname mode: '*'
// and '?' do not match '/', "**" as a whole path component matches any
// number of directories, and [...] is a character class. It follows the
// structure of git's wildmatch.c.
func Wildmatch(pat, text string) bool {
	return wild(pat, 0, text, true) == wmMatch
}

// GlobMatch matches like Wildmatch but without pathname semantics: '*',
// '?' and classes also match '/', as for git branch --list and git tag -l.
func GlobMatch(pat, text string) bool {
	return wild(pat, 0, text, false) == wmMatch
}

const (
	wmMatch = iota
	wmNoMatch
	wmAbortAll
	wmAbortToStarStar
)

func wild(pat string, pi int, t string, pathname bool) int {
	for pi < len(pat) {
		pc := pat[pi]
		if len(t) == 0 && pc != '*' {
			return wmAbortAll
		}
		switch pc {
		case '\\':
			pi++
			if pi >= len(pat) || t[0] != pat[pi] {
				return wmNoMatch
			}
		case '?':
			if pathname && t[0] == '/' {
				return wmNoMatch
			}
		case '*':
			start := pi
			for pi < len(pat) && pat[pi] == '*' {
				pi++
			}
			matchSlash := false
			if !pathname {
				matchSlash = true
			} else if pi-start >= 2 {
				before := start == 0 || pat[start-1] == '/'
				after := pi == len(pat) || pat[pi] == '/'
				if before && after {
					matchSlash = true
					// "**/" also matches zero directories.
					if pi < len(pat) && wild(pat, pi+1, t, pathname) == wmMatch {
						return wmMatch
					}
				}
			}
			if pi == len(pat) {
				if !matchSlash && strings.IndexByte(t, '/') >= 0 {
					return wmAbortToStarStar
				}
				return wmMatch
			}
			for {
				if len(t) == 0 {
					return wmAbortAll
				}
				r := wild(pat, pi, t, pathname)
				if r != wmNoMatch && (!matchSlash || r != wmAbortToStarStar) {
					return r
				}
				if !matchSlash && t[0] == '/' {
					return wmAbortToStarStar
				}
				t = t[1:]
			}
		case '[':
			n, ok, valid := matchClass(pat[pi:], t[0])
			if !valid {
				// An unterminated class matches a literal '['.
				if t[0] != '[' {
					return wmNoMatch
				}
				break
			}
			if !ok || (pathname && t[0] == '/') {
				return wmNoMatch
			}
			pi += n - 1
		default:
			if t[0] != pc {
				return wmNoMatch
			}
		}
		pi++
		t = t[1:]
	}
	if len(t) == 0 {
		return wmMatch
	}
	return wmNoMatch
}

// matchClass matches c against the class starting at p[0] == '['. It
// returns the length of the class, whether c matched, and whether the
// class was well formed.
func matchClass(p string, c byte) (int, bool, bool) {
	i := 1
	negate := false
	if i < len(p) && (p[i] == '!' || p[i] == '^') {
		negate = true
		i++
	}
	matched := false
	first := true
	for i < len(p) {
		ch := p[i]
		if ch == ']' && !first {
			return i + 1, matched != negate, true
		}
		first = false
		if ch == '[' && i+1 < len(p) && p[i+1] == ':' {
			end := strings.Index(p[i+2:], ":]")
			if end >= 0 {
				if classMatch(p[i+2:i+2+end], c) {
					matched = true
				}
				i += end + 4
				continue
			}
		}
		if ch == '\\' && i+1 < len(p) {
			i++
			ch = p[i]
		}
		if i+2 < len(p) && p[i+1] == '-' && p[i+2] != ']' {
			hi := p[i+2]
			if hi == '\\' && i+3 < len(p) {
				hi = p[i+3]
				i++
			}
			if ch <= c && c <= hi {
				matched = true
			}
			i += 3
			continue
		}
		if ch == c {
			matched = true
		}
		i++
	}
	return 0, false, false
}

func classMatch(name string, c byte) bool {
	switch name {
	case "alnum":
		return isAlpha(c) || isDigit(c)
	case "alpha":
		return isAlpha(c)
	case "blank":
		return c == ' ' || c == '\t'
	case "cntrl":
		return c < 0x20 || c == 0x7f
	case "digit":
		return isDigit(c)
	case "graph":
		return c > 0x20 && c < 0x7f
	case "lower":
		return 'a' <= c && c <= 'z'
	case "print":
		return c >= 0x20 && c < 0x7f
	case "punct":
		return c > 0x20 && c < 0x7f && !isAlpha(c) && !isDigit(c)
	case "space":
		return c == ' ' || ('\t' <= c && c <= '\r')
	case "upper":
		return 'A' <= c && c <= 'Z'
	case "xdigit":
		return isDigit(c) || ('a' <= c && c <= 'f') || ('A' <= c && c <= 'F')
	}
	return false
}

func isAlpha(c byte) bool { return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' }
func isDigit(c byte) bool { return '0' <= c && c <= '9' }
