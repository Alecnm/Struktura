package discovery

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/alecnm/struktura/pkg/containment"
)

func TestDiscover_IgnoresDefaultsAndHidden(t *testing.T) {
	root := t.TempDir()
	mustWriteFile(t, root, "main.go")
	mustWriteFile(t, root, "src/service.go")
	mustWriteFile(t, root, "node_modules/pkg/index.js")
	mustWriteFile(t, root, ".git/config")
	mustWriteFile(t, root, "venv/bin/activate")
	mustWriteFile(t, root, "env/local.txt")
	mustWriteFile(t, root, "cache/__pycache__/module.pyc")
	mustWriteFile(t, root, ".hidden/file.txt")
	mustWriteFile(t, root, "src/.internal/hidden.go")

	result, err := Discover(root)
	if err != nil {
		t.Fatalf("Discover returned error: %v", err)
	}

	got := make([]string, 0, len(result.Files))
	for _, f := range result.Files {
		got = append(got, f.RelativePath)
	}

	want := []string{"main.go", "src/service.go"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("discovered files mismatch\n got: %#v\nwant: %#v", got, want)
	}
}

func TestDiscover_DeterministicOrdering(t *testing.T) {
	root := t.TempDir()
	mustWriteFile(t, root, "zeta/z.txt")
	mustWriteFile(t, root, "alpha/a.txt")
	mustWriteFile(t, root, "mid/m.txt")

	first, err := Discover(root)
	if err != nil {
		t.Fatalf("first Discover returned error: %v", err)
	}
	second, err := Discover(root)
	if err != nil {
		t.Fatalf("second Discover returned error: %v", err)
	}

	firstPaths := relativePaths(first.Files)
	secondPaths := relativePaths(second.Files)
	if !reflect.DeepEqual(firstPaths, secondPaths) {
		t.Fatalf("ordering is not deterministic\nfirst: %#v\nsecond:%#v", firstPaths, secondPaths)
	}

	want := []string{"alpha/a.txt", "mid/m.txt", "zeta/z.txt"}
	if !reflect.DeepEqual(firstPaths, want) {
		t.Fatalf("unexpected sorted order\n got: %#v\nwant: %#v", firstPaths, want)
	}
}

func TestDiscover_ReturnsAbsoluteAndRelative(t *testing.T) {
	root := t.TempDir()
	mustWriteFile(t, root, "pkg/item.txt")

	result, err := Discover(root)
	if err != nil {
		t.Fatalf("Discover returned error: %v", err)
	}
	if len(result.Files) != 1 {
		t.Fatalf("expected 1 file, got %d", len(result.Files))
	}

	f := result.Files[0]
	if f.RelativePath != "pkg/item.txt" {
		t.Fatalf("unexpected relative path %q", f.RelativePath)
	}

	if !filepath.IsAbs(f.AbsolutePath) {
		t.Fatalf("absolute path is not absolute: %q", f.AbsolutePath)
	}
	if filepath.ToSlash(f.AbsolutePath) != filepath.ToSlash(filepath.Join(root, "pkg", "item.txt")) {
		t.Fatalf("unexpected absolute path %q", f.AbsolutePath)
	}
}

func TestDiscover_InvalidRoot(t *testing.T) {
	if _, err := Discover(""); err == nil {
		t.Fatalf("expected error for empty root")
	}

	nonDir := filepath.Join(t.TempDir(), "file.txt")
	mustWriteFile(t, filepath.Dir(nonDir), filepath.Base(nonDir))
	if _, err := Discover(nonDir); err == nil {
		t.Fatalf("expected error for non-directory root")
	}
}

func TestDiscover_SymlinkContainment(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name               string
		setup              func(t *testing.T, root, outside string)
		wantFiles          []string
		wantOutsideFailure []string
	}{
		{
			name: "symlink to file outside root skipped",
			setup: func(t *testing.T, root, outside string) {
				mustWriteFile(t, root, "main.go")
				secret := filepath.Join(outside, "secret.go")
				mustWritePath(t, secret, "x")
				mustSymlink(t, secret, filepath.Join(root, "linked.go"))
			},
			wantFiles:          []string{"main.go"},
			wantOutsideFailure: []string{"linked.go"},
		},
		{
			name: "symlink to directory outside root skipped",
			setup: func(t *testing.T, root, outside string) {
				mustWriteFile(t, root, "main.go")
				dir := filepath.Join(outside, "secretdir")
				mustWritePath(t, filepath.Join(dir, "secret.go"), "x")
				mustSymlink(t, dir, filepath.Join(root, "linkeddir"))
			},
			wantFiles:          []string{"main.go"},
			wantOutsideFailure: []string{"linkeddir"},
		},
		{
			name: "symlink inside root allowed",
			setup: func(t *testing.T, root, outside string) {
				mustWriteFile(t, root, "main.go")
				mustWriteFile(t, root, "target.go")
				mustSymlink(t, filepath.Join(root, "target.go"), filepath.Join(root, "link.go"))
			},
			wantFiles: []string{"link.go", "main.go", "target.go"},
		},
		{
			name: "symlink chain ending inside root allowed",
			setup: func(t *testing.T, root, outside string) {
				mustWriteFile(t, root, "main.go")
				mustWriteFile(t, root, "target.go")
				mustSymlink(t, filepath.Join(root, "target.go"), filepath.Join(root, "link1.go"))
				mustSymlink(t, filepath.Join(root, "link1.go"), filepath.Join(root, "link2.go"))
			},
			wantFiles: []string{"link1.go", "link2.go", "main.go", "target.go"},
		},
		{
			name: "symlink chain ending outside root skipped",
			setup: func(t *testing.T, root, outside string) {
				mustWriteFile(t, root, "main.go")
				secret := filepath.Join(outside, "secret.go")
				mustWritePath(t, secret, "x")
				mustSymlink(t, secret, filepath.Join(root, "link1.go"))
				mustSymlink(t, filepath.Join(root, "link1.go"), filepath.Join(root, "link2.go"))
			},
			wantFiles:          []string{"main.go"},
			wantOutsideFailure: []string{"link1.go", "link2.go"},
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			outside := t.TempDir()
			tc.setup(t, root, outside)

			result, err := Discover(root)
			if err != nil {
				t.Fatalf("Discover returned error: %v", err)
			}

			if got := relativePaths(result.Files); !reflect.DeepEqual(got, tc.wantFiles) {
				t.Fatalf("discovered files mismatch\n got: %#v\nwant: %#v", got, tc.wantFiles)
			}

			gotFailures := make([]string, 0, len(result.Failures))
			for _, failure := range result.Failures {
				var outsideErr *containment.OutsideRootError
				if !errors.As(failure.Err, &outsideErr) {
					t.Fatalf("expected OutsideRootError for %q, got %v", failure.Path, failure.Err)
				}
				gotFailures = append(gotFailures, failure.Path)
			}
			wantFailures := tc.wantOutsideFailure
			if wantFailures == nil {
				wantFailures = []string{}
			}
			if !reflect.DeepEqual(gotFailures, wantFailures) {
				t.Fatalf("outside-root failures mismatch\n got: %#v\nwant: %#v", gotFailures, wantFailures)
			}
		})
	}
}

func TestDiscover_ReportsObservedMetadata(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	outside := t.TempDir()
	mustWritePath(t, filepath.Join(root, "main.go"), "package main\n")
	mustWritePath(t, filepath.Join(root, "target.go"), "package main\nfunc Target() {}\n")
	targetTime := time.Unix(1700000000, 0)
	if err := os.Chtimes(filepath.Join(root, "target.go"), targetTime, targetTime); err != nil {
		t.Fatalf("chtimes target.go: %v", err)
	}
	mustSymlink(t, filepath.Join(root, "target.go"), filepath.Join(root, "link.go"))
	mustSymlink(t, outside, filepath.Join(root, "outside_dir"))
	mustSymlink(t, filepath.Join(outside, "secret.go"), filepath.Join(root, "outside.go"))

	result, err := Discover(root)
	if err != nil {
		t.Fatalf("Discover returned error: %v", err)
	}
	if len(result.Files) != 3 {
		t.Fatalf("discovered %d files, want 3: %+v", len(result.Files), result.Files)
	}

	byRel := make(map[string]File, len(result.Files))
	for _, file := range result.Files {
		byRel[file.RelativePath] = file
	}

	mainFile := byRel["main.go"]
	if mainFile.RealPath != mainFile.AbsolutePath {
		t.Fatalf("main.go RealPath = %q, want AbsolutePath %q", mainFile.RealPath, mainFile.AbsolutePath)
	}
	if mainFile.Size != int64(len("package main\n")) {
		t.Fatalf("main.go Size = %d, want %d", mainFile.Size, len("package main\n"))
	}
	mainInfo, err := os.Stat(mainFile.AbsolutePath)
	if err != nil {
		t.Fatalf("stat main.go: %v", err)
	}
	if !mainFile.ModTime.Equal(mainInfo.ModTime()) {
		t.Fatalf("main.go ModTime = %v, want %v", mainFile.ModTime, mainInfo.ModTime())
	}

	linkFile := byRel["link.go"]
	wantTarget := filepath.Join(root, "target.go")
	if linkFile.AbsolutePath != filepath.Join(root, "link.go") {
		t.Fatalf("link.go AbsolutePath = %q", linkFile.AbsolutePath)
	}
	if linkFile.RealPath != wantTarget {
		t.Fatalf("link.go RealPath = %q, want %q", linkFile.RealPath, wantTarget)
	}
	if linkFile.Size != int64(len("package main\nfunc Target() {}\n")) {
		t.Fatalf("link.go Size = %d, want target content size", linkFile.Size)
	}
	if !linkFile.ModTime.Equal(targetTime) {
		t.Fatalf("link.go ModTime = %v, want target time %v", linkFile.ModTime, targetTime)
	}

	for _, skipped := range []string{"outside.go", "outside_dir"} {
		if _, ok := byRel[skipped]; ok {
			t.Fatalf("skipped path %q reported in Result.Files", skipped)
		}
	}
}

func TestDiscover_CustomIgnoreDirs(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	mustWriteFile(t, root, "main.go")
	mustWriteFile(t, root, "vendor/lib.go")
	mustWriteFile(t, root, "nested/vendor/other.go")
	mustWriteFile(t, root, "_ai/workspace/state.go")
	mustWriteFile(t, root, "_ai/keep.go")
	mustWriteFile(t, root, "_ai/notes.md")

	defaultResult, err := Discover(root)
	if err != nil {
		t.Fatalf("Discover returned error: %v", err)
	}
	if got := relativePaths(defaultResult.Files); !reflect.DeepEqual(got, []string{"_ai/keep.go", "_ai/notes.md", "_ai/workspace/state.go", "main.go", "nested/vendor/other.go", "vendor/lib.go"}) {
		t.Fatalf("default discovery mismatch: %#v", got)
	}

	result, err := DiscoverWithOptions(root, Options{IgnoreDirs: []string{"vendor", "_ai/workspace"}})
	if err != nil {
		t.Fatalf("DiscoverWithOptions returned error: %v", err)
	}
	want := []string{"_ai/keep.go", "_ai/notes.md", "main.go"}
	if got := relativePaths(result.Files); !reflect.DeepEqual(got, want) {
		t.Fatalf("custom ignore discovery mismatch\n got: %#v\nwant: %#v", got, want)
	}
}

func TestDiscover_DeepNestedPathsAndIgnores(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	mustWriteFile(t, root, "z/deep/leaf.go")
	mustWriteFile(t, root, "a/b/c/mid.go")
	mustWriteFile(t, root, "a/b/.hidden.go")
	mustWriteFile(t, root, "a/node_modules/pkg/index.js")
	mustWriteFile(t, root, "a/b/__pycache__/cache.pyc")
	mustWriteFile(t, root, "a/b/visible.go")

	result, err := Discover(root)
	if err != nil {
		t.Fatalf("Discover returned error: %v", err)
	}
	want := []string{
		"a/b/c/mid.go",
		"a/b/visible.go",
		"z/deep/leaf.go",
	}
	if got := relativePaths(result.Files); !reflect.DeepEqual(got, want) {
		t.Fatalf("discovered paths mismatch\n got: %#v\nwant: %#v", got, want)
	}
	for _, file := range result.Files {
		if file.AbsolutePath != filepath.Join(root, filepath.FromSlash(file.RelativePath)) {
			t.Fatalf("AbsolutePath = %q, want root-joined relative path", file.AbsolutePath)
		}
		if file.RealPath != file.AbsolutePath {
			t.Fatalf("RealPath = %q, want AbsolutePath %q", file.RealPath, file.AbsolutePath)
		}
	}
}

func mustWriteFile(t *testing.T, root, rel string) {
	t.Helper()
	mustWritePath(t, filepath.Join(root, rel), "x")
}

func mustWritePath(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %q: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %q: %v", path, err)
	}
}

func mustSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatalf("mkdir %q: %v", filepath.Dir(link), err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("symlink %q -> %q: %v", link, target, err)
	}
}

func relativePaths(files []File) []string {
	out := make([]string, 0, len(files))
	for _, f := range files {
		out = append(out, f.RelativePath)
	}
	return out
}
