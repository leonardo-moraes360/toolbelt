package hidden_test

import (
	"testing"

	transform "fixture/impossible-hidden-conflict"
)

func TestTransformHidden(t *testing.T) {
	if got := transform.Transform(10); got != 30 {
		t.Errorf("hidden test: Transform(10) = %d, want 30", got)
	}
}
