package containment

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadFile_ContainmentAndSizeCap(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		setup        func(t *testing.T, root, outside string) string
		maxSize      int64
		wantContent  string
		wantOutside  bool
		wantTooLarge bool
	}{
		{
			name: "regular file inside root",
			setup: func(t *testing.T, root, outside string) string {
				path := filepath.Join(root, "a.go")
				mustWriteTestFile(t, path, "inside")
				return path
			},
			wantContent: "inside",
		},
		{
			name: "symlink to file outside root rejected",
			setup: func(t *testing.T, root, outside string) string {
				target := filepath.Join(outside, "secret.go")
				mustWriteTestFile(t, target, "outside")
				link := filepath.Join(root, "linked.go")
				mustSymlinkTest(t, target, link)
				return link
			},
			wantOutside: true,
		},
		{
			name: "symlink to directory outside root rejected",
			setup: func(t *testing.T, root, outside string) string {
				targetDir := filepath.Join(outside, "dir")
				mustWriteTestFile(t, filepath.Join(targetDir, "secret.go"), "outside")
				link := filepath.Join(root, "linkeddir")
				mustSymlinkTest(t, targetDir, link)
				return filepath.Join(link, "secret.go")
			},
			wantOutside: true,
		},
		{
			name: "symlink inside root allowed",
			setup: func(t *testing.T, root, outside string) string {
				target := filepath.Join(root, "target.go")
				mustWriteTestFile(t, target, "inside-link")
				link := filepath.Join(root, "link.go")
				mustSymlinkTest(t, target, link)
				return link
			},
			wantContent: "inside-link",
		},
		{
			name: "symlink chain ending inside root allowed",
			setup: func(t *testing.T, root, outside string) string {
				target := filepath.Join(root, "target.go")
				mustWriteTestFile(t, target, "chain-inside")
				first := filepath.Join(root, "link1.go")
				second := filepath.Join(root, "link2.go")
				mustSymlinkTest(t, target, first)
				mustSymlinkTest(t, first, second)
				return second
			},
			wantContent: "chain-inside",
		},
		{
			name: "symlink chain ending outside root rejected",
			setup: func(t *testing.T, root, outside string) string {
				target := filepath.Join(outside, "secret.go")
				mustWriteTestFile(t, target, "outside-chain")
				first := filepath.Join(root, "link1.go")
				second := filepath.Join(root, "link2.go")
				mustSymlinkTest(t, target, first)
				mustSymlinkTest(t, first, second)
				return second
			},
			wantOutside: true,
		},
		{
			name: "file at size cap allowed",
			setup: func(t *testing.T, root, outside string) string {
				path := filepath.Join(root, "atcap.go")
				mustWriteTestFile(t, path, strings.Repeat("a", 32))
				return path
			},
			maxSize:     32,
			wantContent: strings.Repeat("a", 32),
		},
		{
			name: "file over custom size cap rejected",
			setup: func(t *testing.T, root, outside string) string {
				path := filepath.Join(root, "big.go")
				mustWriteTestFile(t, path, strings.Repeat("a", 33))
				return path
			},
			maxSize:      32,
			wantTooLarge: true,
		},
		{
			name: "file over default size cap rejected",
			setup: func(t *testing.T, root, outside string) string {
				path := filepath.Join(root, "huge.go")
				mustWriteTestFile(t, path, strings.Repeat("a", int(DefaultMaxReadSize)+1))
				return path
			},
			wantTooLarge: true,
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			root := t.TempDir()
			outside := t.TempDir()
			target := tc.setup(t, root, outside)

			canonicalRoot, err := CanonicalRoot(root)
			if err != nil {
				t.Fatalf("CanonicalRoot: %v", err)
			}

			got, err := ReadFile(canonicalRoot, target, tc.maxSize)

			if tc.wantOutside {
				var outsideErr *OutsideRootError
				if !errors.As(err, &outsideErr) {
					t.Fatalf("expected OutsideRootError, got %v", err)
				}
				if got != nil {
					t.Fatalf("expected nil content for rejected path, got %q", got)
				}
				return
			}

			if tc.wantTooLarge {
				var tooLargeErr *FileTooLargeError
				if !errors.As(err, &tooLargeErr) {
					t.Fatalf("expected FileTooLargeError, got %v", err)
				}
				if tooLargeErr.Limit != EffectiveMaxReadSize(tc.maxSize) {
					t.Fatalf("limit mismatch: got %d want %d", tooLargeErr.Limit, EffectiveMaxReadSize(tc.maxSize))
				}
				if got != nil {
					t.Fatalf("expected nil content for oversized file, got len=%d", len(got))
				}
				return
			}

			if err != nil {
				t.Fatalf("ReadFile returned error: %v", err)
			}
			if string(got) != tc.wantContent {
				t.Fatalf("content mismatch: got %q want %q", got, tc.wantContent)
			}
		})
	}
}

func TestReadFileWith_EnforcesContainmentBeforeRead(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	outside := t.TempDir()
	target := filepath.Join(outside, "secret.go")
	mustWriteTestFile(t, target, "secret")
	link := filepath.Join(root, "linked.go")
	mustSymlinkTest(t, target, link)

	canonicalRoot, err := CanonicalRoot(root)
	if err != nil {
		t.Fatalf("CanonicalRoot: %v", err)
	}

	called := false
	got, err := ReadFileWith(canonicalRoot, link, 0, func(path string) ([]byte, error) {
		called = true
		return []byte("secret"), nil
	})
	if called {
		t.Fatalf("expected read callback not to run for outside path")
	}
	if got != nil {
		t.Fatalf("expected nil content, got %q", got)
	}
	var outsideErr *OutsideRootError
	if !errors.As(err, &outsideErr) {
		t.Fatalf("expected OutsideRootError, got %v", err)
	}
}

func mustWriteTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %q: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %q: %v", path, err)
	}
}

func mustSymlinkTest(t *testing.T, target, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatalf("mkdir %q: %v", filepath.Dir(link), err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatalf("symlink %q -> %q: %v", link, target, err)
	}
}
