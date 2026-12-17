package repo

import (
	"strconv"
	"testing"
)

func TestParseDate(t *testing.T) {
	t.Setenv("TZ", "America/New_York")
	// Expected values were produced by git 2.54 with TZ=America/New_York.
	cases := map[string]string{
		"1700000000 +0200":                "1700000000 +0200",
		"@1700000000 +0200":               "1700000000 +0200",
		"@1700000000":                     "1700000000 -0500",
		"1700000000":                      "1700000000 -0500",
		"Thu, 07 Apr 2005 22:13:13 +0200": "1112904793 +0200",
		"07 Apr 2005 22:13:13 -0130":      "1112917393 -0130",
		"2005-04-07T22:13:13":             "1112926393 -0400",
		"2005-04-07 22:13:13 +0200":       "1112904793 +0200",
		"2005-04-07T22:13:13Z":            "1112911993 +0000",
		"2005-04-07T22:13:13+02:00":       "1112904793 +0200",
		"2005-04-07T22:13:13.5 +0200":     "1112904793 +0200",
	}
	for in, want := range cases {
		ts, tz, err := ParseDate(in)
		if err != nil {
			t.Errorf("%q: %v", in, err)
			continue
		}
		if got := formatDate(ts, tz); got != want {
			t.Errorf("%q: got %s, want %s", in, got, want)
		}
	}
	for _, bad := range []string{"garbage", "2005-13-01T00:00:00", "1700000000 +02"} {
		if _, _, err := ParseDate(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func formatDate(ts int64, tz string) string {
	return strconv.FormatInt(ts, 10) + " " + tz
}

func TestCleanupMessage(t *testing.T) {
	cases := []struct {
		in   string
		mode CleanupMode
		want string
	}{
		{"msg", CleanupWhitespace, "msg\n"},
		{"\n\n  \nsubject  \n\n\n\nbody\t\n\n", CleanupWhitespace, "subject\n\nbody\n"},
		{"# not a comment\nx", CleanupWhitespace, "# not a comment\nx\n"},
		{"# comment\nx\n# c2\n\ny", CleanupStrip, "x\n\ny\n"},
		{"  \n\t\n", CleanupWhitespace, ""},
		{"keep  \n\n\n", CleanupVerbatim, "keep  \n\n\n"},
		{"  indented\n", CleanupWhitespace, "  indented\n"},
	}
	for _, c := range cases {
		if got := CleanupMessage(c.in, c.mode); got != c.want {
			t.Errorf("CleanupMessage(%q, %d) = %q, want %q", c.in, c.mode, got, c.want)
		}
	}
	if s := Subject("line one\nline two\n\nbody"); s != "line one line two" {
		t.Errorf("Subject = %q", s)
	}
}

func TestSanitizeIdent(t *testing.T) {
	cases := map[string]string{
		"  Jane Doe  ":   "Jane Doe",
		"\"quoted\"":     "quoted",
		"a<b>c":          "abc",
		"...dots...":     "dots",
		"line\nbreak":    "linebreak",
		"O'Brien":        "O'Brien",
		"x@example.com.": "x@example.com",
	}
	for in, want := range cases {
		if got := sanitizeIdent(in); got != want {
			t.Errorf("sanitizeIdent(%q) = %q, want %q", in, got, want)
		}
	}
}
