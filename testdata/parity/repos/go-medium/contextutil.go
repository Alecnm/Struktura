package main

import "context"

func WithValue(ctx context.Context, key, value string) context.Context {
	return context.WithValue(ctx, key, value)
}
