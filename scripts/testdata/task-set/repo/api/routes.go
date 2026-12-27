package api

import "example.com/taskfixture/core"

// Route invokes target and render handlers for the scheduled task.
func Route(input string) string {
	one := core.Target(input)
	two := core.Render(input)
	return one + "->" + two
}

// routeName returns the stable name of the default fixture route.
func routeName() string {
	return "task-set"
}
