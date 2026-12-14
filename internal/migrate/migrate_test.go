package migrate

import (
	"slices"
	"testing"
)

func TestParsePolygonIDsJSON(t *testing.T) {
	tests := []struct {
		raw         string
		want        []int64
		wantInvalid int64
	}{
		{`[1, 7, 12]`, []int64{1, 7, 12}, 0},
		{`["2", 5, 0, -1, "abc", null]`, []int64{2, 5}, 4},
		{`[]`, []int64{}, 0},
		{`null`, nil, 0},
		{``, nil, 0},
	}

	for _, tc := range tests {
		got, invalidCnt, err := ParsePolygonIDsJSON([]byte(tc.raw))
		if err != nil {
			t.Errorf("ParsePolygonIDsJSON(%q) unexpected error: %v", tc.raw, err)
			continue
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("ParsePolygonIDsJSON(%q) ids = %v, want %v", tc.raw, got, tc.want)
		}
		if invalidCnt != tc.wantInvalid {
			t.Errorf("ParsePolygonIDsJSON(%q) invalidCount = %d, want %d", tc.raw, invalidCnt, tc.wantInvalid)
		}
	}

	if _, _, err := ParsePolygonIDsJSON([]byte(`{invalid`)); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

func TestBuildOrgRootMapping(t *testing.T) {
	p1 := int64(1)
	p2 := int64(2)
	pDeleted := int64(99)
	pCycleA := int64(50)
	pCycleB := int64(51)

	parentByID := map[int64]*int64{
		1:  nil,       // активный корень
		2:  &p1,       // отдел под корнем 1
		3:  &p2,       // подотдел под отделом 2
		99: nil,       // удалённый корень (нет в rootDskToLocal)
		98: &pDeleted, // отдел под удалённым корнем
		50: &pCycleB,  // цикл 50 <-> 51
		51: &pCycleA,
	}
	rootDskToLocal := map[int64]int64{
		1: 10,
	}

	got := BuildOrgRootMapping(parentByID, rootDskToLocal)
	for _, id := range []int64{1, 2, 3} {
		if got[id] != 10 {
			t.Errorf("node %d mapped to %d, want 10", id, got[id])
		}
	}
	for _, id := range []int64{99, 98, 50, 51} {
		if _, ok := got[id]; ok {
			t.Errorf("node %d should not be mapped, got %d", id, got[id])
		}
	}
}
