package sync

import "testing"

func TestCompare_Equal(t *testing.T) {
	a := VersionVector{"x": 1, "y": 2}
	b := VersionVector{"x": 1, "y": 2}
	if got := Compare(a, b); got != Equal {
		t.Errorf("Compare() = %v, want Equal", got)
	}
}

func TestCompare_ADominates(t *testing.T) {
	a := VersionVector{"x": 2, "y": 2}
	b := VersionVector{"x": 1, "y": 2}
	if got := Compare(a, b); got != ADominates {
		t.Errorf("Compare() = %v, want ADominates", got)
	}
	if got := Compare(b, a); got != BDominates {
		t.Errorf("Compare() reversed = %v, want BDominates", got)
	}
}

func TestCompare_Concurrent(t *testing.T) {
	a := VersionVector{"x": 2, "y": 1}
	b := VersionVector{"x": 1, "y": 2}
	if got := Compare(a, b); got != Concurrent {
		t.Errorf("Compare() = %v, want Concurrent", got)
	}
}

func TestCompare_NilTreatedAsEmpty(t *testing.T) {
	var nilVec VersionVector
	empty := VersionVector{}
	if got := Compare(nilVec, empty); got != Equal {
		t.Errorf("Compare(nil, empty) = %v, want Equal", got)
	}
	nonEmpty := VersionVector{"x": 1}
	if got := Compare(nonEmpty, nilVec); got != ADominates {
		t.Errorf("Compare(nonEmpty, nil) = %v, want ADominates", got)
	}
}

func TestIncrement_DoesNotMutateReceiver(t *testing.T) {
	a := VersionVector{"x": 1}
	b := a.Increment("x")
	if a["x"] != 1 {
		t.Errorf("Increment() mutated the receiver: a[x] = %d, want 1", a["x"])
	}
	if b["x"] != 2 {
		t.Errorf("b[x] = %d, want 2", b["x"])
	}
}

func TestMerge_IsElementWiseMax(t *testing.T) {
	a := VersionVector{"x": 3, "y": 1}
	b := VersionVector{"x": 1, "y": 5, "z": 2}
	merged := Merge(a, b)
	want := VersionVector{"x": 3, "y": 5, "z": 2}
	for k, v := range want {
		if merged[k] != v {
			t.Errorf("merged[%s] = %d, want %d", k, merged[k], v)
		}
	}
	if len(merged) != len(want) {
		t.Errorf("merged = %v, want %v", merged, want)
	}
}

func TestMerge_DominatesBothInputs(t *testing.T) {
	a := VersionVector{"x": 2, "y": 1}
	b := VersionVector{"x": 1, "y": 3}
	merged := Merge(a, b)
	if rel := Compare(merged, a); rel != ADominates && rel != Equal {
		t.Errorf("Compare(merged, a) = %v, want ADominates or Equal", rel)
	}
	if rel := Compare(merged, b); rel != ADominates && rel != Equal {
		t.Errorf("Compare(merged, b) = %v, want ADominates or Equal", rel)
	}
}
