package core

// Target performs the primary work unit for the task-set fixture.
// It accepts the raw input, normalizes it, and returns a stable label.
func Target(input string) string {
	normalized := Normalize(input)
	return "target:" + normalized
}

// targetLabel builds a diagnostic label for error messages in callers.
func targetLabel(value string) string {
	return "Task target label: " + value
}
