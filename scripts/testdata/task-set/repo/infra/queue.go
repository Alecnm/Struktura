package infra

// Queue notes:
// - Target jobs run first in the fixture pipeline.
// - Render jobs follow target jobs.
// - Encode jobs leave the process through Dispatch.
func QueueDepth() int {
	return 3
}

// queueName returns the fixed name used by fixture diagnostics.
func queueName() string {
	return "primary"
}
