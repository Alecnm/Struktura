package infra

import "example.com/taskfixture/core"

// Dispatch encodes and sends one outbound message.
func Dispatch(input string) string {
	payload := core.Encode(input)
	return Send(payload)
}

// Send records a payload for delivery in the fixture.
func Send(payload string) string {
	return "sent:" + payload
}

// dispatchRetries returns the configured retry count for outbound messages.
func dispatchRetries() int {
	return 2
}
