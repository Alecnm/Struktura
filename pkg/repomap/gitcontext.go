package repomap

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/alecnm/struktura/pkg/gitcontext"
)

func resolveChangedFiles(ctx context.Context, root string, gitChanged bool, explicit []string) ([]string, error) {
	seen := make(map[string]struct{}, len(explicit))
	add := func(raw string) {
		value := strings.TrimSpace(raw)
		if value == "" {
			return
		}
		value = strings.ReplaceAll(value, `\`, "/")
		if filepath.IsAbs(value) {
			return
		}
		value = filepath.ToSlash(filepath.Clean(value))
		value = strings.TrimPrefix(value, "./")
		if value == "" || value == "." || value == ".." || strings.HasPrefix(value, "../") {
			return
		}
		seen[value] = struct{}{}
	}
	for _, raw := range explicit {
		add(raw)
	}
	if gitChanged {
		files, err := gitcontext.ChangedFiles(ctx, root)
		if err != nil {
			return nil, fmt.Errorf("detect git changed files: %w", err)
		}
		for _, file := range files {
			add(file)
		}
	}
	if len(seen) == 0 {
		return nil, nil
	}
	out := make([]string, 0, len(seen))
	for file := range seen {
		out = append(out, file)
	}
	slices.Sort(out)
	return out, nil
}
