package discovery

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/alecnm/struktura/pkg/containment"
)

var defaultIgnoredDirNames = map[string]struct{}{
	".git":         {},
	"node_modules": {},
	"venv":         {},
	"env":          {},
	"__pycache__":  {},
}

// File represents one discovered source file path and the filesystem metadata
// observed while scanning it.
type File struct {
	AbsolutePath string `json:"absolute_path"`
	RelativePath string `json:"relative_path"`

	// RealPath is the symlink-resolved absolute path observed during
	// discovery. It equals AbsolutePath for regular files.
	RealPath string `json:"-"`

	// Size is the observed target size in bytes.
	Size int64 `json:"-"`

	// ModTime is the observed target modification time.
	ModTime time.Time `json:"-"`
}

// Failure records a non-fatal per-file discovery failure.
type Failure struct {
	Path string
	Err  error
}

// Result contains deterministic discovery output.
type Result struct {
	Root     string    `json:"root"`
	Files    []File    `json:"files"`
	Failures []Failure `json:"-"`
}

// Options configures repository discovery.
type Options struct {
	// IgnoreDirs adds ignored directory names or root-relative directory
	// prefixes. Names match path segments anywhere below the root; entries
	// containing "/" match a root-relative directory and its descendants.
	IgnoreDirs []string
}

type ignoreMatcher struct {
	names    map[string]struct{}
	prefixes []string
}

func newIgnoreMatcher(extra []string) ignoreMatcher {
	names := make(map[string]struct{}, len(defaultIgnoredDirNames)+len(extra))
	for name := range defaultIgnoredDirNames {
		names[name] = struct{}{}
	}
	prefixes := make([]string, 0)
	for _, raw := range extra {
		value := strings.Trim(strings.TrimSpace(filepath.ToSlash(raw)), "/")
		if value == "" || value == "." {
			continue
		}
		if strings.Contains(value, "/") {
			prefixes = append(prefixes, value)
			continue
		}
		names[value] = struct{}{}
	}
	return ignoreMatcher{names: names, prefixes: prefixes}
}

func (m ignoreMatcher) shouldIgnore(relativePath string, isDir bool) bool {
	clean := strings.TrimSpace(filepath.ToSlash(relativePath))
	if clean == "" || clean == "." {
		return false
	}
	for _, prefix := range m.prefixes {
		if clean == prefix || strings.HasPrefix(clean, prefix+"/") {
			return true
		}
	}

	segments := strings.Split(clean, "/")
	for i, segment := range segments {
		if segment == "" {
			continue
		}
		if strings.HasPrefix(segment, ".") {
			return true
		}
		if _, ignored := m.names[segment]; ignored {
			if isDir || i < len(segments)-1 {
				return true
			}
		}
	}
	return false
}

// Discover recursively scans root, applies default ignore rules, and returns
// deterministic path output.
func Discover(root string) (Result, error) {
	return DiscoverWithOptions(root, Options{})
}

// DiscoverWithOptions recursively scans root with caller-supplied ignore rules.
func DiscoverWithOptions(root string, opts Options) (Result, error) {
	if strings.TrimSpace(root) == "" {
		return Result{}, errors.New("root path is required")
	}

	absRoot, err := filepath.Abs(root)
	if err != nil {
		return Result{}, fmt.Errorf("resolve absolute root %q: %w", root, err)
	}

	info, err := os.Stat(absRoot)
	if err != nil {
		return Result{}, fmt.Errorf("stat root %q: %w", absRoot, err)
	}
	if !info.IsDir() {
		return Result{}, fmt.Errorf("root %q is not a directory", absRoot)
	}

	canonicalRoot, err := containment.CanonicalRoot(absRoot)
	if err != nil {
		return Result{}, fmt.Errorf("canonicalize root %q: %w", absRoot, err)
	}

	files := make([]File, 0, 64)
	failures := make([]Failure, 0)
	if err := walkDirectory(absRoot, canonicalRoot, "", newIgnoreMatcher(opts.IgnoreDirs), &files, &failures); err != nil {
		return Result{}, fmt.Errorf("walk root %q: %w", absRoot, err)
	}

	slices.SortFunc(files, func(a, b File) int {
		return strings.Compare(a.RelativePath, b.RelativePath)
	})

	return Result{Root: absRoot, Files: files, Failures: failures}, nil
}

func walkDirectory(dirPath, canonicalRoot, relDir string, ignore ignoreMatcher, files *[]File, failures *[]Failure) error {
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return err
	}

	for _, entry := range entries {
		name := entry.Name()
		rel := name
		if relDir != "" {
			rel = relDir + "/" + name
		}
		isDir := entry.IsDir()
		if ignore.shouldIgnore(rel, isDir) {
			continue
		}

		absPath := joinChildPath(dirPath, name)
		if isDir {
			if err := walkDirectory(absPath, canonicalRoot, rel, ignore, files, failures); err != nil {
				return err
			}
			continue
		}

		lstat, err := os.Lstat(absPath)
		if err != nil {
			*failures = append(*failures, Failure{Path: rel, Err: fmt.Errorf("lstat %q: %w", absPath, err)})
			continue
		}

		file := File{
			AbsolutePath: absPath,
			RelativePath: rel,
			RealPath:     absPath,
			Size:         lstat.Size(),
			ModTime:      lstat.ModTime(),
		}
		if lstat.Mode()&os.ModeSymlink != 0 {
			realPath, err := containment.ResolveWithin(canonicalRoot, absPath)
			if err != nil {
				*failures = append(*failures, Failure{Path: rel, Err: err})
				continue
			}
			resolvedInfo, err := os.Stat(realPath)
			if err != nil {
				*failures = append(*failures, Failure{Path: rel, Err: fmt.Errorf("stat resolved symlink %q: %w", rel, err)})
				continue
			}
			if resolvedInfo.IsDir() {
				continue
			}
			file.RealPath = realPath
			file.Size = resolvedInfo.Size()
			file.ModTime = resolvedInfo.ModTime()
		}

		*files = append(*files, file)
	}
	return nil
}

func joinChildPath(dir, name string) string {
	separator := string(os.PathSeparator)
	if strings.HasSuffix(dir, separator) {
		return dir + name
	}
	return dir + separator + name
}
