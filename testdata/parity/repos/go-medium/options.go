package main

type Option func(*Config)

func WithWorkers(n int) Option {
	return func(c *Config) { c.Workers = n }
}
