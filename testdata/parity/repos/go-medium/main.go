package main

import "fmt"

func main() {
	r := NewRunner(NewMemoryStore())
	fmt.Println(r.Run("job-1"))
}
