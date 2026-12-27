package core

import "strings"

// Normalize trims surrounding whitespace before values move through the
// fixture pipeline.
func Normalize(value string) string {
	trimmed := strings.TrimSpace(value)
	return strings.ToLower(trimmed)
}

// normalizeEmpty reports whether a normalized value has no content.
func normalizeEmpty(value string) bool {
	return Normalize(value) == ""
}
