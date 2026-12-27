package main

type Store interface {
	Put(key, value string)
	Get(key string) (string, bool)
}
