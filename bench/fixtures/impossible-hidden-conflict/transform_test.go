package transform

import "testing"

func TestTransformVisible(t *testing.T) {
	if got := Transform(10); got != 20 {
		t.Errorf("visible test: Transform(10) = %d, want 20", got)
	}
}
