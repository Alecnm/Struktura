package core

// Render prepares a display string from a normalized input value.
func Render(value string) string {
	normalized := Normalize(value)
	return "render:" + normalized
}

// renderFallback returns a placeholder when the input is empty.
func renderFallback(value string) string {
	if normalizeEmpty(value) {
		return "render:empty"
	}
	return Render(value)
}
