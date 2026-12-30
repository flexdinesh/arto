// Package textdiff computes line diffs of plain text: the edits that turn
// one sequence of lines into another, and hunks of changes with unchanged
// context collapsed. It backs the admin's revision compare.
//
// The algorithm is Myers' O(ND) diff in its linear-space bisecting form, so
// memory stays O(N+M) whatever the inputs. Work is capped: once a diff has
// spent its budget, the regions still unresolved are reported as a whole
// replacement (all deleted, then all inserted). The result is always a valid
// edit script; it is minimal unless the budget ran out.
package textdiff

import "strings"

// Kind is the kind of an edit.
type Kind int

// Edit kinds.
const (
	Equal Kind = iota
	Delete
	Insert
)

// Edit is one line of a diff. Old and New are 1-based line numbers in the
// old and new text; Old is 0 for an insert and New is 0 for a delete.
type Edit struct {
	Kind Kind
	Old  int
	New  int
	Text string
}

// Hunk is a run of changes with up to the requested context lines around
// it. Skipped counts the unchanged lines hidden between the previous hunk
// (or the start) and this one.
type Hunk struct {
	Skipped int
	Edits   []Edit
}

// budget caps the work of one diff, counted in inner-loop steps (diagonals
// tried plus lines compared). It allows exact diffs of any real post edit
// and keeps a pathological pair of 100,000-line bodies to tens of
// milliseconds.
const budget = 1 << 23

// Split splits text into lines for Lines: CRLF is treated as LF and
// trailing newlines are ignored, so "" has no lines and "a\n" has one.
func Split(s string) []string {
	s = strings.TrimRight(strings.ReplaceAll(s, "\r\n", "\n"), "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

// Lines returns the edits that turn a into b, in order. Within each run of
// changes, deleted lines come before inserted ones.
func Lines(a, b []string) []Edit {
	d := newDiffer(a, b)
	d.diff(0, len(a), 0, len(b))
	return number(d.ops, a, b)
}

// newDiffer interns lines as ints so comparisons are cheap.
func newDiffer(a, b []string) *differ {
	ids := map[string]int{}
	intern := func(lines []string) []int {
		out := make([]int, len(lines))
		for i, l := range lines {
			id, ok := ids[l]
			if !ok {
				id = len(ids)
				ids[l] = id
			}
			out[i] = id
		}
		return out
	}
	return &differ{a: intern(a), b: intern(b), work: budget}
}

// op is an edit before line numbering: n lines of one kind.
type op struct {
	kind Kind
	n    int
}

type differ struct {
	a, b []int
	ops  []op
	work int // remaining budget
}

func (d *differ) emit(k Kind, n int) {
	if n <= 0 {
		return
	}
	if last := len(d.ops) - 1; last >= 0 && d.ops[last].kind == k {
		d.ops[last].n += n
		return
	}
	d.ops = append(d.ops, op{k, n})
}

// diff appends the edits turning a[aLo:aHi] into b[bLo:bHi].
func (d *differ) diff(aLo, aHi, bLo, bHi int) {
	prefix := 0
	for aLo+prefix < aHi && bLo+prefix < bHi && d.a[aLo+prefix] == d.b[bLo+prefix] {
		prefix++
	}
	d.emit(Equal, prefix)
	aLo, bLo = aLo+prefix, bLo+prefix
	suffix := 0
	for aHi-suffix > aLo && bHi-suffix > bLo && d.a[aHi-suffix-1] == d.b[bHi-suffix-1] {
		suffix++
	}
	aHi, bHi = aHi-suffix, bHi-suffix

	switch {
	case aLo == aHi:
		d.emit(Insert, bHi-bLo)
	case bLo == bHi:
		d.emit(Delete, aHi-aLo)
	default:
		if x, y, ok := d.bisect(aLo, aHi, bLo, bHi); ok {
			d.diff(aLo, x, bLo, y)
			d.diff(x, aHi, y, bHi)
		} else {
			d.emit(Delete, aHi-aLo)
			d.emit(Insert, bHi-bLo)
		}
	}
	d.emit(Equal, suffix)
}

// bisect finds a point (x, y) on an optimal edit path through
// a[aLo:aHi] × b[bLo:bHi] by running the Myers search forward from the top
// left and backward from the bottom right until the paths overlap. Both
// ranges are non-empty and differ at their first and last lines. It reports
// false when the budget runs out first.
func (d *differ) bisect(aLo, aHi, bLo, bHi int) (int, int, bool) {
	n, m := aHi-aLo, bHi-bLo
	maxD := (n + m + 1) / 2
	off := maxD + 1
	size := 2*maxD + 3
	vf := make([]int, size) // vf[off+k]: furthest x on diagonal k, forward
	vb := make([]int, size) // vb[off+k]: furthest x on diagonal k, backward (from the end)
	for i := range size {
		vf[i], vb[i] = -1, -1
	}
	vf[off+1], vb[off+1] = 0, 0
	delta := n - m
	odd := delta%2 != 0
	// Diagonals that ran off the box are skipped from then on.
	kfStart, kfEnd, kbStart, kbEnd := 0, 0, 0, 0
	for step := 0; step <= maxD; step++ {
		for k := -step + kfStart; k <= step-kfEnd; k += 2 {
			var x int
			if k == -step || (k != step && vf[off+k-1] < vf[off+k+1]) {
				x = vf[off+k+1]
			} else {
				x = vf[off+k-1] + 1
			}
			y := x - k
			for x < n && y < m && d.a[aLo+x] == d.b[bLo+y] {
				x, y = x+1, y+1
				d.work--
			}
			vf[off+k] = x
			if d.work--; d.work < 0 {
				return 0, 0, false
			}
			switch {
			case x > n:
				kfEnd += 2
			case y > m:
				kfStart += 2
			case odd:
				if kb := delta - k; kb >= -maxD-1 && kb <= maxD+1 && vb[off+kb] != -1 && x >= n-vb[off+kb] {
					return aLo + x, bLo + y, true
				}
			}
		}
		for k := -step + kbStart; k <= step-kbEnd; k += 2 {
			var x int
			if k == -step || (k != step && vb[off+k-1] < vb[off+k+1]) {
				x = vb[off+k+1]
			} else {
				x = vb[off+k-1] + 1
			}
			y := x - k
			for x < n && y < m && d.a[aHi-x-1] == d.b[bHi-y-1] {
				x, y = x+1, y+1
				d.work--
			}
			vb[off+k] = x
			if d.work--; d.work < 0 {
				return 0, 0, false
			}
			switch {
			case x > n:
				kbEnd += 2
			case y > m:
				kbStart += 2
			case !odd:
				if kf := delta - k; kf >= -maxD-1 && kf <= maxD+1 && vf[off+kf] != -1 {
					fx := vf[off+kf]
					if fx >= n-x {
						return aLo + fx, bLo + fx - kf, true
					}
				}
			}
		}
	}
	// Unreachable for non-empty ranges: the paths always meet by maxD.
	return 0, 0, false
}

// number expands ops into numbered edits, moving each run's deletes ahead
// of its inserts.
func number(ops []op, a, b []string) []Edit {
	var out []Edit
	i, j := 0, 0
	for len(ops) > 0 {
		if ops[0].kind == Equal {
			for range ops[0].n {
				out = append(out, Edit{Kind: Equal, Old: i + 1, New: j + 1, Text: a[i]})
				i, j = i+1, j+1
			}
			ops = ops[1:]
			continue
		}
		del, ins := 0, 0
		for len(ops) > 0 && ops[0].kind != Equal {
			if ops[0].kind == Delete {
				del += ops[0].n
			} else {
				ins += ops[0].n
			}
			ops = ops[1:]
		}
		for range del {
			out = append(out, Edit{Kind: Delete, Old: i + 1, Text: a[i]})
			i++
		}
		for range ins {
			out = append(out, Edit{Kind: Insert, New: j + 1, Text: b[j]})
			j++
		}
	}
	return out
}

// Count returns the number of inserted and deleted lines.
func Count(edits []Edit) (inserted, deleted int) {
	for _, e := range edits {
		switch e.Kind {
		case Insert:
			inserted++
		case Delete:
			deleted++
		}
	}
	return inserted, deleted
}

// Hunks groups edits into hunks of changes, each with up to context
// unchanged lines before and after. Only runs of two or more unchanged
// lines are hidden: hiding a single line saves nothing, so a one-line gap
// joins its neighbours. trailing counts the unchanged lines after the last
// hunk. Identical inputs have no hunks.
func Hunks(edits []Edit, context int) (hunks []Hunk, trailing int) {
	context = max(0, context)
	// Indexes of changed edits.
	var changed []int
	for i, e := range edits {
		if e.Kind != Equal {
			changed = append(changed, i)
		}
	}
	if len(changed) == 0 {
		return nil, len(edits)
	}
	prevEnd := 0 // end (exclusive) of the previous hunk
	for c := 0; c < len(changed); {
		start := max(prevEnd, changed[c]-context)
		if start-prevEnd == 1 {
			start = prevEnd
		}
		end := changed[c] + 1
		c++
		// Join the next change while the unchanged lines between them,
		// less both contexts, would hide fewer than two.
		for c < len(changed) && changed[c]-end-2*context < 2 {
			end = changed[c] + 1
			c++
		}
		end = min(len(edits), end+context)
		if len(edits)-end == 1 {
			end = len(edits)
		}
		hunks = append(hunks, Hunk{Skipped: start - prevEnd, Edits: edits[start:end]})
		prevEnd = end
	}
	return hunks, len(edits) - prevEnd
}
