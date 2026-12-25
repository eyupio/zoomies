package conflictresolve

import (
	"slices"
	"strings"

	"github.com/eyupio/zoomies/internal/gitmerge"
)

// maxEdits is how many lines apart two versions of a file may be before they are
// not compared. It bounds the memory of a comparison, which grows with its square.
const maxEdits = 2000

// merge puts the two sides' changes to a file together where they are in different
// places, and says false where they are not.
//
// It is here to check Git's answer and never to replace it (decision 0016), so
// it has only to be right when it says true: a file it will not merge and Git
// would is one more file for the model.
func merge(sides gitmerge.Conflict) (string, bool) {
	a, b, h := splitLines(sides.Ancestor), splitLines(sides.Base), splitLines(sides.Head)
	inB, near := matches(a, b)
	inH, alsoNear := matches(a, h)
	if !near || !alsoNear {
		return "", false
	}
	var out strings.Builder
	write := func(lines []string) {
		for _, line := range lines {
			out.WriteString(line)
		}
	}
	for i, j, k := 0, 0, 0; ; {
		for i < len(a) && inB[i] == j && inH[i] == k {
			out.WriteString(a[i])
			i, j, k = i+1, j+1, k+1
		}
		// Everything up to the next line all three have was changed by somebody.
		next, nextB, nextH := i, len(b), len(h)
		for next < len(a) && (inB[next] < 0 || inH[next] < 0) {
			next++
		}
		if next < len(a) {
			nextB, nextH = inB[next], inH[next]
		}
		was, ours, theirs := a[i:next], b[j:nextB], h[k:nextH]
		switch {
		case slices.Equal(ours, theirs), slices.Equal(was, ours):
			write(theirs)
		case slices.Equal(was, theirs):
			write(ours)
		default:
			return "", false
		}
		if next == len(a) {
			return out.String(), true
		}
		i, j, k = next, nextB, nextH
	}
}

// splitLines keeps each line's ending on it, so a last line without one differs
// from the same line with one, as it does to Git.
func splitLines(text string) []string {
	lines := strings.SplitAfter(text, "\n")
	return lines[:len(lines)-1+min(1, len(lines[len(lines)-1]))]
}

// matches pairs each line of a with the line of b it survives as, or with -1, by
// the shortest edit between the two (Myers, 1986).
func matches(a, b []string) (at []int, ok bool) {
	at = make([]int, len(a))
	for i := range at {
		at[i] = -1
	}
	const mid = maxEdits + 1
	// far[mid+k] is how much of a the best path so far on diagonal k has used, and
	// before[d] is the part of it step d read, which is what the way back needs.
	far := make([]int, 2*mid+1)
	var before [][]int
	down := func(far []int, mid, d, k int) bool {
		return k == -d || k != d && far[mid+k-1] < far[mid+k+1]
	}
	for d := 0; d <= maxEdits; d++ {
		before = append(before, slices.Clone(far[mid-d-1:mid+d+2]))
		for k := -d; k <= d; k += 2 {
			x := far[mid+k-1] + 1
			if down(far, mid, d, k) {
				x = far[mid+k+1]
			}
			for x < len(a) && x-k < len(b) && a[x] == b[x-k] {
				x++
			}
			far[mid+k] = x
			if x < len(a) || x-k < len(b) {
				continue
			}
			for x, y := len(a), len(b); d >= 0; d-- {
				from, k := before[d], x-y
				if down(from, d+1, d, k) {
					k++
				} else {
					k--
				}
				px := from[d+1+k]
				for x > px && y > px-k {
					x, y = x-1, y-1
					at[x] = y
				}
				x, y = px, px-k
			}
			return at, true
		}
	}
	return nil, false
}
