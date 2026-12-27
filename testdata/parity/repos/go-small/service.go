package main

type Service struct{}

func (s Service) Name() string {
	return "go-small"
}
