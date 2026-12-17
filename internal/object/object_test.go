package object

import (
	"bytes"
	"testing"
)

func mustID(t *testing.T, s string) ID {
	t.Helper()
	id, err := ParseID(s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestBlobHash(t *testing.T) {
	cases := map[string]string{
		"":        "e69de29bb2d1d6434b8b29ae775ad8c2e48c5391",
		"hello\n": "ce013625030ba8dba906f756967f9e9ca394464a",
		"x":       "c1b0730e0133447badcfd47fd144e254807b06e1",
		"hello":   "b6fc4c620b67d95f953a5c1c1230aaab5db5a1b0",
	}
	for content, want := range cases {
		if got := Hash(TypeBlob, []byte(content)).String(); got != want {
			t.Errorf("blob %q: got %s want %s", content, got, want)
		}
	}
}

func TestEmptyTree(t *testing.T) {
	tr := &Tree{}
	if got := Hash(TypeTree, tr.Encode()).String(); got != "4b825dc642cb6eb9a060e54bf8d69288fbee4904" {
		t.Fatalf("empty tree: %s", got)
	}
}

// The expected hashes below were produced by git 2.54 for the same content.
func TestTreeAndCommitMatchGit(t *testing.T) {
	sub := &Tree{Entries: []TreeEntry{{ModeFile, "f", mustID(t, "c1b0730e0133447badcfd47fd144e254807b06e1")}}}
	subID := Hash(TypeTree, sub.Encode())
	if subID.String() != "2561a62d4223eb7660d3b6b02b707048382f4019" {
		t.Fatalf("subtree: %s", subID)
	}
	root := &Tree{Entries: []TreeEntry{
		{ModeSymlink, "link", mustID(t, "b6fc4c620b67d95f953a5c1c1230aaab5db5a1b0")},
		{ModeExec, "hello", mustID(t, "ce013625030ba8dba906f756967f9e9ca394464a")},
		{ModeDir, "d", subID},
	}}
	root.Sort()
	rootID := Hash(TypeTree, root.Encode())
	if rootID.String() != "d6e9ce747aa42af62ff284149b0bd30acb24067a" {
		t.Fatalf("root tree: %s", rootID)
	}
	c := &Commit{
		Tree:      rootID,
		Author:    Signature{"A U Thor", "author@example.com", 1112911993, "-0700"},
		Committer: Signature{"C O Mitter", "committer@example.com", 1112912053, "+0530"},
		Message:   "initial\n",
	}
	cid := Hash(TypeCommit, c.Encode())
	if cid.String() != "3a55b223bf2fbb257cfb3bc0060926f662a8efa0" {
		t.Fatalf("commit: %s", cid)
	}
	dc, err := DecodeCommit(c.Encode())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(dc.Encode(), c.Encode()) {
		t.Fatal("commit round trip mismatch")
	}
	tag := &Tag{Object: cid, Type: TypeCommit, Name: "v1", Tagger: &c.Committer, Message: "v1 msg\n"}
	if got := Hash(TypeTag, tag.Encode()).String(); got != "89fa50001c43fe6ec79872f3f50ab698f80dae0a" {
		t.Fatalf("tag: %s", got)
	}
	dt, err := DecodeTag(tag.Encode())
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(dt.Encode(), tag.Encode()) || dt.Tagger.Name != "C O Mitter" {
		t.Fatal("tag round trip mismatch")
	}
}

func TestTreeSortOrder(t *testing.T) {
	// "a.b" < "a/" (as directory) < "a0" because '.' < '/' < '0'.
	tr := &Tree{Entries: []TreeEntry{
		{ModeFile, "a0", ZeroID},
		{ModeDir, "a", ZeroID},
		{ModeFile, "a.b", ZeroID},
		{ModeFile, "B", ZeroID},
		{ModeFile, "ab", ZeroID},
	}}
	tr.Sort()
	var names []string
	for _, e := range tr.Entries {
		names = append(names, e.Name)
	}
	want := []string{"B", "a.b", "a", "a0", "ab"}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("order %v, want %v", names, want)
		}
	}
	// A file named "a" sorts before "a.b".
	if !NameLess("a", false, "a.b", false) || NameLess("a", true, "a.b", false) {
		t.Fatal("file/dir ordering wrong")
	}
}

func TestDecodeTreeErrors(t *testing.T) {
	bad := [][]byte{
		[]byte("100644 f"),
		[]byte("100644 f\x00short"),
		[]byte("1z0644 f\x00aaaaaaaaaaaaaaaaaaaa"),
		[]byte(" f\x00aaaaaaaaaaaaaaaaaaaa"),
		[]byte("100644 \x00aaaaaaaaaaaaaaaaaaaa"),
		[]byte("100644 a/b\x00aaaaaaaaaaaaaaaaaaaa"),
	}
	for _, b := range bad {
		if _, err := DecodeTree(b); err == nil {
			t.Errorf("DecodeTree(%q) succeeded", b)
		}
	}
}

func TestDecodeCommitErrors(t *testing.T) {
	good := "tree 4b825dc642cb6eb9a060e54bf8d69288fbee4904\nauthor A <a> 1 +0000\ncommitter C <c> 2 -0130\n\nmsg\n"
	if _, err := DecodeCommit([]byte(good)); err != nil {
		t.Fatal(err)
	}
	bad := []string{
		"",
		"author A <a> 1 +0000\n\n",
		"tree 123\nauthor A <a> 1 +0000\ncommitter C <c> 2 -0130\n\n",
		"tree 4b825dc642cb6eb9a060e54bf8d69288fbee4904\ncommitter C <c> 2 -0130\n\n",
		"tree 4b825dc642cb6eb9a060e54bf8d69288fbee4904\nauthor A <a> x +0000\ncommitter C <c> 2 -0130\n\n",
		"tree 4b825dc642cb6eb9a060e54bf8d69288fbee4904\nauthor A <a> 1 +0000\ncommitter C <c> 2 -0130\n",
		"tree 4b825dc642cb6eb9a060e54bf8d69288fbee4904\nauthor A <a> 1 0000\ncommitter C <c> 2 -0130\n\n",
	}
	for _, b := range bad {
		if _, err := DecodeCommit([]byte(b)); err == nil {
			t.Errorf("DecodeCommit(%q) succeeded", b)
		}
	}
}

func TestCommitExtraHeaders(t *testing.T) {
	raw := "tree 4b825dc642cb6eb9a060e54bf8d69288fbee4904\n" +
		"parent 3a55b223bf2fbb257cfb3bc0060926f662a8efa0\n" +
		"parent 89fa50001c43fe6ec79872f3f50ab698f80dae0a\n" +
		"author A <a> 1 +0000\ncommitter C <c> 2 -0130\n" +
		"encoding ISO-8859-1\n" +
		"gpgsig -----BEGIN PGP SIGNATURE-----\n \n abc\n -----END PGP SIGNATURE-----\n" +
		"\nmessage\n\nbody\n"
	c, err := DecodeCommit([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Parents) != 2 || len(c.Extra) != 2 || c.Extra[1].Key != "gpgsig" {
		t.Fatalf("decoded %+v", c)
	}
	if string(c.Encode()) != raw {
		t.Fatalf("round trip:\n%s", c.Encode())
	}
}

func TestSignature(t *testing.T) {
	s, err := ParseSignature("Jane Q. Doe <jane@example.com> 1700000000 -0730")
	if err != nil {
		t.Fatal(err)
	}
	if s.Name != "Jane Q. Doe" || s.Email != "jane@example.com" || s.When != 1700000000 || s.TZ != "-0730" {
		t.Fatalf("%+v", s)
	}
	if s.Time().Format("2006-01-02 15:04:05 -0700") != "2023-11-14 14:43:20 -0730" {
		t.Fatalf("time %v", s.Time())
	}
	if FormatTZ(-27000) != "-0730" || FormatTZ(19800) != "+0530" || FormatTZ(0) != "+0000" {
		t.Fatal("FormatTZ")
	}
}

func TestParseID(t *testing.T) {
	if _, err := ParseID("zz"); err == nil {
		t.Fatal("short id accepted")
	}
	if _, err := ParseID("g6e9ce747aa42af62ff284149b0bd30acb24067a"); err == nil {
		t.Fatal("non-hex id accepted")
	}
	id := mustID(t, "D6E9CE747AA42AF62FF284149B0BD30ACB24067A")
	if id.String() != "d6e9ce747aa42af62ff284149b0bd30acb24067a" || id.Short(7) != "d6e9ce7" {
		t.Fatal(id)
	}
}
