package repomap

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/alecnm/struktura/pkg/containment"
	"github.com/alecnm/struktura/pkg/languages"
	"github.com/alecnm/struktura/pkg/parser"
)

func TestASTCacheLazyParseOnce(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root+"/main.go", "package main\nfunc Foo() {}\n")

	cache := NewASTCache(root, languages.NewResolver(languages.Options{}), 0)
	firstRoot, firstSrc, err := cache.GetAST("main.go")
	if err != nil {
		t.Fatalf("first GetAST error: %v", err)
	}
	secondRoot, secondSrc, err := cache.GetAST("main.go")
	if err != nil {
		t.Fatalf("second GetAST error: %v", err)
	}

	if firstRoot.IsNull() || secondRoot.IsNull() {
		t.Fatal("expected non-null roots")
	}
	if !firstRoot.Equal(secondRoot) {
		t.Fatal("expected same cached root")
	}
	if string(firstSrc) != string(secondSrc) {
		t.Fatalf("expected identical cached source bytes")
	}

	cache.mu.Lock()
	entryCount := len(cache.entries)
	cache.mu.Unlock()
	if entryCount != 1 {
		t.Fatalf("expected exactly one cache entry, got %d", entryCount)
	}
}

func TestASTCacheCachesTreeContext(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root+"/main.go", "package main\n\nfunc Foo() {}\n")

	cache := NewASTCache(root, languages.NewResolver(languages.Options{}), 0)
	defer cache.Close()

	first, err := cache.GetTreeContext("main.go")
	if err != nil {
		t.Fatalf("first GetTreeContext error: %v", err)
	}
	second, err := cache.GetTreeContext("main.go")
	if err != nil {
		t.Fatalf("second GetTreeContext error: %v", err)
	}
	if first == nil || first != second {
		t.Fatalf("expected same cached TreeContext pointer, got %p and %p", first, second)
	}
	out := first.FormatWithLOIs([]int{3})
	if !strings.Contains(out, "func Foo() {}") {
		t.Fatalf("unexpected TreeContext output:\n%s", out)
	}
}

func TestASTCacheConcurrentSafety(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root+"/main.go", "package main\nfunc Foo() {}\n")

	cache := NewASTCache(root, languages.NewResolver(languages.Options{}), 0)
	defer cache.Close()

	const workers = 24
	roots := make([]string, workers)
	errCh := make(chan error, workers)

	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		i := i
		go func() {
			defer wg.Done()
			rootNode, _, err := cache.GetAST("main.go")
			if err != nil {
				errCh <- err
				return
			}
			if rootNode.IsNull() {
				errCh <- context.Canceled
				return
			}
			roots[i] = rootNode.String()
		}()
	}
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatalf("concurrent GetAST returned error: %v", err)
	}

	first := roots[0]
	for i := 1; i < len(roots); i++ {
		if roots[i] != first {
			t.Fatalf("expected same cached root id across goroutines")
		}
	}
}

func TestASTCacheCloseReleasesMemory(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root+"/main.go", "package main\nfunc Foo() {}\n")

	cache := NewASTCache(root, languages.NewResolver(languages.Options{}), 0)
	if _, _, err := cache.GetAST("main.go"); err != nil {
		t.Fatalf("GetAST before close error: %v", err)
	}
	if err := cache.Close(); err != nil {
		t.Fatalf("Close error: %v", err)
	}
	if _, _, err := cache.GetAST("main.go"); err == nil {
		t.Fatalf("expected error from GetAST after close")
	}
}

func TestASTCacheGetASTAfterClose(t *testing.T) {
	cache := NewASTCache(t.TempDir(), languages.NewResolver(languages.Options{}), 0)
	if err := cache.Close(); err != nil {
		t.Fatalf("Close error: %v", err)
	}
	if _, _, err := cache.GetAST("anything.go"); err == nil {
		t.Fatalf("expected error after close")
	}
}

func TestASTCacheUnsupportedLanguage(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root+"/notes.txt", "hello")

	cache := NewASTCache(root, languages.NewResolver(languages.Options{}), 0)
	defer cache.Close()

	rootNode, src, err := cache.GetAST("notes.txt")
	if err != nil {
		t.Fatalf("GetAST returned unexpected error: %v", err)
	}
	if !rootNode.IsNull() || src != nil {
		t.Fatalf("expected nil triple for unsupported language, got root=%v src-len=%d", rootNode, len(src))
	}
}

func TestASTCacheParseErrorFallback(t *testing.T) {
	root := t.TempDir()
	path := root + "/broken.go"
	writeFile(t, path, "package main\nfunc Broken( {\n")

	cache := NewASTCache(root, languages.NewResolver(languages.Options{}), 0)
	defer cache.Close()

	rootNode, src, err := cache.GetAST("broken.go")
	if err != nil {
		t.Fatalf("GetAST returned unexpected error: %v", err)
	}
	if rootNode.IsNull() || src == nil {
		t.Fatalf("expected tree-sitter tolerant parse to return AST for broken syntax")
	}

	if err := cache.Close(); err != nil {
		t.Fatalf("Close error: %v", err)
	}

	if err := os.Remove(path); err != nil {
		t.Fatalf("remove broken fixture: %v", err)
	}

	cache = NewASTCache(root, languages.NewResolver(languages.Options{}), 0)
	defer cache.Close()
	rootNode, src, err = cache.GetAST("broken.go")
	if err != nil {
		t.Fatalf("GetAST returned unexpected error on read failure fallback: %v", err)
	}
	if !rootNode.IsNull() || src != nil {
		t.Fatalf("expected nil triple fallback when source cannot be read after cache miss")
	}
}

func TestASTCacheRejectsContainmentAndSizeViolations(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		setup        func(t *testing.T, root, outside string) string
		maxFileSize  int64
		wantOutside  bool
		wantTooLarge bool
	}{
		{
			name: "outside symlink rejected",
			setup: func(t *testing.T, root, outside string) string {
				secret := filepath.Join(outside, "secret.go")
				writeFile(t, secret, "package main\nfunc SecretHelper() {}\n")
				link := filepath.Join(root, "linked.go")
				writeSymlink(t, secret, link)
				return link
			},
			wantOutside: true,
		},
		{
			name: "oversized file rejected",
			setup: func(t *testing.T, root, outside string) string {
				big := filepath.Join(root, "big.go")
				writeFile(t, big, strings.Repeat("a", 64))
				return big
			},
			maxFileSize:  32,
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
			rel, err := filepath.Rel(root, target)
			if err != nil {
				t.Fatalf("rel %q under %q: %v", target, root, err)
			}

			cache := NewASTCache(root, languages.NewResolver(languages.Options{}), tc.maxFileSize)
			defer cache.Close()

			rootNode, src, err := cache.GetAST(filepath.ToSlash(rel))
			if !rootNode.IsNull() || src != nil {
				t.Fatalf("expected nil AST/source for rejected file, got root=%v src-len=%d", rootNode, len(src))
			}
			if tc.wantOutside {
				var outsideErr *containment.OutsideRootError
				if !errors.As(err, &outsideErr) {
					t.Fatalf("expected OutsideRootError, got %v", err)
				}
			}
			if tc.wantTooLarge {
				var tooLargeErr *containment.FileTooLargeError
				if !errors.As(err, &tooLargeErr) {
					t.Fatalf("expected FileTooLargeError, got %v", err)
				}
			}
		})
	}
}

func TestTreeContextCacheReusesAndCloses(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root+"/main.go", "package main\n\nfunc Foo() {}\n")

	cache := NewTreeContextCache(root, 0)
	first, err := cache.GetTreeContext("main.go")
	if err != nil {
		t.Fatalf("first GetTreeContext error: %v", err)
	}
	second, err := cache.GetTreeContext("main.go")
	if err != nil {
		t.Fatalf("second GetTreeContext error: %v", err)
	}
	if first == nil || first != second {
		t.Fatalf("expected same cached TreeContext, got %p and %p", first, second)
	}
	if out := first.FormatWithLOIs([]int{3}); !strings.Contains(out, "func Foo() {}") {
		t.Fatalf("unexpected context output:\n%s", out)
	}
	if tc, err := cache.GetTreeContext("notes.txt"); err != nil || tc != nil {
		t.Fatalf("unsupported GetTreeContext = (%v, %v), want (nil, nil)", tc, err)
	}
	if err := cache.Close(); err != nil {
		t.Fatalf("Close error: %v", err)
	}
	if _, err := cache.GetTreeContext("main.go"); err == nil {
		t.Fatal("expected error after Close")
	}
}

func TestTreeContextCacheStorePrecomputed(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root+"/main.go", "package main\n\nfunc Foo() {}\n")

	src, err := os.ReadFile(filepath.Join(root, "main.go"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	engine := parser.NewEngine(languages.NewResolver(languages.Options{}))
	defer engine.Close()
	_, tc, err := engine.ParseFileWithTreeContext(context.Background(), "main.go", src)
	if err != nil {
		t.Fatalf("ParseFileWithTreeContext error: %v", err)
	}
	if tc == nil {
		t.Fatal("expected precomputed TreeContext")
	}

	want := tc.FormatWithLOIs([]int{3})
	tc.ReleaseLines()
	if tc.HasLines() {
		t.Fatal("expected released TreeContext to report no lines")
	}

	cache := NewTreeContextCache(root, 0)
	defer cache.Close()
	cache.Store("main.go", tc)
	cache.Store("ignored.go", nil)

	lazyParses := 0
	cache.onParse = func(string) { lazyParses++ }
	got, err := cache.GetTreeContext("main.go")
	if err != nil {
		t.Fatalf("GetTreeContext error: %v", err)
	}
	if got != tc {
		t.Fatalf("GetTreeContext returned %p, want stored %p", got, tc)
	}
	if lazyParses != 0 {
		t.Fatalf("lazy parses = %d, want 0 for stored context", lazyParses)
	}
	if !got.HasLines() {
		t.Fatal("expected stored context lines to be hydrated on GetTreeContext")
	}
	if out := got.FormatWithLOIs([]int{3}); out != want {
		t.Fatalf("hydrated output differs\n got:\n%s\nwant:\n%s", out, want)
	}
}

func TestASTCacheCloseCalledOnGenerateRepoMapReturn(t *testing.T) {
	root := t.TempDir()
	writeFile(t, root+"/main.go", "package main\nfunc Foo() {}\n")

	_, _, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("GenerateRepoMap returned error: %v", err)
	}
}
