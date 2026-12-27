package disk

type Store struct{}

func (s *Store) Save(value string) error {
	return nil
}

func (s *Store) Load(key string) (string, error) {
	return key, nil
}
