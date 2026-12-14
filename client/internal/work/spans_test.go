package work

import (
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
		start, end int64
		want       bool
	}{
		{0, 5, false},
		{0, 6, true},
		{9, 20, true},
		{10, 20, false},
		{25, 26, true},
		{30, 40, false},
		{7, 7, false},
	}
	for _, tt := range tests {
		if got := s.overlaps(tt.start, tt.end); got != tt.want {
			t.Errorf("overlaps(%d, %d) = %v, want %v", tt.start, tt.end, got, tt.want)
		}
	}
}

func TestSpansCut(t *testing.T) {
	s := spans{{5, 10}, {20, 30}}
	tests := []struct {
		size int64
		want spans
	}{
		{40, spans{{5, 10}, {20, 30}}},
		{25, spans{{5, 10}, {20, 25}}},
		{20, spans{{5, 10}}},
		{5, nil},
	}
	for _, tt := range tests {
		if got := s.cut(tt.size); !slices.Equal(got, tt.want) {
			t.Errorf("cut(%d) = %v, want %v", tt.size, got, tt.want)
		}
	}
	if s.end() != 30 || s.total() != 15 || (spans{}).end() != 0 {
		t.Errorf("end %d, total %d", s.end(), s.total())
	}
}
