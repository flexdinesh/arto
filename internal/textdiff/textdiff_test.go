package textdiff

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

// apply checks that edits are a valid script from a to b: replaying the
// equal and delete lines yields a, the equal and insert lines yield b, and
// every line number matches its position.
func apply(t *testing.T, a, b []string, edits []Edit) {
	t.Helper()
	var gotA, gotB []string
	for _, e := range edits {
		switch e.Kind {
		case Equal:
			if e.Old != len(gotA)+1 || e.New != len(gotB)+1 {
				t.Fatalf("equal %q numbered %d/%d, want %d/%d", e.Text, e.Old, e.New, len(gotA)+1, len(gotB)+1)
			}
			gotA, gotB = append(gotA, e.Text), append(gotB, e.Text)
		case Delete:
			if e.Old != len(gotA)+1 || e.New != 0 {
				t.Fatalf("delete %q numbered %d/%d", e.Text, e.Old, e.New)
			}
			gotA = append(gotA, e.Text)
		case Insert:
			if e.New != len(gotB)+1 || e.Old != 0 {
				t.Fatalf("insert %q numbered %d/%d", e.Text, e.Old, e.New)
			}
			gotB = append(gotB, e.Text)
		}
	}
	if !slices.Equal(gotA, a) || !slices.Equal(gotB, b) {
		t.Fatalf("edits do not replay:\n a=%q got %q\n b=%q got %q", a, gotA, b, gotB)
	}
}

// script renders edits as " x", "-x", "+x" lines.
func script(edits []Edit) string {
	var s []string
	for _, e := range edits {
		s = append(s, string(" -+"[e.Kind])+e.Text)
	}
	return strings.Join(s, "\n")
}

func TestLines(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, a, b, want string
	}{
		{"identical", "a\nb\nc", "a\nb\nc", " a\n b\n c"},
		{"both empty", "", "", ""},
		{"from empty", "", "a\nb", "+a\n+b"},
		{"to empty", "a\nb", "", "-a\n-b"},
		{"insert", "a\nc", "a\nb\nc", " a\n+b\n c"},
		{"insert at end", "a\nb", "a\nb\nc", " a\n b\n+c"},
		{"delete", "a\nb\nc", "a\nc", " a\n-b\n c"},
		{"delete at start", "a\nb\nc", "b\nc", "-a\n b\n c"},
		{"change", "a\nb\nc", "a\nB\nc", " a\n-b\n+B\n c"},
		{"change run deletes first", "a\nb\nc\nd", "a\nX\nY\nd", " a\n-b\n-c\n+X\n+Y\n d"},
		{"all different", "a\nb", "c\nd", "-a\n-b\n+c\n+d"},
		{"crlf and trailing newline ignored", "a\r\nb\r\n", "a\nb", " a\n b"},
		{"repeated lines", "x\nx\ny", "x\ny\nx\ny", " x\n+y\n+x\n y"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			a, b := Split(c.a), Split(c.b)
			edits := Lines(a, b)
			apply(t, a, b, edits)
			got := script(edits)
			if c.name == "repeated lines" {
				// Several minimal scripts exist; only the cost is fixed.
				if ins, del := Count(edits); ins != 1 || del != 0 {
					t.Fatalf("repeated lines: +%d -%d, want +1 -0\n%s", ins, del, got)
				}
				return
			}
			if got != c.want {
				t.Fatalf("Lines(%q, %q) =\n%s\nwant\n%s", c.a, c.b, got, c.want)
			}
		})
	}
}

func TestSplit(t *testing.T) {
	t.Parallel()
	for in, want := range map[string][]string{
		"":         nil,
		"\n\n":     nil,
		"a":        {"a"},
		"a\n":      {"a"},
		"a\r\n\nb": {"a", "", "b"},
	} {
		if got := Split(in); !slices.Equal(got, want) {
			t.Errorf("Split(%q) = %q, want %q", in, got, want)
		}
	}
}

// lcs is the textbook O(n·m) longest common subsequence length, the
// reference for minimality on small inputs.
func lcs(a, b []string) int {
	prev, cur := make([]int, len(b)+1), make([]int, len(b)+1)
	for i := range a {
		for j := range b {
			if a[i] == b[j] {
				cur[j+1] = prev[j] + 1
			} else {
				cur[j+1] = max(prev[j+1], cur[j])
			}
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// TestLinesMinimalOnRandomInputs compares the edit count against the LCS on
// many small random inputs drawn from a tiny alphabet (lots of repeats).
func TestLinesMinimalOnRandomInputs(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewPCG(1, 2))
	gen := func() []string {
		out := make([]string, r.IntN(14))
		for i := range out {
			out[i] = string(rune('a' + r.IntN(4)))
		}
		return out
	}
	for i := range 3000 {
		a, b := gen(), gen()
		edits := Lines(a, b)
		apply(t, a, b, edits)
		ins, del := Count(edits)
		if want := len(a) + len(b) - 2*lcs(a, b); ins+del != want {
			t.Fatalf("case %d: %d edits, want minimal %d\na=%q\nb=%q\n%s", i, ins+del, want, a, b, script(edits))
		}
	}
}

func numbered(prefix string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%s%d", prefix, i)
	}
	return out
}

// TestLinesLargeInputIsBounded runs two inputs at the post body limit
// (100,000 lines) that share nothing, the worst case for O(ND): the budget
// must stop the search and the result must still be a valid script.
func TestLinesLargeInputIsBounded(t *testing.T) {
	t.Parallel()
	a, b := numbered("a", 100_000), numbered("b", 100_000)
	d := newDiffer(a, b)
	d.diff(0, len(a), 0, len(b))
	// Each bisect step spends at least one unit, so overshoot is at most
	// one snake (bounded by the input length).
	if spent := budget - d.work; spent > budget+len(a)+len(b) {
		t.Errorf("work spent = %d, budget %d", spent, budget)
	}

	edits := number(d.ops, a, b)
	apply(t, a, b, edits)
	if ins, del := Count(edits); ins != len(b) || del != len(a) {
		t.Errorf("disjoint inputs: +%d -%d, want +%d -%d", ins, del, len(b), len(a))
	}
}

// TestLinesLargeInputSmallChange keeps diffs of a long body with a few
// edits exact.
func TestLinesLargeInputSmallChange(t *testing.T) {
	t.Parallel()
	a := numbered("line ", 100_000)
	b := slices.Clone(a)
	b[10] = "changed"
	b = slices.Delete(b, 50_000, 50_002)
	b = slices.Insert(b, 90_000, "new one", "new two")
	edits := Lines(a, b)
	apply(t, a, b, edits)
	if ins, del := Count(edits); ins != 3 || del != 3 {
		t.Errorf("+%d -%d, want +3 -3", ins, del)
	}
}

func TestHunks(t *testing.T) {
	t.Parallel()
	a := numbered("l", 20)
	b := slices.Clone(a)
	b[2], b[5], b[15] = "two", "five", "tail"
	// Edits: l0 l1 -l2 +two l3 l4 -l5 +five l6..l14 -l15 +tail l16..l19 (23).
	edits := Lines(a, b)
	if len(edits) != 23 {
		t.Fatalf("%d edits, want 23\n%s", len(edits), script(edits))
	}

	type shape struct{ skipped, first, last int } // first/last: edit indexes
	check := func(context int, want []shape, wantTrailing int) {
		t.Helper()
		hunks, trailing := Hunks(edits, context)
		var got []shape
		pos := 0
		for _, h := range hunks {
			pos += h.Skipped
			got = append(got, shape{h.Skipped, pos, pos + len(h.Edits) - 1})
			pos += len(h.Edits)
		}
		if !slices.Equal(got, want) || trailing != wantTrailing || pos+trailing != len(edits) {
			t.Errorf("context %d: hunks %v trailing %d, want %v trailing %d", context, got, trailing, want, wantTrailing)
		}
	}
	// Context 1: the two unchanged lines between the first changes are both
	// context, so those changes share a hunk; the single line before it is
	// shown rather than hidden.
	check(1, []shape{{0, 0, 8}, {7, 16, 19}}, 3)
	check(0, []shape{{2, 2, 3}, {2, 6, 7}, {9, 17, 18}}, 4)
	// Context 3: one line would be hidden at the end, so it is shown.
	check(3, []shape{{0, 0, 10}, {3, 14, 22}}, 0)
	// Context 2: 9 lines between the change at 7 and 17, less 2+2 context,
	// hides 5; a gap of exactly one hidden line never happens.
	check(2, []shape{{0, 0, 9}, {5, 15, 20}}, 2)
	// Context 4: 9 - 4 - 4 = 1 line would be hidden, so the hunks join.
	check(4, []shape{{0, 0, 22}}, 0)

	if hunks, trailing := Hunks(Lines(a, a), 3); hunks != nil || trailing != 20 {
		t.Errorf("identical: %d hunks, trailing %d; want none, 20", len(hunks), trailing)
	}
	if hunks, trailing := Hunks(nil, 3); hunks != nil || trailing != 0 {
		t.Errorf("empty: %v, %d", hunks, trailing)
	}
}
