package storage

type Storer interface {
	Save(value string) error
	Load(key string) (string, error)
}
