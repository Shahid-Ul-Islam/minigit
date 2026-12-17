package object

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Signature is an author, committer or tagger identity with a timestamp.
type Signature struct {
	Name  string
	Email string
	When  int64  // seconds since the Unix epoch
	TZ    string // offset such as "+0200", exactly as recorded
}

// String formats the signature as it appears in commit and tag headers.
func (s Signature) String() string {
	return s.Name + " <" + s.Email + "> " + strconv.FormatInt(s.When, 10) + " " + s.TZ
}

// Time returns the timestamp in the signature's own time zone.
func (s Signature) Time() time.Time {
	off, _ := ParseTZ(s.TZ)
	return time.Unix(s.When, 0).In(time.FixedZone("", off))
}

// ParseTZ converts a "+hhmm" or "-hhmm" offset to seconds east of UTC.
func ParseTZ(tz string) (int, error) {
	if len(tz) != 5 || (tz[0] != '+' && tz[0] != '-') {
		return 0, fmt.Errorf("invalid time zone %q", tz)
	}
	n, err := strconv.Atoi(tz[1:])
	if err != nil {
		return 0, fmt.Errorf("invalid time zone %q", tz)
	}
	off := (n/100)*3600 + (n%100)*60
	if tz[0] == '-' {
		off = -off
	}
	return off, nil
}

// FormatTZ converts seconds east of UTC to Git's "+hhmm" form.
func FormatTZ(off int) string {
	sign := byte('+')
	if off < 0 {
		sign = '-'
		off = -off
	}
	off /= 60
	return fmt.Sprintf("%c%02d%02d", sign, off/60, off%60)
}

// ParseSignature parses "Name <email> 1234567890 +0000".
func ParseSignature(s string) (Signature, error) {
	var sig Signature
	lt := strings.IndexByte(s, '<')
	gt := strings.LastIndexByte(s, '>')
	if lt < 0 || gt < lt {
		return sig, fmt.Errorf("malformed identity %q", s)
	}
	sig.Name = strings.TrimSuffix(s[:lt], " ")
	sig.Email = s[lt+1 : gt]
	rest := s[gt+1:]
	if !strings.HasPrefix(rest, " ") {
		return sig, fmt.Errorf("malformed identity %q: missing date", s)
	}
	fields := strings.Split(rest[1:], " ")
	if len(fields) != 2 {
		return sig, fmt.Errorf("malformed identity %q: bad date", s)
	}
	when, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil || fields[0] == "" || fields[0][0] == '+' {
		return sig, fmt.Errorf("malformed identity %q: bad timestamp", s)
	}
	if _, err := ParseTZ(fields[1]); err != nil {
		return sig, fmt.Errorf("malformed identity %q: bad time zone", s)
	}
	sig.When, sig.TZ = when, fields[1]
	return sig, nil
}
