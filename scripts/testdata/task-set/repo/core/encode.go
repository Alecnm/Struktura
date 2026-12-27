package core

// Encode converts a normalized input value into a wire-friendly string.
func Encode(value string) string {
	normalized := Normalize(value)
	return "encode:" + normalized
}

// encodeLength reports the encoded payload size for diagnostics.
func encodeLength(value string) int {
	return len(Encode(value))
}
