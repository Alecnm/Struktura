package api

import "example.com/taskfixture/core"

// Handler routes incoming requests through the core pipeline.
func Handler(input string) string {
	first := core.Target(input)
	second := core.Render(input)
	third := core.Encode(input)
	return first + "|" + second + "|" + third
}

// handlerStatus returns a short status label for completed requests.
func handlerStatus(input string) string {
	if input == "" {
		return "empty"
	}
	return "ok"
}
