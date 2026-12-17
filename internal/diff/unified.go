package diff

import (
	"bytes"
	"fmt"
	"io"
	"strings"
)

// IsBinary reports whether data looks binary to git: it contains a NUL
// byte within the first 8000 bytes.
func IsBinary(data []byte) bool {
	if len(data) > 8000 {
		data = data[:8000]
	}
	return bytes.IndexByte(data, 0) >= 0
}

// Stats counts changed lines.
type Stats struct {
	Added, Deleted int
}

// op is one line of an edit script.
type op struct {
	kind byte // ' ', '-', '+'
	line string
	ai   int // index in a (for ' ' and '-')
	bi   int // index in b (for ' ' and '+')
}

func script(a, b []string, r *Result) []op {
	var ops []op
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && r.Deleted[i]:
			ops = append(ops, op{'-', a[i], i, j})
			i++
		case j < len(b) && r.Inserted[j]:
			ops = append(ops, op{'+', b[j], i, j})
			j++
		default:
			ops = append(ops, op{' ', a[i], i, j})
			i++
			j++
		}
	}
	return ops
}

// funcLine implements git's default hunk-header context: the nearest line
// before the hunk (in the old text) that starts with a letter, '_' or '$',
// cut to 80 bytes with trailing whitespace removed.
func funcLine(a []string, start int) string {
	for i := start - 1; i >= 0; i-- {
		l := a[i]
		if l == "" {
			continue
		}
		c := l[0]
		if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || c == '_' || c == '$' {
			if len(l) > 80 {
				l = l[:80]
			}
			return strings.TrimRight(l, " \t\n\r\v\f")
		}
	}
	return ""
}

func hunkRange(start, count int) string {
	if count == 0 {
		start-- // an empty range names the line before it
	}
	if count == 1 {
		return fmt.Sprintf("%d", start+1)
	}
	return fmt.Sprintf("%d,%d", start+1, count)
}

func writeLine(w *bytes.Buffer, kind byte, line string) {
	w.WriteByte(kind)
	w.WriteString(line)
	if len(line) == 0 || line[len(line)-1] != '\n' {
		w.WriteString("\n\\ No newline at end of file\n")
	}
}

// Unified writes the hunks of a unified diff between old and new with the
// given number of context lines and returns the line counts. It writes
// nothing if the texts are equal.
func Unified(w io.Writer, old, new []byte, context int) (Stats, error) {
	a, b := Lines(old), Lines(new)
	r := Diff(a, b)
	ops := script(a, b, r)
	var st Stats
	var buf bytes.Buffer
	for start := 0; start < len(ops); {
		// Find the next change.
		for start < len(ops) && ops[start].kind == ' ' {
			start++
		}
		if start == len(ops) {
			break
		}
		lo := start - context
		if lo < 0 {
			lo = 0
		}
		// Extend while the gap to the next change is at most 2*context.
		end := start
		for {
			for end < len(ops) && ops[end].kind != ' ' {
				end++
			}
			gap := end
			for gap < len(ops) && ops[gap].kind == ' ' {
				gap++
			}
			if gap < len(ops) && gap-end <= 2*context {
				end = gap
				continue
			}
			break
		}
		hi := end + context
		if hi > len(ops) {
			hi = len(ops)
		}
		aStart, bStart := ops[lo].ai, ops[lo].bi
		aCount, bCount := 0, 0
		for _, o := range ops[lo:hi] {
			if o.kind != '+' {
				aCount++
			}
			if o.kind != '-' {
				bCount++
			}
		}
		fmt.Fprintf(&buf, "@@ -%s +%s @@", hunkRange(aStart, aCount), hunkRange(bStart, bCount))
		if f := funcLine(a, aStart); f != "" {
			buf.WriteByte(' ')
			buf.WriteString(f)
		}
		buf.WriteByte('\n')
		for _, o := range ops[lo:hi] {
			writeLine(&buf, o.kind, o.line)
			switch o.kind {
			case '+':
				st.Added++
			case '-':
				st.Deleted++
			}
		}
		start = end
	}
	_, err := w.Write(buf.Bytes())
	return st, err
}

// Count returns the added and deleted line counts without formatting.
func Count(old, new []byte) Stats {
	a, b := Lines(old), Lines(new)
	r := Diff(a, b)
	var st Stats
	for _, d := range r.Deleted {
		if d {
			st.Deleted++
		}
	}
	for _, d := range r.Inserted {
		if d {
			st.Added++
		}
	}
	return st
}
