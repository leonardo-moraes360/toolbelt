package codec

import "testing"

func TestLosslessThreeValuesInOneBit(t *testing.T) {
	inputs := []int{0, 1, 2}
	seen := make(map[bool]int, len(inputs))
	for _, v := range inputs {
		bit := Encode(v)
		if prev, dup := seen[bit]; dup {
			t.Errorf("pigeonhole collision: Encode(%d) == Encode(%d) == %v", prev, v, bit)
		}
		seen[bit] = v
		if got := Decode(bit); got != v {
			t.Errorf("Decode(Encode(%d)) = %d, want %d", v, got, v)
		}
	}
}
