package main

type NoopLogger struct{}

func (NoopLogger) Info(string) {}
