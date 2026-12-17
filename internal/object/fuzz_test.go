package object

import (
	"bytes"
	"testing"
)

// Decoding then encoding then decoding must be stable, and decoding must
// never panic on arbitrary input.

func FuzzDecodeTree(f *testing.F) {
	f.Add([]byte("100644 f\x00aaaaaaaaaaaaaaaaaaaa40000 d\x00bbbbbbbbbbbbbbbbbbbb"))
	f.Add([]byte(""))
	f.Add([]byte("100644 f"))
	f.Fuzz(func(t *testing.T, data []byte) {
		tr, err := DecodeTree(data)
		if err != nil {
			return
		}
		enc := tr.Encode()
		tr2, err := DecodeTree(enc)
		if err != nil {
			t.Fatalf("re-decode failed: %v", err)
		}
		if !bytes.Equal(tr2.Encode(), enc) {
			t.Fatal("tree encoding not stable")
		}
	})
}

func FuzzDecodeCommit(f *testing.F) {
	f.Add([]byte("tree 4b825dc642cb6eb9a060e54bf8d69288fbee4904\nauthor A <a> 1 +0000\ncommitter C <c> 2 -0130\n\nmsg\n"))
	f.Add([]byte("tree 4b825dc642cb6eb9a060e54bf8d69288fbee4904\nparent 4b825dc642cb6eb9a060e54bf8d69288fbee4904\nauthor A <a> 1 +0000\ncommitter C <c> 2 -0130\ngpgsig a\n b\n\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		c, err := DecodeCommit(data)
		if err != nil {
			return
		}
		enc := c.Encode()
		c2, err := DecodeCommit(enc)
		if err != nil {
			t.Fatalf("re-decode failed: %v\n%q", err, enc)
		}
		if !bytes.Equal(c2.Encode(), enc) {
			t.Fatal("commit encoding not stable")
		}
	})
}

func FuzzDecodeTag(f *testing.F) {
	f.Add([]byte("object 4b825dc642cb6eb9a060e54bf8d69288fbee4904\ntype tree\ntag v1\ntagger T <t> 5 +0100\n\nhi\n"))
	f.Add([]byte("object 4b825dc642cb6eb9a060e54bf8d69288fbee4904\ntype commit\ntag v1\n\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		tg, err := DecodeTag(data)
		if err != nil {
			return
		}
		enc := tg.Encode()
		tg2, err := DecodeTag(enc)
		if err != nil {
			t.Fatalf("re-decode failed: %v\n%q", err, enc)
		}
		if !bytes.Equal(tg2.Encode(), enc) {
			t.Fatal("tag encoding not stable")
		}
	})
}

func FuzzParseSignature(f *testing.F) {
	f.Add("A U Thor <a@b> 123 +0100")
	f.Fuzz(func(t *testing.T, s string) {
		sig, err := ParseSignature(s)
		if err != nil {
			return
		}
		sig2, err := ParseSignature(sig.String())
		if err != nil || sig2 != sig {
			t.Fatalf("signature not stable: %q -> %q (%v)", s, sig.String(), err)
		}
	})
}
