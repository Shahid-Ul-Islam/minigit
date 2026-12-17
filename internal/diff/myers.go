// Package diff computes line-based differences with Myers' O(ND)
// algorithm (in its linear-space, divide-and-conquer form) and formats
// them as unified diffs.
package diff

// Lines splits text into lines, each keeping its trailing newline. The
// last line has none if the text does not end in a newline.
func Lines(text []byte) []string {
	var out []string
	start := 0
	for i, c := range text {
		if c == '\n' {
			out = append(out, string(text[start:i+1]))
			start = i + 1
		}
	}
	if start < len(text) {
		out = append(out, string(text[start:]))
	}
	return out
}

// Result marks which lines of a were deleted and which lines of b were
// inserted; unmarked lines are common to both, in order.
type Result struct {
	Deleted  []bool
	Inserted []bool
}

// Edits returns the number of deleted plus inserted lines.
func (r *Result) Edits() int {
	n := 0
	for _, d := range r.Deleted {
		if d {
			n++
		}
	}
	for _, d := range r.Inserted {
		if d {
			n++
		}
	}
	return n
}

// Diff computes a minimal line diff between a and b.
func Diff(a, b []string) *Result {
	// Map lines to integers so comparisons are cheap.
	ids := map[string]int{}
	intern := func(ls []string) []int {
		out := make([]int, len(ls))
		for i, l := range ls {
			id, ok := ids[l]
			if !ok {
				id = len(ids)
				ids[l] = id
			}
			out[i] = id
		}
		return out
	}
	d := &differ{a: intern(a), b: intern(b)}
	d.res = &Result{Deleted: make([]bool, len(a)), Inserted: make([]bool, len(b))}
	n := len(a) + len(b) + 2
	d.vf = make([]int, 2*n+1)
	d.vb = make([]int, 2*n+1)
	d.off = n
	d.compare(0, len(a), 0, len(b))
	return d.res
}

type differ struct {
	a, b   []int
	res    *Result
	vf, vb []int
	off    int
}

func (d *differ) compare(aLo, aHi, bLo, bHi int) {
	for aLo < aHi && bLo < bHi && d.a[aLo] == d.b[bLo] {
		aLo++
		bLo++
	}
	for aLo < aHi && bLo < bHi && d.a[aHi-1] == d.b[bHi-1] {
		aHi--
		bHi--
	}
	switch {
	case aLo == aHi:
		for j := bLo; j < bHi; j++ {
			d.res.Inserted[j] = true
		}
		return
	case bLo == bHi:
		for i := aLo; i < aHi; i++ {
			d.res.Deleted[i] = true
		}
		return
	}
	x, y := d.middleSnake(aLo, aHi, bLo, bHi)
	d.compare(aLo, x, bLo, y)
	d.compare(x, aHi, y, bHi)
}

// middleSnake finds a point (x, y) on an optimal edit path through the
// box a[aLo:aHi] x b[bLo:bHi] that splits the problem roughly in half.
func (d *differ) middleSnake(aLo, aHi, bLo, bHi int) (int, int) {
	n, m := aHi-aLo, bHi-bLo
	delta := n - m
	odd := delta&1 != 0
	off := d.off
	vf, vb := d.vf, d.vb
	vf[off+1] = 0
	vb[off+1] = 0
	maxD := (n + m + 1) / 2
	for D := 0; D <= maxD; D++ {
		// Forward search: furthest reaching D-paths from the top left.
		for k := -D; k <= D; k += 2 {
			var x int
			if k == -D || (k != D && vf[off+k-1] < vf[off+k+1]) {
				x = vf[off+k+1]
			} else {
				x = vf[off+k-1] + 1
			}
			y := x - k
			for x < n && y < m && d.a[aLo+x] == d.b[bLo+y] {
				x++
				y++
			}
			vf[off+k] = x
			if odd {
				// Backward diagonal c = delta - k must lie in [-(D-1), D-1].
				if c := delta - k; c >= -(D-1) && c <= D-1 && x+vb[off+c] >= n {
					return aLo + x, bLo + y
				}
			}
		}
		// Backward search from the bottom right, in reversed coordinates.
		for k := -D; k <= D; k += 2 {
			var x int
			if k == -D || (k != D && vb[off+k-1] < vb[off+k+1]) {
				x = vb[off+k+1]
			} else {
				x = vb[off+k-1] + 1
			}
			y := x - k
			for x < n && y < m && d.a[aHi-1-x] == d.b[bHi-1-y] {
				x++
				y++
			}
			vb[off+k] = x
			if !odd {
				if c := delta - k; c >= -D && c <= D && x+vf[off+c] >= n {
					return aHi - x, bHi - y
				}
			}
		}
	}
	// Unreachable for consistent inputs; fall back to a trivial split.
	return aLo + n/2, bLo + m/2
}
