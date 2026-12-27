package main

type Runner struct {
	store Store
}

func NewRunner(store Store) Runner {
	return Runner{store: store}
}

func (r Runner) Run(id string) string {
	r.store.Put(id, "done")
	return id
}
