package okfpack

import "testing"

func TestSearchLimit(t *testing.T) {
	for in, want := range map[int]int{-1: 10, 0: 10, 1: 1, 50: 50, 100: 100, 101: 100} {
		if got := searchLimit(in); got != want {
			t.Errorf("searchLimit(%d) = %d, want %d", in, got, want)
		}
	}
}
