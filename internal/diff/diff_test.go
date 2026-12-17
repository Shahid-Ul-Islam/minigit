package diff

import (
	"bytes"
	"fmt"
	"math/rand"
	"strconv"
	"strings"
	"testing"
)

// lcs computes the longest common subsequence length by dynamic
// programming, as a reference for minimality.
func lcs(a, b []string) int {
	dp := make([][]int, len(a)+1)
	for i := range dp {
		dp[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] > dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	return dp[0][0]
}

func randomLines(rng *rand.Rand, n, alphabet int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = strconv.Itoa(rng.Intn(alphabet)) + "\n"
	}
	return out
}

func checkResult(t *testing.T, a, b []string, r *Result) {
	t.Helper()
	var common []string
	for i, l := range a {
		if !r.Deleted[i] {
			common = append(common, l)
		}
	}
	var common2 []string
	for j, l := range b {
		if !r.Inserted[j] {
			common2 = append(common2, l)
		}
	}
	if strings.Join(common, "") != strings.Join(common2, "") {
		t.Fatalf("kept lines differ:\na=%q\nb=%q", a, b)
	}
	if want := len(a) + len(b) - 2*lcs(a, b); r.Edits() != want {
		t.Fatalf("not minimal: %d edits, want %d\na=%q\nb=%q", r.Edits(), want, a, b)
	}
}

func TestDiffMinimalRandom(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for iter := 0; iter < 3000; iter++ {
		a := randomLines(rng, rng.Intn(25), 1+rng.Intn(6))
		b := randomLines(rng, rng.Intn(25), 1+rng.Intn(6))
		checkResult(t, a, b, Diff(a, b))
	}
}

func TestDiffEdgeCases(t *testing.T) {
	cases := [][2][]string{
		{nil, nil},
		{nil, {"a\n"}},
		{{"a\n"}, nil},
		{{"a\n", "b\n"}, {"a\n", "b\n"}},
		{{"a\n", "b\n", "c\n"}, {"c\n", "b\n", "a\n"}},
		{{"x"}, {"x\n"}},
	}
	for _, c := range cases {
		checkResult(t, c[0], c[1], Diff(c[0], c[1]))
	}
}

// applyUnified is a small, strict patch applier used to check that the
// unified output reproduces the new text from the old one.
func applyUnified(t *testing.T, old []byte, patch string) []byte {
	t.Helper()
	a := Lines(old)
	var out []string
	pos := 0
	lines := strings.SplitAfter(patch, "\n")
	for i := 0; i < len(lines); i++ {
		l := lines[i]
		if l == "" {
			continue
		}
		if !strings.HasPrefix(l, "@@ ") {
			t.Fatalf("expected hunk header, got %q", l)
		}
		var aStart, aCount, bStart, bCount int
		hdr := strings.Fields(l[:strings.Index(l[3:], " @@")+3])
		parse := func(s string) (int, int) {
			s = s[1:]
			if k := strings.IndexByte(s, ','); k >= 0 {
				x, _ := strconv.Atoi(s[:k])
				y, _ := strconv.Atoi(s[k+1:])
				return x, y
			}
			x, _ := strconv.Atoi(s)
			return x, 1
		}
		aStart, aCount = parse(hdr[1])
		bStart, bCount = parse(hdr[2])
		_ = bStart
		from := aStart - 1
		if aCount == 0 {
			from = aStart
		}
		out = append(out, a[pos:from]...)
		pos = from
		seenA, seenB := 0, 0
		for seenA < aCount || seenB < bCount {
			i++
			l := lines[i]
			text := l[1:]
			if i+1 < len(lines) && strings.HasPrefix(lines[i+1], "\\ No newline") {
				text = strings.TrimSuffix(text, "\n")
				i++
			}
			switch l[0] {
			case ' ':
				if a[pos] != text {
					t.Fatalf("context mismatch at %d: %q vs %q", pos, a[pos], text)
				}
				out = append(out, text)
				pos++
				seenA++
				seenB++
			case '-':
				if a[pos] != text {
					t.Fatalf("delete mismatch at %d: %q vs %q", pos, a[pos], text)
				}
				pos++
				seenA++
			case '+':
				out = append(out, text)
				seenB++
			default:
				t.Fatalf("bad line %q", l)
			}
		}
	}
	out = append(out, a[pos:]...)
	return []byte(strings.Join(out, ""))
}

func TestUnifiedRoundTrip(t *testing.T) {
	rng := rand.New(rand.NewSource(2))
	for iter := 0; iter < 2000; iter++ {
		old := []byte(strings.Join(randomLines(rng, rng.Intn(40), 1+rng.Intn(8)), ""))
		new := []byte(strings.Join(randomLines(rng, rng.Intn(40), 1+rng.Intn(8)), ""))
		if rng.Intn(3) == 0 && len(old) > 0 {
			old = old[:len(old)-1] // no trailing newline
		}
		if rng.Intn(3) == 0 && len(new) > 0 {
			new = new[:len(new)-1]
		}
		ctx := rng.Intn(5)
		var buf bytes.Buffer
		if _, err := Unified(&buf, old, new, ctx); err != nil {
			t.Fatal(err)
		}
		if got := applyUnified(t, old, buf.String()); !bytes.Equal(got, new) {
			t.Fatalf("iteration %d (context %d): applying\n%s\nto %q gave %q, want %q", iter, ctx, buf.String(), old, got, new)
		}
	}
}

func TestUnifiedFormat(t *testing.T) {
	old := "a\nb\nc\nd\ne\nf\ng\nh\ni\nj\n"
	new := "a\nb\nC\nd\ne\nf\ng\nh\ni\nj\nk"
	var buf bytes.Buffer
	st, _ := Unified(&buf, []byte(old), []byte(new), 3)
	want := "@@ -1,6 +1,6 @@\n a\n b\n-c\n+C\n d\n e\n f\n" +
		"@@ -8,3 +8,4 @@ g\n h\n i\n j\n+k\n\\ No newline at end of file\n"
	if buf.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", buf.String(), want)
	}
	if st.Added != 2 || st.Deleted != 1 {
		t.Fatal(st)
	}
	buf.Reset()
	Unified(&buf, nil, []byte("x\n"), 3)
	if buf.String() != "@@ -0,0 +1 @@\n+x\n" {
		t.Fatalf("%q", buf.String())
	}
	buf.Reset()
	Unified(&buf, []byte("x\ny\n"), nil, 3)
	if buf.String() != "@@ -1,2 +0,0 @@\n-x\n-y\n" {
		t.Fatalf("%q", buf.String())
	}
}

func TestLargeDiffIsFast(t *testing.T) {
	var a, b []string
	for i := 0; i < 20000; i++ {
		a = append(a, fmt.Sprintf("line %d\n", i))
		if i%7 != 0 {
			b = append(b, fmt.Sprintf("line %d\n", i))
		} else {
			b = append(b, fmt.Sprintf("changed %d\n", i))
		}
	}
	r := Diff(a, b)
	if r.Edits() != 2*((20000+6)/7) {
		t.Fatal(r.Edits())
	}
}

func TestIsBinary(t *testing.T) {
	if IsBinary([]byte("text\n")) || !IsBinary([]byte("a\x00b")) {
		t.Fatal("IsBinary")
	}
	late := append(bytes.Repeat([]byte("x"), 9000), 0)
	if IsBinary(late) {
		t.Fatal("NUL after 8000 bytes counted")
	}
}
