package infra

import "example.com/precision/go/core"

func Dispatch(input string) string {
	return core.Encode(input)
}
