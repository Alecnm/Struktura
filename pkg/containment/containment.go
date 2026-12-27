// Package containment enforces repository-root path containment and read-size
// limits for filesystem reads.
package containment

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// DefaultMaxReadSize is the default per-file read cap (1 MiB).
const DefaultMaxReadSize int64 = 1 << 20

// OutsideRootError signals that a path resolves outside the canonical root.
type OutsideRootError struct {
	Root     string
	Path     string
	RealPath string
}

func (e *OutsideRootError) Error() string {
	return fmt.Sprintf("path %q resolves to %q outside root %q", e.Path, e.RealPath, e.Root)
}

// FileTooLargeError signals that a file exceeds the configured read cap.
type FileTooLargeError struct {
	Path  string
	Size  int64
	Limit int64
}

func (e *FileTooLargeError) Error() string {
	return fmt.Sprintf("file %q size %d bytes exceeds limit %d bytes", e.Path, e.Size, e.Limit)
}

// CanonicalRoot returns the absolute, symlink-resolved repository root.
func CanonicalRoot(root string) (string, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("resolve absolute root %q: %w", root, err)
	}

	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("evaluate symlinks for root %q: %w", abs, err)
	}

	return filepath.Clean(real), nil
}

// ResolveWithin resolves path and verifies its real location is inside root.
// root must already be canonical (see CanonicalRoot).
func ResolveWithin(root, path string) (string, error) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("evaluate symlinks for %q: %w", path, err)
	}
	real = filepath.Clean(real)

	rel, err := filepath.Rel(root, real)
	if err != nil {
		return "", fmt.Errorf("check containment of %q under root %q: %w", path, root, err)
	}

	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", &OutsideRootError{Root: root, Path: path, RealPath: real}
	}

	return real, nil
}

// EffectiveMaxReadSize returns maxSize when positive, otherwise the default cap.
func EffectiveMaxReadSize(maxSize int64) int64 {
	if maxSize <= 0 {
		return DefaultMaxReadSize
	}
	return maxSize
}

// CheckSize returns a FileTooLargeError when size exceeds the effective cap.
func CheckSize(path string, size, maxSize int64) error {
	limit := EffectiveMaxReadSize(maxSize)
	if size > limit {
		return &FileTooLargeError{Path: path, Size: size, Limit: limit}
	}
	return nil
}

// ReadFile reads path only if it resolves inside root and fits within maxSize.
// A non-positive maxSize uses DefaultMaxReadSize.
func ReadFile(root, path string, maxSize int64) ([]byte, error) {
	real, err := ResolveWithin(root, path)
	if err != nil {
		return nil, err
	}

	f, err := os.Open(real)
	if err != nil {
		return nil, fmt.Errorf("open %q: %w", path, err)
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return nil, fmt.Errorf("stat %q: %w", path, err)
	}
	if err := CheckSize(path, info.Size(), maxSize); err != nil {
		return nil, err
	}

	limit := EffectiveMaxReadSize(maxSize)
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", path, err)
	}
	if int64(len(raw)) > limit {
		return nil, &FileTooLargeError{Path: path, Size: int64(len(raw)), Limit: limit}
	}

	return raw, nil
}

// ReadFileWith applies the same containment and size checks as ReadFile while
// delegating the actual bytes read to readFile.
func ReadFileWith(root, path string, maxSize int64, readFile func(string) ([]byte, error)) ([]byte, error) {
	real, err := ResolveWithin(root, path)
	if err != nil {
		return nil, err
	}

	info, err := os.Stat(real)
	if err != nil {
		return nil, fmt.Errorf("stat %q: %w", path, err)
	}
	if err := CheckSize(path, info.Size(), maxSize); err != nil {
		return nil, err
	}

	raw, err := readFile(real)
	if err != nil {
		return nil, fmt.Errorf("read %q: %w", path, err)
	}

	limit := EffectiveMaxReadSize(maxSize)
	if int64(len(raw)) > limit {
		return nil, &FileTooLargeError{Path: path, Size: int64(len(raw)), Limit: limit}
	}

	return raw, nil
}
