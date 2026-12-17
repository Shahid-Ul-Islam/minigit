package diff

import (
	"bytes"
	"testing"
)

// FuzzUnified checks that the unified diff of any two texts applies back
// to reproduce the new text, and that the diff is minimal for small inputs.
func FuzzUnified(f *testing.F) {
	f.Add([]byte("a\nb\nc\n"), []byte("a\nc\nd"), uint8(3))
	f.Add([]byte(""), []byte("x"), uint8(0))
	f.Fuzz(func(t *testing.T, old, new []byte, ctx uint8) {
		if len(old) > 2000 || len(new) > 2000 {
			return
		}
		var buf bytes.Buffer
		if _, err := Unified(&buf, old, new, int(ctx%6)); err != nil {
			t.Fatal(err)
		}
		if got := applyUnified(t, old, buf.String()); !bytes.Equal(got, new) {
			t.Fatalf("patch does not reproduce new text:\n%s", buf.String())
		}
		a, b := Lines(old), Lines(new)
		if len(a) < 60 && len(b) < 60 {
			checkResult(t, a, b, Diff(a, b))
		}
	})
}
