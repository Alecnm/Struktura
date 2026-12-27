package memory

func UseCache(cache *Cache, value string) error {
	return cache.Save(value)
}
