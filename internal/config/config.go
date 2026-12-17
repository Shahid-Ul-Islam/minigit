// Package config reads Git's INI-style configuration files.
//
// It understands sections, subsections, quoted values, escapes, comments
// and line continuations. Includes and conditional includes are ignored.
package config

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

type entry struct {
	key   string // "section.subsection.name" with section and name lowercased
	value string
	isSet bool // false for a key given without "=" (an implicit true)
}

// Config is an ordered list of settings; later settings override earlier
// ones.
type Config struct {
	entries []entry
}

// Key builds the lookup key for section, optional subsection and name.
func Key(section, subsection, name string) string {
	if subsection == "" {
		return strings.ToLower(section) + "." + strings.ToLower(name)
	}
	return strings.ToLower(section) + "." + subsection + "." + strings.ToLower(name)
}

// Get returns the last value of key and whether it was present.
func (c *Config) Get(key string) (string, bool) {
	if c == nil {
		return "", false
	}
	for i := len(c.entries) - 1; i >= 0; i-- {
		if c.entries[i].key == key {
			if !c.entries[i].isSet {
				return "true", true
			}
			return c.entries[i].value, true
		}
	}
	return "", false
}

// Keys returns the distinct keys that start with prefix, in first-seen
// order.
func (c *Config) Keys(prefix string) []string {
	var out []string
	seen := map[string]bool{}
	for _, e := range c.entries {
		if strings.HasPrefix(e.key, prefix) && !seen[e.key] {
			seen[e.key] = true
			out = append(out, e.key)
		}
	}
	return out
}

// Bool returns key interpreted as a Git boolean, or def if absent or
// unparseable.
func (c *Config) Bool(key string, def bool) bool {
	v, ok := c.Get(key)
	if !ok {
		return def
	}
	switch strings.ToLower(v) {
	case "true", "yes", "on", "1":
		return true
	case "false", "no", "off", "0", "":
		return false
	}
	if n, err := strconv.Atoi(v); err == nil {
		return n != 0
	}
	return def
}

// Merge appends the settings of o, which then take precedence.
func (c *Config) Merge(o *Config) {
	if o != nil {
		c.entries = append(c.entries, o.entries...)
	}
}

// ParseFile reads a config file. A missing file yields an empty config.
func ParseFile(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return &Config{}, nil
	}
	if err != nil {
		return nil, err
	}
	c, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("bad config file %s: %v", path, err)
	}
	return c, nil
}

// Parse parses the text of a config file.
func Parse(data []byte) (*Config, error) {
	c := &Config{}
	r := bufio.NewReader(bytes.NewReader(data))
	section := ""
	line := 1
	peek := func() (byte, bool) {
		b, err := r.ReadByte()
		if err != nil {
			return 0, false
		}
		r.UnreadByte()
		return b, true
	}
	skipLine := func() {
		for {
			b, err := r.ReadByte()
			if err != nil || b == '\n' {
				line++
				return
			}
		}
	}
	for {
		b, err := r.ReadByte()
		if err != nil {
			return c, nil
		}
		switch {
		case b == '\n':
			line++
		case b == ' ' || b == '\t' || b == '\r':
		case b == '#' || b == ';':
			skipLine()
		case b == '[':
			s, err := parseSection(r)
			if err != nil {
				return nil, fmt.Errorf("line %d: %v", line, err)
			}
			section = s
		case isKeyChar(b) && b != '-':
			if section == "" {
				return nil, fmt.Errorf("line %d: key outside of any section", line)
			}
			name := []byte{b}
			for {
				nb, ok := peek()
				if !ok || !isKeyChar(nb) {
					break
				}
				r.ReadByte()
				name = append(name, nb)
			}
			for {
				nb, ok := peek()
				if !ok || (nb != ' ' && nb != '\t') {
					break
				}
				r.ReadByte()
			}
			key := section + "." + strings.ToLower(string(name))
			nb, ok := peek()
			if !ok || nb == '\n' || nb == '#' || nb == ';' || nb == '\r' {
				c.entries = append(c.entries, entry{key: key})
				continue
			}
			if nb != '=' {
				return nil, fmt.Errorf("line %d: expected '=' after key %q", line, name)
			}
			r.ReadByte()
			v, lines, err := parseValue(r)
			if err != nil {
				return nil, fmt.Errorf("line %d: %v", line, err)
			}
			line += lines
			c.entries = append(c.entries, entry{key: key, value: v, isSet: true})
		default:
			return nil, fmt.Errorf("line %d: unexpected character %q", line, b)
		}
	}
}

func isKeyChar(b byte) bool {
	return 'a' <= b && b <= 'z' || 'A' <= b && b <= 'Z' || '0' <= b && b <= '9' || b == '-'
}

func parseSection(r *bufio.Reader) (string, error) {
	var name []byte
	for {
		b, err := r.ReadByte()
		if err != nil {
			return "", fmt.Errorf("unterminated section header")
		}
		if b == ']' {
			if len(name) == 0 {
				return "", fmt.Errorf("empty section name")
			}
			return strings.ToLower(string(name)), nil
		}
		if b == ' ' || b == '\t' {
			break
		}
		if !isKeyChar(b) && b != '.' {
			return "", fmt.Errorf("invalid section name character %q", b)
		}
		name = append(name, b)
	}
	// Subsection: [section "sub"]
	for {
		b, err := r.ReadByte()
		if err != nil {
			return "", fmt.Errorf("unterminated section header")
		}
		if b == ' ' || b == '\t' {
			continue
		}
		if b != '"' {
			return "", fmt.Errorf("expected quoted subsection")
		}
		break
	}
	var sub []byte
	for {
		b, err := r.ReadByte()
		if err != nil || b == '\n' {
			return "", fmt.Errorf("unterminated subsection")
		}
		if b == '"' {
			break
		}
		if b == '\\' {
			if b, err = r.ReadByte(); err != nil || b == '\n' {
				return "", fmt.Errorf("unterminated subsection")
			}
		}
		sub = append(sub, b)
	}
	if b, err := r.ReadByte(); err != nil || b != ']' {
		return "", fmt.Errorf("expected ']' after subsection")
	}
	return strings.ToLower(string(name)) + "." + string(sub), nil
}

func parseValue(r *bufio.Reader) (string, int, error) {
	var out []byte
	quoted := false
	lines := 0
	var pending []byte // interior whitespace, kept only if more text follows
	for {
		b, err := r.ReadByte()
		if err != nil || (b == '\n' && !quoted) {
			if quoted {
				return "", lines, fmt.Errorf("unterminated quoted value")
			}
			if err == nil {
				r.UnreadByte()
			}
			return string(out), lines, nil
		}
		if b == '\n' {
			return "", lines, fmt.Errorf("unterminated quoted value")
		}
		if !quoted && (b == '#' || b == ';') {
			for {
				b, err := r.ReadByte()
				if err != nil {
					return string(out), lines, nil
				}
				if b == '\n' {
					r.UnreadByte()
					return string(out), lines, nil
				}
			}
		}
		if !quoted && (b == ' ' || b == '\t' || b == '\r') {
			if len(out) > 0 {
				pending = append(pending, b)
			}
			continue
		}
		out = append(out, pending...)
		pending = pending[:0]
		switch b {
		case '"':
			quoted = !quoted
		case '\\':
			e, err := r.ReadByte()
			if err != nil {
				return "", lines, fmt.Errorf("bad escape at end of value")
			}
			switch e {
			case '\n':
				lines++
			case 'n':
				out = append(out, '\n')
			case 't':
				out = append(out, '\t')
			case 'b':
				if len(out) > 0 {
					out = out[:len(out)-1]
				}
			case '\\', '"':
				out = append(out, e)
			default:
				return "", lines, fmt.Errorf("invalid escape sequence \\%c", e)
			}
		default:
			out = append(out, b)
		}
	}
}

// GlobalPaths returns the user-level config files Git reads, in order of
// increasing precedence, honoring GIT_CONFIG_GLOBAL and XDG_CONFIG_HOME.
func GlobalPaths() []string {
	if p, ok := os.LookupEnv("GIT_CONFIG_GLOBAL"); ok {
		if p == "" {
			return nil
		}
		return []string{p}
	}
	var paths []string
	home, _ := os.UserHomeDir()
	xdg := os.Getenv("XDG_CONFIG_HOME")
	if xdg == "" && home != "" {
		xdg = filepath.Join(home, ".config")
	}
	if xdg != "" {
		paths = append(paths, filepath.Join(xdg, "git", "config"))
	}
	if home != "" {
		paths = append(paths, filepath.Join(home, ".gitconfig"))
	}
	return paths
}
