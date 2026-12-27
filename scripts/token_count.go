//go:build ignore

// Command token_count counts cl100k_base tokens from stdin using the same
// sampling tokenizer configuration as the repomapper pipeline.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/alecnm/struktura/pkg/token"
)

func main() {
	raw, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintf(os.Stderr, "token_count: read stdin: %v\n", err)
		os.Exit(1)
	}

	tok := token.NewSamplingTokenizer(token.TikTokenizer{}, 4096)
	count, err := tok.CountTokens(string(raw))
	if err != nil {
		fmt.Fprintf(os.Stderr, "token_count: count tokens: %v\n", err)
		os.Exit(1)
	}
	fmt.Println(count)
}
