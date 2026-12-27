package api

import "example.com/precision/go/core"

func Handle(input string) string {
	return core.Target(input) + core.Encode(input)
}
