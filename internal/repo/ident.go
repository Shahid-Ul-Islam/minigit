package repo

import (
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"minigit/internal/object"
)

// isCrud reports whether git strips c from the ends of names and emails.
func isCrud(c byte) bool {
	return c <= 32 || strings.IndexByte(".,:;<>\"\\'", c) >= 0
}

// sanitizeIdent mirrors git's strbuf_addstr_without_crud: it trims crud
// characters from both ends and removes '<', '>' and newlines inside.
func sanitizeIdent(s string) string {
	for len(s) > 0 && isCrud(s[0]) {
		s = s[1:]
	}
	for len(s) > 0 && isCrud(s[len(s)-1]) {
		s = s[:len(s)-1]
	}
	return strings.Map(func(r rune) rune {
		if r == '<' || r == '>' || r == '\n' {
			return -1
		}
		return r
	}, s)
}

// Ident returns the author ("AUTHOR") or committer ("COMMITTER") identity
// from the GIT_<ROLE>_NAME/EMAIL/DATE environment variables, falling back
// to user.name and user.email in the configuration and the current time.
func (r *Repo) Ident(role string) (object.Signature, error) {
	var sig object.Signature
	name, ok := os.LookupEnv("GIT_" + role + "_NAME")
	if !ok {
		name, _ = r.Config.Get("user.name")
	}
	email, ok := os.LookupEnv("GIT_" + role + "_EMAIL")
	if !ok {
		email, ok = r.Config.Get("user.email")
		if !ok {
			email = os.Getenv("EMAIL")
		}
	}
	sig.Name, sig.Email = sanitizeIdent(name), sanitizeIdent(email)
	if sig.Name == "" || sig.Email == "" {
		return sig, fmt.Errorf("%s identity unknown\n\n*** Please tell me who you are.\n\nRun\n\n"+
			"  git config --global user.email \"you@example.com\"\n  git config --global user.name \"Your Name\"\n\n"+
			"to set your account's default identity, or set GIT_%s_NAME and GIT_%s_EMAIL.",
			role[:1]+strings.ToLower(role[1:]), role, role)
	}
	when, tz, err := DateFromEnv("GIT_" + role + "_DATE")
	if err != nil {
		return sig, err
	}
	sig.When, sig.TZ = when, tz
	return sig, nil
}

// DateFromEnv parses the date in environment variable key, or returns the
// current time in the local zone if it is unset.
func DateFromEnv(key string) (int64, string, error) {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return ParseDate(v)
	}
	now := time.Now()
	_, off := now.Zone()
	return now.Unix(), object.FormatTZ(off), nil
}

var (
	rawDateRE = regexp.MustCompile(`^@?(\d+)(?:\s+([+-]\d{4}))?$`)
	isoDateRE = regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2})[T ](\d{2}):(\d{2}):(\d{2})(?:[.,]\d+)?\s*(Z|[+-]\d{2}:?\d{2})?$`)
	rfcDateRE = regexp.MustCompile(`^(?:[A-Za-z]{3},\s+)?(\d{1,2})\s+([A-Za-z]{3})\s+(\d{4})\s+(\d{2}):(\d{2}):(\d{2})\s+([+-]\d{4})$`)
)

var months = map[string]time.Month{
	"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6,
	"jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12,
}

func localTZ(unix int64) string {
	_, off := time.Unix(unix, 0).In(time.Local).Zone()
	return object.FormatTZ(off)
}

// ParseDate parses the date formats git accepts in GIT_AUTHOR_DATE and
// GIT_COMMITTER_DATE: Git's internal "<unix> <tz>" form (optionally with
// '@'), RFC 2822 and ISO 8601. A date without a zone uses the local zone.
func ParseDate(s string) (int64, string, error) {
	s = strings.TrimSpace(s)
	if m := rawDateRE.FindStringSubmatch(s); m != nil {
		ts, err := strconv.ParseInt(m[1], 10, 64)
		if err != nil {
			return 0, "", fmt.Errorf("invalid date format: %s", s)
		}
		if m[2] == "" {
			return ts, localTZ(ts), nil
		}
		if _, err := object.ParseTZ(m[2]); err != nil {
			return 0, "", fmt.Errorf("invalid date format: %s", s)
		}
		return ts, m[2], nil
	}
	atoi := func(x string) int { n, _ := strconv.Atoi(x); return n }
	build := func(y, mo, d, h, mi, sec int, tz string) (int64, string, error) {
		if mo < 1 || mo > 12 || d < 1 || d > 31 || h > 23 || mi > 59 || sec > 60 {
			return 0, "", fmt.Errorf("invalid date format: %s", s)
		}
		if tz == "" {
			t := time.Date(y, time.Month(mo), d, h, mi, sec, 0, time.Local)
			return t.Unix(), localTZ(t.Unix()), nil
		}
		off, err := object.ParseTZ(tz)
		if err != nil {
			return 0, "", fmt.Errorf("invalid date format: %s", s)
		}
		t := time.Date(y, time.Month(mo), d, h, mi, sec, 0, time.FixedZone("", off))
		return t.Unix(), tz, nil
	}
	if m := isoDateRE.FindStringSubmatch(s); m != nil {
		tz := m[7]
		switch {
		case tz == "Z":
			tz = "+0000"
		case len(tz) == 6:
			tz = tz[:3] + tz[4:]
		}
		return build(atoi(m[1]), atoi(m[2]), atoi(m[3]), atoi(m[4]), atoi(m[5]), atoi(m[6]), tz)
	}
	if m := rfcDateRE.FindStringSubmatch(s); m != nil {
		mo, ok := months[strings.ToLower(m[2])]
		if !ok {
			return 0, "", fmt.Errorf("invalid date format: %s", s)
		}
		return build(atoi(m[3]), int(mo), atoi(m[1]), atoi(m[4]), atoi(m[5]), atoi(m[6]), m[7])
	}
	return 0, "", fmt.Errorf("invalid date format: %s", s)
}

// CleanupMode selects how a commit or tag message is normalized.
type CleanupMode int

// Cleanup modes, named after git's --cleanup values.
const (
	CleanupWhitespace CleanupMode = iota // strip trailing space, collapse blank lines
	CleanupStrip                         // whitespace, plus drop '#' comment lines
	CleanupVerbatim                      // leave the message unchanged
)

// ParseCleanup parses a --cleanup value.
func ParseCleanup(s string) (CleanupMode, error) {
	switch s {
	case "whitespace", "default", "scissors":
		return CleanupWhitespace, nil
	case "strip":
		return CleanupStrip, nil
	case "verbatim":
		return CleanupVerbatim, nil
	}
	return 0, fmt.Errorf("invalid cleanup mode %s", s)
}

func isGitSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// CleanupMessage normalizes a message as git's strbuf_stripspace does:
// trailing whitespace is removed from every line, leading and trailing
// blank lines are dropped, runs of blank lines become one, and the result
// ends in a newline (or is empty).
func CleanupMessage(msg string, mode CleanupMode) string {
	if mode == CleanupVerbatim {
		return msg
	}
	var b strings.Builder
	empties := 0
	for len(msg) > 0 {
		var line string
		if nl := strings.IndexByte(msg, '\n'); nl >= 0 {
			line, msg = msg[:nl], msg[nl+1:]
		} else {
			line, msg = msg, ""
		}
		if mode == CleanupStrip && strings.HasPrefix(line, "#") {
			continue
		}
		end := len(line)
		for end > 0 && isGitSpace(line[end-1]) {
			end--
		}
		line = line[:end]
		if line == "" {
			empties++
			continue
		}
		if empties > 0 && b.Len() > 0 {
			b.WriteByte('\n')
		}
		empties = 0
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.String()
}

// Subject returns the first paragraph of a message joined onto one line,
// as git's %s format does.
func Subject(msg string) string {
	var parts []string
	for _, line := range strings.Split(msg, "\n") {
		if strings.TrimSpace(line) == "" {
			if len(parts) > 0 {
				break
			}
			continue
		}
		parts = append(parts, strings.TrimRight(line, " \t\r"))
	}
	return strings.Join(parts, " ")
}
