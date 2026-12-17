package repo

import (
	"strings"
	"testing"

	"minigit/internal/object"
)

func TestCheckoutRefusesDangerousPaths(t *testing.T) {
	r := newTestRepo(t)
	blob, _ := r.Objects.Write(object.TypeBlob, []byte("[core]\n\thooksPath = /tmp/evil\n"))
	for _, name := range []string{".git", ".GIT", ".."} {
		sub := &object.Tree{Entries: []object.TreeEntry{{Mode: object.ModeFile, Name: "config", ID: blob}}}
		subID, _ := r.Objects.Write(object.TypeTree, sub.Encode())
		root := &object.Tree{Entries: []object.TreeEntry{{Mode: object.ModeDir, Name: name, ID: subID}}}
		rootID, _ := r.Objects.Write(object.TypeTree, root.Encode())
		err := r.SwitchTrees(object.ZeroID, rootID, false)
		if err == nil || !strings.Contains(err.Error(), "invalid path") {
			t.Errorf("tree with %q: %v", name, err)
		}
	}
}
