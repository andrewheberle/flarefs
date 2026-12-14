package work

import (
	"math/rand/v2"
	"slices"
	"testing"
)

func TestSpansAdd(t *testing.T) {
	tests := []struct {
		name       string
		s          spans
		start, end int64
		want       spans
	}{
		{"to none", nil, 5, 10, spans{{5, 10}}},
		{"empty", spans{{5, 10}}, 7, 7, spans{{5, 10}}},
		{"before", spans{{5, 10}}, 0, 2, spans{{0, 2}, {5, 10}}},
		{"after", spans{{5, 10}}, 12, 20, spans{{5, 10}, {12, 20}}},
		{"between", spans{{0, 2}, {10, 12}}, 5, 6, spans{{0, 2}, {5, 6}, {10, 12}}},
		{"touching the end", spans{{5, 10}}, 10, 20, spans{{5, 20}}},
		{"touching the start", spans{{5, 10}}, 0, 5, spans{{0, 10}}},
		{"inside", spans{{5, 10}}, 6, 8, spans{{5, 10}}},
		{"over several", spans{{0, 2}, {5, 6}, {10, 12}, {20, 30}}, 1, 11, spans{{0, 12}, {20, 30}}},
		{"over all", spans{{5, 6}, {10, 12}}, 0, 100, spans{{0, 100}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := slices.Clone(tt.s).add(tt.start, tt.end); !slices.Equal(got, tt.want) {
				t.Errorf("add(%d, %d) = %v, want %v", tt.start, tt.end, got, tt.want)
			}
		})
	}
}

func TestSpansOverlaps(t *testing.T) {
	s := spans{{5, 10}, {20, 30}}
	tests := []struct {
		name       string
		start, end int64
		want       bool
	}{
		{"touching the first's start", 0, 5, false},
		{"into the first", 0, 6, true},
		{"from the first to the second", 9, 20, true},
		{"between, touching both", 10, 20, false},
		{"inside the second", 25, 26, true},
		{"after", 30, 40, false},
		{"empty, inside the first", 7, 7, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := s.overlaps(tt.start, tt.end); got != tt.want {
				t.Errorf("overlaps(%d, %d) = %v, want %v", tt.start, tt.end, got, tt.want)
			}
		})
	}
}

// TestSpansWithout checks without against subtracting byte by byte.
func TestSpansWithout(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	random := func() spans {
		var s spans
		for range r.IntN(8) {
			start := r.Int64N(100)
			s = s.add(start, start+1+r.Int64N(20))
		}
		return s
	}
	for range 1000 {
		a, b := random(), random()
		var want spans
		for i := int64(0); i < 130; i++ {
			if a.overlaps(i, i+1) && !b.overlaps(i, i+1) {
				want = want.add(i, i+1)
			}
		}
		if got := a.without(b); !slices.Equal(got, want) {
			t.Fatalf("%v without %v = %v, want %v", a, b, got, want)
		}
	}
}

func TestSpansCut(t *testing.T) {
	s := spans{{5, 10}, {20, 30}}
	tests := []struct {
		name string
		size int64
		want spans
	}{
		{"past both", 40, spans{{5, 10}, {20, 30}}},
		{"inside the second", 25, spans{{5, 10}, {20, 25}}},
		{"at the second's start", 20, spans{{5, 10}}},
		{"at the first's start", 5, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := s.cut(tt.size); !slices.Equal(got, tt.want) {
				t.Errorf("cut(%d) = %v, want %v", tt.size, got, tt.want)
			}
		})
	}
	if s.end() != 30 || s.total() != 15 || (spans{}).end() != 0 {
		t.Errorf("end %d, total %d", s.end(), s.total())
	}
}
