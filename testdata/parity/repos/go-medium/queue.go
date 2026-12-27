package main

type Queue struct {
	items []Task
}

func (q *Queue) Push(t Task) {
	q.items = append(q.items, t)
}

func (q *Queue) Len() int {
	return len(q.items)
}
