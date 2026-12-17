package repo

import "testing"

func TestWildmatch(t *testing.T) {
	cases := []struct {
		pat, text string
		want      bool
	}{
		{"foo", "foo", true},
		{"foo", "bar", false},
		{"*.o", "a.o", true},
		{"*.o", "dir/a.o", false},
		{"a?c", "abc", true},
		{"a?c", "a/c", false},
		{"**/foo", "foo", true},
		{"**/foo", "a/b/foo", true},
		{"a/**/b", "a/b", true},
		{"a/**/b", "a/x/y/b", true},
		{"a/**", "a/x/y", true},
		{"a/**", "a", false},
		{"a**b", "a/b", false},
		{"a**b", "axxb", true},
		{"[abc]x", "bx", true},
		{"[!abc]x", "bx", false},
		{"[a-c]x", "dx", false},
		{"[[:digit:]]*", "9lives", true},
		{"\\*", "*", true},
		{"\\*", "a", false},
		{"[", "[", true},
		{"*", "", true},
		{"a*", "abc/d", false},
	}
	for _, c := range cases {
		if got := Wildmatch(c.pat, c.text); got != c.want {
			t.Errorf("Wildmatch(%q, %q) = %v, want %v", c.pat, c.text, got, c.want)
		}
	}
}

func TestGlobMatch(t *testing.T) {
	if !GlobMatch("n*", "nested/name") || !GlobMatch("v?", "v1") || GlobMatch("v?", "v10") {
		t.Fatal("GlobMatch")
	}
}

func TestIgnorePatterns(t *testing.T) {
	ig := &Ignorer{perDir: map[string][]pattern{
		"":    ParseIgnore([]byte("# comment\n*.log\n!keep.log\nbuild/\n/top\ndocs/*.tmp\nspace\\ \n"), ""),
		"sub": ParseIgnore([]byte("local\n!*.log\n"), "sub/"),
	}}
	cases := []struct {
		p     string
		isDir bool
		want  bool
	}{
		{"a.log", false, true},
		{"x/y/a.log", false, true},
		{"keep.log", false, false},
		{"build", true, true},
		{"build", false, false},
		{"x/build", true, true},
		{"top", false, true},
		{"x/top", false, false},
		{"docs/a.tmp", false, true},
		{"docs/x/a.tmp", false, false},
		{"sub/local", false, true},
		{"sub/a.log", false, false},
		{"space ", false, true},
	}
	for _, c := range cases {
		if got := ig.Ignored(c.p, c.isDir); got != c.want {
			t.Errorf("Ignored(%q, %v) = %v, want %v", c.p, c.isDir, got, c.want)
		}
	}
	if !ig.IgnoredPath("build/out/x.o") {
		t.Error("file inside ignored directory not ignored")
	}
}

func TestRelative(t *testing.T) {
	cases := []struct{ prefix, p, want string }{
		{"", "a/b", "a/b"},
		{"a/", "a/b", "b"},
		{"a/", "c", "../c"},
		{"a/b/", "a/c/d", "../c/d"},
		{"a/", "a", "./"},
		{"a/b/", "a", "../"},
		{"a/b/c/", "a", "../../"},
	}
	for _, c := range cases {
		if got := Relative(c.prefix, c.p); got != c.want {
			t.Errorf("Relative(%q, %q) = %q, want %q", c.prefix, c.p, got, c.want)
		}
	}
}
