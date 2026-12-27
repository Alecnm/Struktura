package main

type Store interface {
	Get(key string) (string, bool)
}
