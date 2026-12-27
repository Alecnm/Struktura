package api

import "example.com/precision/go/storage"

func Persist(store storage.Storer, value string) error {
	return store.Save(value)
}
