package worker

import "testing"

func TestShortRentCents(t *testing.T) {
	for _, tc := range []struct {
		name   string
		prices []int
		want   int
	}{
		{"no samples", nil, 0},
		{"one quote", []int{12}, 11},
		{"ignore two isolated highs", []int{50, 19, 12, 11, 10, 10, 10, 9, 9, 7}, 8},
		{"only three quotes", []int{50, 19, 12}, 11},
		{"no drop after two highs", []int{50, 19, 12, 11, 10}, 9},
		{"one cent floor", []int{2, 1}, 1},
		{"smooth unsorted", []int{14, 13, 14, 12, 12, 11, 13, 12, 12, 13}, 10},
		{"lowest ten including duplicates", []int{99, 50, 30, 14, 12, 12, 11, 13, 12, 12, 13}, 10},
		{"isolated low", []int{9, 12, 12, 12, 12, 13, 13, 14, 14, 14}, 11},
		{"first drop from high end", []int{21, 20, 19, 15, 14, 8}, 18},
		{"one cent step at low prices", []int{7, 6, 5, 4}, 3},
		{"exactly fifteen percent", []int{22, 21, 20, 17}, 19},
		{"below fifteen percent", []int{23, 22, 21, 18}, 17},
		{"two cent step", []int{12, 12, 12, 10}, 11},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := shortRentCents(tc.prices); got != tc.want {
				t.Fatalf("got %d cents, want %d", got, tc.want)
			}
		})
	}
}
