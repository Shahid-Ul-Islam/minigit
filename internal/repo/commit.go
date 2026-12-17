package repo

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"minigit/internal/object"
)

// CommitOptions controls Commit.
type CommitOptions struct {
	Message         string
	HaveMessage     bool // false means reuse the amended commit's message
	Cleanup         CleanupMode
	All             bool // -a: stage modifications and deletions of tracked files first
	AllowEmpty      bool
	AllowEmptyMsg   bool
	Amend           bool
	Author          *object.Signature // overrides the environment (--author)
	ResetAuthorDate bool
}

// CommitResult describes a new commit.
type CommitResult struct {
	ID      object.ID
	Branch  string // short branch name, "" when detached
	Root    bool
	Subject string
	Parent  object.ID // first parent, zero for a root commit
	Tree    object.ID
}

// ErrNothingToCommit is returned when the index matches the parent.
var ErrNothingToCommit = errors.New("nothing to commit")

// ErrEmptyMessage is returned when the cleaned-up message is empty.
var ErrEmptyMessage = errors.New("Aborting commit due to empty commit message.")

// Commit records the index as a new commit on the current branch (or a
// detached HEAD).
func (r *Repo) Commit(opt CommitOptions) (*CommitResult, error) {
	if _, err := os.Stat(filepath.Join(r.GitDir, "MERGE_HEAD")); err == nil {
		return nil, fmt.Errorf("a merge is in progress (MERGE_HEAD exists); minigit cannot conclude merges yet")
	}
	if opt.All {
		if err := r.Add([]string{""}, AddOptions{Update: true}); err != nil {
			return nil, err
		}
	}
	head, err := r.ReadHead()
	if err != nil {
		return nil, err
	}
	var parents []object.ID
	var old *object.Commit
	if opt.Amend {
		if head.Unborn() {
			return nil, fmt.Errorf("you have nothing to amend")
		}
		if old, err = r.ReadCommit(head.ID); err != nil {
			return nil, err
		}
		parents = old.Parents
	} else if !head.Unborn() {
		parents = []object.ID{head.ID}
	}
	lk, err := r.LockIndex()
	if err != nil {
		return nil, err
	}
	defer lk.Rollback()
	tree, err := r.WriteTree(lk.Index)
	if err != nil {
		return nil, err
	}
	if !opt.AllowEmpty {
		var parentTree object.ID
		if len(parents) > 0 {
			pc, err := r.ReadCommit(parents[0])
			if err != nil {
				return nil, err
			}
			parentTree = pc.Tree
		} else {
			parentTree = object.Hash(object.TypeTree, nil)
		}
		if tree == parentTree {
			if opt.Amend {
				return nil, fmt.Errorf("you asked to amend the most recent commit, but doing so would make it empty; " +
					"repeat the command with --allow-empty")
			}
			return nil, ErrNothingToCommit
		}
	}
	msg := opt.Message
	if !opt.HaveMessage {
		if old == nil {
			return nil, fmt.Errorf("no commit message given; use -m or -F (minigit does not start an editor)")
		}
		msg = old.Message
	} else {
		msg = CleanupMessage(msg, opt.Cleanup)
	}
	if msg == "" && !opt.AllowEmptyMsg {
		return nil, ErrEmptyMessage
	}
	committer, err := r.Ident("COMMITTER")
	if err != nil {
		return nil, err
	}
	var author object.Signature
	switch {
	case opt.Author != nil:
		author = *opt.Author
		if author.TZ == "" {
			a, err := r.Ident("AUTHOR")
			if err != nil {
				return nil, err
			}
			author.When, author.TZ = a.When, a.TZ
		}
	case old != nil && !opt.ResetAuthorDate:
		author = old.Author
	default:
		if author, err = r.Ident("AUTHOR"); err != nil {
			return nil, err
		}
	}
	c := &object.Commit{Tree: tree, Parents: parents, Author: author, Committer: committer, Message: msg}
	if old != nil {
		c.Extra = keepOnAmend(old.Extra)
	}
	id, err := r.Objects.Write(object.TypeCommit, c.Encode())
	if err != nil {
		return nil, err
	}
	if err := r.Refs.UpdateThrough("HEAD", id); err != nil {
		return nil, err
	}
	// The index was only read under the lock; release it unchanged.
	lk.Rollback()
	res := &CommitResult{ID: id, Branch: head.ShortBranch(), Root: len(parents) == 0, Subject: Subject(msg), Tree: tree}
	if len(parents) > 0 {
		res.Parent = parents[0]
	}
	return res, nil
}

// keepOnAmend keeps headers that describe the content (encoding) and drops
// signatures, which an amended commit invalidates.
func keepOnAmend(hs []object.ExtraHeader) []object.ExtraHeader {
	var out []object.ExtraHeader
	for _, h := range hs {
		if h.Key == "encoding" {
			out = append(out, h)
		}
	}
	return out
}

// ParseAuthor parses a --author value "Name <email>".
func ParseAuthor(s string) (*object.Signature, error) {
	lt, gt := -1, -1
	for i := 0; i < len(s); i++ {
		if s[i] == '<' && lt < 0 {
			lt = i
		}
		if s[i] == '>' {
			gt = i
		}
	}
	if lt < 0 || gt < lt {
		return nil, fmt.Errorf("--author '%s' is not 'Name <email>'", s)
	}
	name, email := sanitizeIdent(s[:lt]), sanitizeIdent(s[lt+1:gt])
	if name == "" {
		return nil, fmt.Errorf("--author '%s' has an empty name", s)
	}
	return &object.Signature{Name: name, Email: email}, nil
}
