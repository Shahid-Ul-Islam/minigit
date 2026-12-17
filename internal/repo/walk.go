package repo

import (
	"container/heap"

	"minigit/internal/object"
)

// WalkItem is a commit produced by a history walk.
type WalkItem struct {
	ID     object.ID
	Commit *object.Commit
}

type queued struct {
	item WalkItem
	seq  int
}

type commitQueue []queued

func (q commitQueue) Len() int { return len(q) }
func (q commitQueue) Less(i, j int) bool {
	a, b := q[i].item.Commit.Committer.When, q[j].item.Commit.Committer.When
	if a != b {
		return a > b
	}
	return q[i].seq < q[j].seq
}
func (q commitQueue) Swap(i, j int) { q[i], q[j] = q[j], q[i] }
func (q *commitQueue) Push(x any)   { *q = append(*q, x.(queued)) }
func (q *commitQueue) Pop() any {
	old := *q
	x := old[len(old)-1]
	*q = old[:len(old)-1]
	return x
}

// Walk visits the commits reachable from include but not from exclude,
// newest committer date first (ties in the order commits were found), as
// git log does by default. fn returning false stops the walk.
func (r *Repo) Walk(include, exclude []object.ID, fn func(WalkItem) (bool, error)) error {
	hidden := map[object.ID]bool{}
	if len(exclude) > 0 {
		stack := append([]object.ID{}, exclude...)
		for len(stack) > 0 {
			id := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if hidden[id] {
				continue
			}
			hidden[id] = true
			c, err := r.ReadCommit(id)
			if err != nil {
				return err
			}
			stack = append(stack, c.Parents...)
		}
	}
	seen := map[object.ID]bool{}
	q := &commitQueue{}
	seq := 0
	push := func(id object.ID) error {
		if seen[id] || hidden[id] {
			return nil
		}
		seen[id] = true
		c, err := r.ReadCommit(id)
		if err != nil {
			return err
		}
		heap.Push(q, queued{item: WalkItem{ID: id, Commit: c}, seq: seq})
		seq++
		return nil
	}
	for _, id := range include {
		if err := push(id); err != nil {
			return err
		}
	}
	for q.Len() > 0 {
		it := heap.Pop(q).(queued).item
		more, err := fn(it)
		if err != nil || !more {
			return err
		}
		for _, p := range it.Commit.Parents {
			if err := push(p); err != nil {
				return err
			}
		}
	}
	return nil
}

// IsAncestor reports whether commit a is reachable from commit b
// (including a == b).
func (r *Repo) IsAncestor(a, b object.ID) (bool, error) {
	found := false
	err := r.Walk([]object.ID{b}, nil, func(it WalkItem) (bool, error) {
		if it.ID == a {
			found = true
			return false, nil
		}
		return true, nil
	})
	return found, err
}
