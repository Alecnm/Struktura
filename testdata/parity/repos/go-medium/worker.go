package main

type Worker struct {
	ID int
}

func (w Worker) String() string {
	return "worker"
}
