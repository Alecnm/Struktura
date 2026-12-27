package api

import "example.com/precision/go/core"

func Route(input string) string {
	return core.Target(input)
}
