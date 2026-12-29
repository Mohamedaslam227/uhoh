package app

import (
	"slices"
	"testing"
)

func TestNearby(t *testing.T) {
	for _, tt := range []struct {
		name    string
		matches []int
		want    []span
	}{
		{"no matches", nil, nil},
		{"one match", []int{50}, []span{{40, 61}}},
		{"far apart", []int{50, 80}, []span{{40, 61}, {70, 91}}},
		{"overlapping", []int{50, 55}, []span{{40, 66}}},
		{"touching", []int{50, 71}, []span{{40, 82}}},
		{"one line between them", []int{50, 72}, []span{{40, 61}, {62, 83}}},
		{"three become one", []int{50, 60, 70}, []span{{40, 81}}},
		{"at the start", []int{3}, []span{{0, 14}}},
		{"at the end", []int{98}, []span{{88, 100}}},
	} {
		if got := nearby(tt.matches, 10, 0, 100); !slices.Equal(got, tt.want) {
			t.Errorf("%s: got %v, want %v", tt.name, got, tt.want)
		}
	}
}
