package infra

// metricLabels lists counters exposed by the fixture package.
func metricLabels() []string {
	return []string{"queued", "sent", "retried"}
}

// metricCount returns the fixture counter value for a label.
func metricCount(label string) int {
	switch label {
	case "queued":
		return QueueDepth()
	case "sent":
		return 1
	default:
		return dispatchRetries()
	}
}
