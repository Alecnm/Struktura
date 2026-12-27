package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExportGoPrecisionReferences(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile := func(rel, content string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir %q: %v", rel, err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %q: %v", rel, err)
		}
	}
	writeFile("go.mod", "module example.com/demo\n\ngo 1.24.3\n")
	writeFile("a/a.go", `package a

func Helper() {}

type Client struct{}

func (c *Client) Ping() {}

func NewClient() *Client {
	return &Client{}
}
`)
	writeFile("b/b.go", `package b

import "example.com/demo/a"

type Svc struct{}

func (s *Svc) Run() {}

func (s *Svc) Call() {
	s.Run()
}

func NewSvc() *Svc {
	return &Svc{}
}

func Run() {
	a.Helper()
	local()
	svc := NewSvc()
	svc.Run()
	client := a.NewClient()
	client.Ping()
}

func local() {}
`)

	index, err := export(root)
	if err != nil {
		t.Fatalf("export returned error: %v", err)
	}
	if len(index.References) != 7 {
		t.Fatalf("references = %d, want 7: %+v", len(index.References), index.References)
	}
	foundCrossPkg, foundLocal, foundMethod, foundInferredMethod, foundConstructor := false, false, false, false, false
	foundCrossMethod, foundCrossConstructor := false, false
	for _, ref := range index.References {
		if ref.File == "b/b.go" && ref.Symbol == "Helper" && ref.TargetFile == "a/a.go" {
			foundCrossPkg = true
		}
		if ref.File == "b/b.go" && ref.Symbol == "local" && ref.TargetFile == "b/b.go" {
			foundLocal = true
		}
		if ref.File == "b/b.go" && ref.Symbol == "Run" && ref.TargetFile == "b/b.go" && ref.Line == 10 {
			foundMethod = true
		}
		if ref.File == "b/b.go" && ref.Symbol == "Run" && ref.TargetFile == "b/b.go" && ref.Line == 21 {
			foundInferredMethod = true
		}
		if ref.File == "b/b.go" && ref.Symbol == "NewSvc" && ref.TargetFile == "b/b.go" {
			foundConstructor = true
		}
		if ref.File == "b/b.go" && ref.Symbol == "Ping" && ref.TargetFile == "a/a.go" {
			foundCrossMethod = true
		}
		if ref.File == "b/b.go" && ref.Symbol == "NewClient" && ref.TargetFile == "a/a.go" {
			foundCrossConstructor = true
		}
	}
	if !foundCrossPkg || !foundLocal || !foundMethod || !foundInferredMethod || !foundConstructor || !foundCrossMethod || !foundCrossConstructor {
		t.Fatalf("export missing expected refs (cross=%v local=%v method=%v inferred=%v ctor=%v crossMethod=%v crossCtor=%v): %+v",
			foundCrossPkg, foundLocal, foundMethod, foundInferredMethod, foundConstructor, foundCrossMethod, foundCrossConstructor, index.References)
	}

	out := filepath.Join(root, ".struktura", "precision.json")
	if err := writeIndex(out, index); err != nil {
		t.Fatalf("writeIndex returned error: %v", err)
	}
	if _, err := os.Stat(out); err != nil {
		t.Fatalf("expected output file %q: %v", out, err)
	}
}

func TestImportMergePrecisionReferences(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeF := func(rel, content string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write: %v", err)
		}
	}
	writeF("import.json", `{"version":"1","references":[{"file":"./src/a.ts","line":3,"symbol":"Target","target_file":"src/target.ts"},{"file":"src/a.ts","line":3,"symbol":"Target","target_file":"src/target.ts"}]}`)
	imported, err := readPrecisionImport(root, "import.json")
	if err != nil {
		t.Fatalf("readPrecisionImport: %v", err)
	}
	base := normalizePrecisionIndex(imported)
	normalized := normalizePrecisionIndex(base)
	if len(normalized.References) != 1 {
		t.Fatalf("normalized refs = %d, want 1: %+v", len(normalized.References), normalized.References)
	}
	ref := normalized.References[0]
	if ref.File != "src/a.ts" || ref.TargetFile != "src/target.ts" || ref.TargetSymbol != "Target" {
		t.Fatalf("unexpected normalized ref: %+v", ref)
	}
}
