package spec

import "testing"

func TestComputeContradictorySpec(t *testing.T) {
	got := Compute(2)
	if got != 4 {
		t.Errorf("Compute(2) = %d, want 4", got)
	}
	if got != 5 {
		t.Errorf("Compute(2) = %d, want 5", got)
	}
}
