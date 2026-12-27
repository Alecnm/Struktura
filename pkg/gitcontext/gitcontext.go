// Package gitcontext detects local git working-tree changes for repository
// context ranking and hints.
package gitcontext

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
)

// CommandError wraps a failed local git invocation.
type CommandError struct {
	Root   string
	Args   []string
	Stderr string
	Err    error
}

func (e *CommandError) Error() string {
	if stderr := strings.TrimSpace(e.Stderr); stderr != "" {
		return fmt.Sprintf("git %s in %q: %v: %s", strings.Join(e.Args, " "), e.Root, e.Err, stderr)
	}
	return fmt.Sprintf("git %s in %q: %v", strings.Join(e.Args, " "), e.Root, e.Err)
}

func (e *CommandError) Unwrap() error {
	return e.Err
}

// ChangedFiles returns sorted, unique, root-relative slash paths for staged,
// unstaged, and untracked working-tree changes. Deleted files are skipped.
func ChangedFiles(ctx context.Context, root string) ([]string, error) {
	root = strings.TrimSpace(root)
	if root == "" {
		return nil, errors.New("gitcontext: root is required")
	}
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("gitcontext: %w", err)
	}

	statusOut, err := runGit(ctx, root, "status", "--porcelain=v1", "-z", "--untracked-files=all", "--no-renames")
	if err != nil {
		return nil, err
	}
	prefixOut, err := runGit(ctx, root, "rev-parse", "--show-prefix")
	if err != nil {
		return nil, err
	}
	return parsePorcelain(statusOut, strings.TrimSpace(string(prefixOut))), nil
}

func runGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	commandArgs := append([]string{"-C", root}, args...)
	cmd := exec.CommandContext(ctx, "git", commandArgs...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	output, err := cmd.Output()
	if err != nil {
		return nil, &CommandError{
			Root:   root,
			Args:   args,
			Stderr: stderr.String(),
			Err:    err,
		}
	}
	return output, nil
}

func parsePorcelain(output []byte, prefix string) []string {
	seen := make(map[string]struct{})
	entries := bytes.Split(output, []byte{0})
	for _, raw := range entries {
		if len(raw) < 3 || raw[2] != ' ' {
			continue
		}
		x, y := raw[0], raw[1]
		if x == 'D' || y == 'D' {
			continue
		}
		path := string(raw[3:])
		if prefix != "" {
			if !strings.HasPrefix(path, prefix) {
				continue
			}
			path = strings.TrimPrefix(path, prefix)
		}
		path = strings.TrimPrefix(strings.ReplaceAll(path, `\`, "/"), "./")
		if path == "" || path == "." {
			continue
		}
		seen[path] = struct{}{}
	}
	out := make([]string, 0, len(seen))
	for path := range seen {
		out = append(out, path)
	}
	slices.Sort(out)
	return out
}
