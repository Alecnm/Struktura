package repomap

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/alecnm/struktura/pkg/model"
)

const benchmarkTokenLimit = 4096

func fixtureGoMediumRoot(b *testing.B) string {
	b.Helper()

	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		b.Fatalf("runtime.Caller failed")
	}

	root := filepath.Clean(filepath.Join(filepath.Dir(thisFile), "..", "..", "testdata", "parity", "repos", "go-medium"))
	info, err := os.Stat(root)
	if err != nil {
		b.Fatalf("stat fixture root %q: %v", root, err)
	}
	if !info.IsDir() {
		b.Fatalf("fixture root %q is not a directory", root)
	}

	return root
}

func BenchmarkGenerateRepoMap_ColdCache(b *testing.B) {
	root := fixtureGoMediumRoot(b)

	for i := 0; i < b.N; i++ {
		cacheDir := b.TempDir()
		_, _, err := GenerateRepoMap(context.Background(), Input{
			Root:       root,
			CacheDir:   cacheDir,
			TokenLimit: benchmarkTokenLimit,
		})
		if err != nil {
			b.Fatalf("GenerateRepoMap: %v", err)
		}
	}
}

func BenchmarkGenerateRepoMap_WarmCacheNoChanges(b *testing.B) {
	root := fixtureGoMediumRoot(b)
	cacheDir := b.TempDir()

	b.StopTimer()
	_, _, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		CacheDir:   cacheDir,
		TokenLimit: benchmarkTokenLimit,
	})
	if err != nil {
		b.Fatalf("warm-up GenerateRepoMap: %v", err)
	}
	b.ResetTimer()
	b.StartTimer()

	for i := 0; i < b.N; i++ {
		_, _, err := GenerateRepoMap(context.Background(), Input{
			Root:         root,
			CacheDir:     cacheDir,
			TokenLimit:   benchmarkTokenLimit,
			ForceRefresh: false,
		})
		if err != nil {
			b.Fatalf("GenerateRepoMap: %v", err)
		}
	}
}

func BenchmarkGenerateRepoMap_WarmCacheOneFileChanged(b *testing.B) {
	sourceRoot := fixtureGoMediumRoot(b)

	b.StopTimer()
	root := filepath.Join(b.TempDir(), "go-medium")
	if err := copyTree(sourceRoot, root); err != nil {
		b.Fatalf("copy fixture tree: %v", err)
	}
	target := filepath.Join(root, "api_client.go")
	cacheDir := b.TempDir()
	_, _, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		CacheDir:   cacheDir,
		TokenLimit: benchmarkTokenLimit,
	})
	if err != nil {
		b.Fatalf("warm-up GenerateRepoMap: %v", err)
	}
	b.ResetTimer()
	b.StartTimer()

	for i := 0; i < b.N; i++ {
		touched := time.Now().Add(time.Duration(i+1) * time.Second)
		b.StopTimer()
		if err := os.Chtimes(target, touched, touched); err != nil {
			b.Fatalf("chtimes %q: %v", target, err)
		}
		b.StartTimer()

		_, _, err := GenerateRepoMap(context.Background(), Input{
			Root:       root,
			CacheDir:   cacheDir,
			TokenLimit: benchmarkTokenLimit,
		})
		if err != nil {
			b.Fatalf("GenerateRepoMap: %v", err)
		}
	}
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

func BenchmarkGenerateRepoMap_ForceRefresh(b *testing.B) {
	root := fixtureGoMediumRoot(b)
	cacheDir := b.TempDir()

	b.StopTimer()
	_, _, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		CacheDir:   cacheDir,
		TokenLimit: benchmarkTokenLimit,
	})
	if err != nil {
		b.Fatalf("pre-populate GenerateRepoMap: %v", err)
	}
	b.ResetTimer()
	b.StartTimer()

	for i := 0; i < b.N; i++ {
		_, _, err := GenerateRepoMap(context.Background(), Input{
			Root:         root,
			CacheDir:     cacheDir,
			TokenLimit:   benchmarkTokenLimit,
			ForceRefresh: true,
		})
		if err != nil {
			b.Fatalf("GenerateRepoMap: %v", err)
		}
	}
}

func BenchmarkNeighborhoodSymbolTarget(b *testing.B) {
	root := fixtureGoMediumRoot(b)

	for i := 0; i < b.N; i++ {
		if _, err := Neighborhood(context.Background(), root, "Encode", 1, benchmarkTokenLimit); err != nil {
			b.Fatalf("Neighborhood: %v", err)
		}
	}
}

func BenchmarkNeighborhoodFileTarget(b *testing.B) {
	root := fixtureGoMediumRoot(b)

	for i := 0; i < b.N; i++ {
		if _, err := Neighborhood(context.Background(), root, "encoder.go", 1, benchmarkTokenLimit); err != nil {
			b.Fatalf("Neighborhood: %v", err)
		}
	}
}

func BenchmarkSymbolBody(b *testing.B) {
	root := fixtureGoMediumRoot(b)

	for i := 0; i < b.N; i++ {
		if _, err := SymbolBody(context.Background(), root, "encoder.go", "Encode", 0); err != nil {
			b.Fatalf("SymbolBody: %v", err)
		}
	}
}

func newBenchmarkIndex(b *testing.B) (*Index, string) {
	b.Helper()

	root := fixtureGoMediumRoot(b)
	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		b.Fatalf("NewIndex: %v", err)
	}
	b.Cleanup(func() { idx.Close() })
	return idx, root
}

func BenchmarkIndexNeighborhoodSymbolTarget(b *testing.B) {
	idx, _ := newBenchmarkIndex(b)
	if _, err := idx.Neighborhood(context.Background(), "Encode", 1, benchmarkTokenLimit); err != nil {
		b.Fatalf("warm-up Neighborhood: %v", err)
	}
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		if _, err := idx.Neighborhood(context.Background(), "Encode", 1, benchmarkTokenLimit); err != nil {
			b.Fatalf("Neighborhood: %v", err)
		}
	}
}

func BenchmarkIndexNeighborhoodFileTarget(b *testing.B) {
	idx, _ := newBenchmarkIndex(b)
	if _, err := idx.Neighborhood(context.Background(), "encoder.go", 1, benchmarkTokenLimit); err != nil {
		b.Fatalf("warm-up Neighborhood: %v", err)
	}
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		if _, err := idx.Neighborhood(context.Background(), "encoder.go", 1, benchmarkTokenLimit); err != nil {
			b.Fatalf("Neighborhood: %v", err)
		}
	}
}

func BenchmarkIndexSymbolBody(b *testing.B) {
	idx, _ := newBenchmarkIndex(b)
	if _, err := idx.SymbolBody(context.Background(), "encoder.go", "Encode", 0); err != nil {
		b.Fatalf("warm-up SymbolBody: %v", err)
	}
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		if _, err := idx.SymbolBody(context.Background(), "encoder.go", "Encode", 0); err != nil {
			b.Fatalf("SymbolBody: %v", err)
		}
	}
}

func BenchmarkSearchSymbols(b *testing.B) {
	root := fixtureGoMediumRoot(b)

	for i := 0; i < b.N; i++ {
		if _, err := SearchSymbols(context.Background(), root, "Encode", benchmarkTokenLimit); err != nil {
			b.Fatalf("SearchSymbols: %v", err)
		}
	}
}

func BenchmarkSearchSymbolsVector(b *testing.B) {
	root := fixtureGoMediumRoot(b)
	req := model.SearchSymbolsRequest{
		Root:        root,
		Query:       "encode service",
		TokenBudget: benchmarkTokenLimit,
		Mode:        model.SearchModeVector,
	}

	for i := 0; i < b.N; i++ {
		if _, err := SearchSymbolsWithRequest(context.Background(), req); err != nil {
			b.Fatalf("SearchSymbolsVector: %v", err)
		}
	}
}

func BenchmarkIndexSearchSymbolsVector(b *testing.B) {
	idx, _ := newBenchmarkIndex(b)
	query := "encode service"
	if _, err := idx.SearchSymbolsWithMode(context.Background(), query, benchmarkTokenLimit, false, model.SearchModeVector); err != nil {
		b.Fatalf("warm-up SearchSymbolsVector: %v", err)
	}
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		if _, err := idx.SearchSymbolsWithMode(context.Background(), query, benchmarkTokenLimit, false, model.SearchModeVector); err != nil {
			b.Fatalf("SearchSymbolsVector: %v", err)
		}
	}
}

func BenchmarkFileOutline(b *testing.B) {
	root := fixtureGoMediumRoot(b)

	for i := 0; i < b.N; i++ {
		if _, err := FileOutline(context.Background(), root, "encoder.go", benchmarkTokenLimit); err != nil {
			b.Fatalf("FileOutline: %v", err)
		}
	}
}

func BenchmarkIndexSearchSymbols(b *testing.B) {
	idx, _ := newBenchmarkIndex(b)
	if _, err := idx.SearchSymbols(context.Background(), "Encode", benchmarkTokenLimit, false); err != nil {
		b.Fatalf("warm-up SearchSymbols: %v", err)
	}
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		if _, err := idx.SearchSymbols(context.Background(), "Encode", benchmarkTokenLimit, false); err != nil {
			b.Fatalf("SearchSymbols: %v", err)
		}
	}
}

func BenchmarkIndexFileOutline(b *testing.B) {
	idx, _ := newBenchmarkIndex(b)
	if _, err := idx.FileOutline(context.Background(), "encoder.go", benchmarkTokenLimit); err != nil {
		b.Fatalf("warm-up FileOutline: %v", err)
	}
	b.ResetTimer()

	for i := 0; i < b.N; i++ {
		if _, err := idx.FileOutline(context.Background(), "encoder.go", benchmarkTokenLimit); err != nil {
			b.Fatalf("FileOutline: %v", err)
		}
	}
}

func BenchmarkIndexColdFirstNeighborhood(b *testing.B) {
	root := fixtureGoMediumRoot(b)

	for i := 0; i < b.N; i++ {
		idx, err := NewIndex(root, IndexOptions{})
		if err != nil {
			b.Fatalf("NewIndex: %v", err)
		}
		if _, err := idx.Neighborhood(context.Background(), "Encode", 1, benchmarkTokenLimit); err != nil {
			idx.Close()
			b.Fatalf("Neighborhood: %v", err)
		}
		idx.Close()
	}
}

func BenchmarkIndexNeighborhoodParallel(b *testing.B) {
	idx, _ := newBenchmarkIndex(b)
	if _, err := idx.Neighborhood(context.Background(), "Encode", 1, benchmarkTokenLimit); err != nil {
		b.Fatalf("warm-up Neighborhood: %v", err)
	}
	b.ResetTimer()

	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, err := idx.Neighborhood(context.Background(), "Encode", 1, benchmarkTokenLimit); err != nil {
				b.Errorf("Neighborhood: %v", err)
				return
			}
		}
	})
}

func BenchmarkIndexSymbolBodyParallel(b *testing.B) {
	idx, _ := newBenchmarkIndex(b)
	if _, err := idx.SymbolBody(context.Background(), "encoder.go", "Encode", 0); err != nil {
		b.Fatalf("warm-up SymbolBody: %v", err)
	}
	b.ResetTimer()

	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, err := idx.SymbolBody(context.Background(), "encoder.go", "Encode", 0); err != nil {
				b.Errorf("SymbolBody: %v", err)
				return
			}
		}
	})
}
