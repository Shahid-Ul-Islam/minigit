package config

import "testing"

func TestParse(t *testing.T) {
	src := `# comment
[core]
	repositoryformatversion = 0
	FileMode = false ; trailing comment
	bare
[user]
	name = "Jane  Doe"  # spaces kept inside quotes
	email = jane@example.com
[branch "Main"]
	remote = origin
[init]
	defaultBranch = trunk \
	continued
[x]
	esc = "a\tb\\c\"d"
`
	c, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	check := func(key, want string) {
		t.Helper()
		if got, ok := c.Get(key); !ok || got != want {
			t.Errorf("%s = %q (%v), want %q", key, got, ok, want)
		}
	}
	check("core.repositoryformatversion", "0")
	check("core.filemode", "false")
	check("core.bare", "true")
	check("user.name", "Jane  Doe")
	check(Key("branch", "Main", "remote"), "origin")
	check("init.defaultbranch", "trunk \tcontinued") // as git 2.54 reads it
	check("x.esc", "a\tb\\c\"d")
	if c.Bool("core.filemode", true) || !c.Bool("core.bare", false) || !c.Bool("missing", true) {
		t.Error("Bool")
	}
}

func TestParseErrors(t *testing.T) {
	for _, src := range []string{"key = 1\n", "[core\n", "[core]\nx = \"open\n", "[core]\n!x\n", "[a]\nk = \\q\n"} {
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("Parse(%q) succeeded", src)
		}
	}
}

func TestInteriorWhitespace(t *testing.T) {
	c, err := Parse([]byte("[a]\n\tk = a \t b  \n\tj = x  y ;c\n"))
	if err != nil {
		t.Fatal(err)
	}
	if v, _ := c.Get("a.k"); v != "a \t b" {
		t.Errorf("a.k = %q", v)
	}
	if v, _ := c.Get("a.j"); v != "x  y" {
		t.Errorf("a.j = %q", v)
	}
}
