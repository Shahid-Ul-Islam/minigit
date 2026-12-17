package object

import (
	"bytes"
	"fmt"
	"strings"
)

// ExtraHeader is a commit or tag header that minigit does not interpret,
// such as "encoding", "gpgsig" or "mergetag". Multi-line values are stored
// with their continuation-line leading spaces removed.
type ExtraHeader struct {
	Key   string
	Value string
}

// Commit is a decoded commit object.
type Commit struct {
	Tree      ID
	Parents   []ID
	Author    Signature
	Committer Signature
	Extra     []ExtraHeader
	Message   string
}

func writeHeader(buf *bytes.Buffer, key, value string) {
	buf.WriteString(key)
	buf.WriteByte(' ')
	buf.WriteString(strings.ReplaceAll(value, "\n", "\n "))
	buf.WriteByte('\n')
}

// Encode returns the canonical byte form of the commit.
func (c *Commit) Encode() []byte {
	var buf bytes.Buffer
	writeHeader(&buf, "tree", c.Tree.String())
	for _, p := range c.Parents {
		writeHeader(&buf, "parent", p.String())
	}
	writeHeader(&buf, "author", c.Author.String())
	writeHeader(&buf, "committer", c.Committer.String())
	for _, h := range c.Extra {
		writeHeader(&buf, h.Key, h.Value)
	}
	buf.WriteByte('\n')
	buf.WriteString(c.Message)
	return buf.Bytes()
}

// header is one parsed header with continuation lines joined.
type header struct {
	key, value string
}

// splitHeaders splits an object into its headers and the message that
// follows the first blank line.
func splitHeaders(data []byte, kind string) ([]header, string, error) {
	var hs []header
	for {
		if len(data) == 0 {
			return nil, "", fmt.Errorf("corrupt %s: missing blank line before message", kind)
		}
		if data[0] == '\n' {
			return hs, string(data[1:]), nil
		}
		nl := bytes.IndexByte(data, '\n')
		if nl < 0 {
			return nil, "", fmt.Errorf("corrupt %s: unterminated header", kind)
		}
		line := string(data[:nl])
		data = data[nl+1:]
		if line[0] == ' ' {
			if len(hs) == 0 {
				return nil, "", fmt.Errorf("corrupt %s: continuation line without header", kind)
			}
			hs[len(hs)-1].value += "\n" + line[1:]
			continue
		}
		sp := strings.IndexByte(line, ' ')
		if sp <= 0 {
			return nil, "", fmt.Errorf("corrupt %s: malformed header %q", kind, line)
		}
		hs = append(hs, header{key: line[:sp], value: line[sp+1:]})
	}
}

// DecodeCommit parses the content of a commit object.
func DecodeCommit(data []byte) (*Commit, error) {
	hs, msg, err := splitHeaders(data, "commit")
	if err != nil {
		return nil, err
	}
	c := &Commit{Message: msg}
	i := 0
	next := func(key string) (string, bool) {
		if i < len(hs) && hs[i].key == key {
			i++
			return hs[i-1].value, true
		}
		return "", false
	}
	v, ok := next("tree")
	if !ok {
		return nil, fmt.Errorf("corrupt commit: missing tree header")
	}
	if c.Tree, err = ParseID(v); err != nil {
		return nil, fmt.Errorf("corrupt commit: bad tree: %v", err)
	}
	for {
		v, ok := next("parent")
		if !ok {
			break
		}
		p, err := ParseID(v)
		if err != nil {
			return nil, fmt.Errorf("corrupt commit: bad parent: %v", err)
		}
		c.Parents = append(c.Parents, p)
	}
	if v, ok = next("author"); !ok {
		return nil, fmt.Errorf("corrupt commit: missing author header")
	}
	if c.Author, err = ParseSignature(v); err != nil {
		return nil, fmt.Errorf("corrupt commit: author: %v", err)
	}
	if v, ok = next("committer"); !ok {
		return nil, fmt.Errorf("corrupt commit: missing committer header")
	}
	if c.Committer, err = ParseSignature(v); err != nil {
		return nil, fmt.Errorf("corrupt commit: committer: %v", err)
	}
	for _, h := range hs[i:] {
		c.Extra = append(c.Extra, ExtraHeader{Key: h.key, Value: h.value})
	}
	return c, nil
}

// Tag is a decoded annotated tag object.
type Tag struct {
	Object  ID
	Type    Type
	Name    string
	Tagger  *Signature // nil for very old tags without a tagger
	Extra   []ExtraHeader
	Message string
}

// Encode returns the canonical byte form of the tag.
func (t *Tag) Encode() []byte {
	var buf bytes.Buffer
	writeHeader(&buf, "object", t.Object.String())
	writeHeader(&buf, "type", t.Type.String())
	writeHeader(&buf, "tag", t.Name)
	if t.Tagger != nil {
		writeHeader(&buf, "tagger", t.Tagger.String())
	}
	for _, h := range t.Extra {
		writeHeader(&buf, h.Key, h.Value)
	}
	buf.WriteByte('\n')
	buf.WriteString(t.Message)
	return buf.Bytes()
}

// DecodeTag parses the content of an annotated tag object.
func DecodeTag(data []byte) (*Tag, error) {
	hs, msg, err := splitHeaders(data, "tag")
	if err != nil {
		return nil, err
	}
	t := &Tag{Message: msg}
	if len(hs) < 3 || hs[0].key != "object" || hs[1].key != "type" || hs[2].key != "tag" {
		return nil, fmt.Errorf("corrupt tag: expected object, type and tag headers")
	}
	if t.Object, err = ParseID(hs[0].value); err != nil {
		return nil, fmt.Errorf("corrupt tag: bad object: %v", err)
	}
	if t.Type, err = ParseType(hs[1].value); err != nil {
		return nil, fmt.Errorf("corrupt tag: %v", err)
	}
	if t.Name = hs[2].value; t.Name == "" || strings.Contains(t.Name, "\n") {
		return nil, fmt.Errorf("corrupt tag: bad tag name")
	}
	rest := hs[3:]
	if len(rest) > 0 && rest[0].key == "tagger" {
		sig, err := ParseSignature(rest[0].value)
		if err != nil {
			return nil, fmt.Errorf("corrupt tag: tagger: %v", err)
		}
		t.Tagger = &sig
		rest = rest[1:]
	}
	for _, h := range rest {
		t.Extra = append(t.Extra, ExtraHeader{Key: h.key, Value: h.value})
	}
	return t, nil
}
