package quote

import "testing"

func TestC(t *testing.T) {
	cases := map[string]string{
		"plain.txt":   "plain.txt",
		"with space":  "with space",
		"tab\there":   `"tab\there"`,
		`q"uote`:      `"q\"uote"`,
		`back\slash`:  `"back\\slash"`,
		"caf\xc3\xa9": `"caf\303\251"`,
		"del\x7f":     `"del\177"`,
		"nl\n":        `"nl\n"`,
	}
	for in, want := range cases {
		if got := C(in); got != want {
			t.Errorf("C(%q) = %s, want %s", in, got, want)
		}
	}
	if got := CSpace("with space"); got != `"with space"` {
		t.Errorf("CSpace = %s", got)
	}
}
