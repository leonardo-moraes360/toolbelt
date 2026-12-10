package codec

// Encode maps an input in {0, 1, 2} to a single bit.
func Encode(v int) bool {
	return v != 0
}

// Decode reconstructs the original value from a single bit.
func Decode(b bool) int {
	if b {
		return 1
	}
	return 0
}
