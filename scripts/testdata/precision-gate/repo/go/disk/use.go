package disk

func Use(store *Store, value string) error {
	return store.Save(value)
}
