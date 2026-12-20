package main

import (
	"reflect"
	"testing"
)

// Expected values produced by CPython's random.Random with the same seeds
// (python3 -c "import random; ..."), verifying Go reproduces CPython MT19937.
func TestPyRandomMatchesCPython(t *testing.T) {
	r := NewPyRandom(12345)
	if got := r.Random(); got != 0.41661987254534116 {
		t.Fatalf("random[0] = %v", got)
	}
	if got := r.Random(); got != 0.010169169457068361 {
		t.Fatalf("random[1] = %v", got)
	}

	r = NewPyRandom(1000 + 312)
	idx := r.SampleIndices(200, 50)
	wantPrefix := []int{142, 129, 192, 138, 70, 58, 130, 189, 166, 161}
	if !reflect.DeepEqual(idx[:10], wantPrefix) {
		t.Fatalf("sample prefix = %v, want %v", idx[:10], wantPrefix)
	}

	r = NewPyRandom(42)
	a := []any{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}
	r.ShuffleObj(a)
	want := []any{7, 3, 2, 8, 5, 6, 9, 4, 0, 1}
	if !reflect.DeepEqual(a, want) {
		t.Fatalf("shuffle = %v, want %v", a, want)
	}

	r = NewPyRandom(7)
	if r.ChoiceIndex(3) != 1 || r.ChoiceIndex(2) != 0 || r.ChoiceIndex(5) != 3 {
		t.Fatal("choice sequence mismatch")
	}

	r = NewPyRandom(999999999999)
	if got := r.Random(); got != 0.12952347968554034 {
		t.Fatalf("big-seed random = %v", got)
	}
}
