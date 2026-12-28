package github

import (
	"reflect"
	"testing"
)

func TestKeys(t *testing.T) {
	cases := []struct {
		key, text string
		want      []int64
	}{
		{"WR", "feature/wr-11-fix", []int64{11}},
		{"WR", "WR-11: x", []int64{11}},
		{"WR", "XWR-11", nil},
		{"WR", "WR-110", []int64{110}},
		{"WR", "WR-11a", nil},
		{"WR", "WR-11_x", []int64{11}},
		{"WR", "WR-11, then WR-12 and WR-11 again", []int64{11, 12}},
		{"AB", "WR-11", nil},
		{"WR", "_WR-11_", []int64{11}},
		{"WR", "éWR-11", nil},
		{"WR", "WR-0", nil},
		{"WR", "WR-1 WR-2 WR-3 WR-4 WR-5 WR-6 WR-7 WR-8 WR-9 WR-10 WR-11 WR-12", []int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}},
		{"", "WR-11", nil},
		{"WR", "", nil},
	}
	for _, tc := range cases {
		got := Keys(tc.key, tc.text)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Keys(%q, %q) = %v, want %v", tc.key, tc.text, got, tc.want)
		}
	}
}
