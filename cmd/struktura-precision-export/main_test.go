package main

import (
	"os"
	"path/filepath"
	"strings"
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

func TestImportSCIPJSONReferences(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	scip := `{
  "documents": [
    {
      "relative_path": "src/target.ts",
      "occurrences": [
        {"range": [2, 0, 6], "symbol": "typescript npm demo 1.0 src/target/Target#", "symbol_roles": 1}
      ]
    },
    {
      "relative_path": "src/caller.ts",
      "occurrences": [
        {"range": [4, 2, 8], "symbol": "typescript npm demo 1.0 src/target/Target#", "symbol_roles": 0}
      ]
    }
  ]
}`
	path := filepath.Join(root, "index.scip.json")
	if err := os.WriteFile(path, []byte(scip), 0o644); err != nil {
		t.Fatalf("write scip fixture: %v", err)
	}
	imported, err := readPrecisionImport(root, path)
	if err != nil {
		t.Fatalf("readPrecisionImport SCIP: %v", err)
	}
	normalized := normalizePrecisionIndex(imported)
	if len(normalized.References) != 1 {
		t.Fatalf("SCIP refs = %d, want 1: %+v", len(normalized.References), normalized.References)
	}
	ref := normalized.References[0]
	if ref.File != "src/caller.ts" || ref.Line != 5 || ref.Symbol != "Target" || ref.TargetFile != "src/target.ts" {
		t.Fatalf("unexpected SCIP ref: %+v", ref)
	}
}

func TestImportLSIFJSONLReferences(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	srcDir := filepath.Join(root, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatalf("mkdir src: %v", err)
	}
	targetAbs := filepath.Join(srcDir, "target.py")
	if err := os.WriteFile(targetAbs, []byte("class Target:\n    pass\n"), 0o644); err != nil {
		t.Fatalf("write target: %v", err)
	}
	callerAbs := filepath.Join(srcDir, "caller.py")
	if err := os.WriteFile(callerAbs, []byte("Target()\n"), 0o644); err != nil {
		t.Fatalf("write caller: %v", err)
	}
	uri := func(path string) string { return "file://" + filepath.ToSlash(path) }
	lsif := strings.Join([]string{
		`{"id":1,"type":"vertex","label":"document","uri":"` + uri(targetAbs) + `"}`,
		`{"id":2,"type":"vertex","label":"range","start":{"line":0,"character":6},"end":{"line":0,"character":12}}`,
		`{"id":3,"type":"edge","label":"contains","outV":1,"inVs":[2]}`,
		`{"id":4,"type":"vertex","label":"definitionResult"}`,
		`{"id":5,"type":"edge","label":"definition","outV":2,"inV":4}`,
		`{"id":6,"type":"edge","label":"item","outV":4,"inVs":[2]}`,
		`{"id":7,"type":"vertex","label":"document","uri":"` + uri(callerAbs) + `"}`,
		`{"id":8,"type":"vertex","label":"range","start":{"line":0,"character":0},"end":{"line":0,"character":6}}`,
		`{"id":9,"type":"edge","label":"contains","outV":7,"inVs":[8]}`,
		`{"id":10,"type":"edge","label":"next","outV":8,"inV":4}`,
	}, "\n")
	path := filepath.Join(root, "dump.lsif")
	if err := os.WriteFile(path, []byte(lsif), 0o644); err != nil {
		t.Fatalf("write lsif fixture: %v", err)
	}
	imported, err := readPrecisionImport(root, path)
	if err != nil {
		t.Fatalf("readPrecisionImport LSIF: %v", err)
	}
	normalized := normalizePrecisionIndex(imported)
	if len(normalized.References) != 1 {
		t.Fatalf("LSIF refs = %d, want 1: %+v", len(normalized.References), normalized.References)
	}
	ref := normalized.References[0]
	if ref.File != "src/caller.py" || ref.Line != 1 || ref.Symbol != "Target" || ref.TargetFile != "src/target.py" || ref.TargetSymbol != "Target" {
		t.Fatalf("unexpected LSIF ref: %+v", ref)
	}
}

func TestImportJSONLReferences(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	raw := strings.Join([]string{
		`{"file":"src/a.ts","line":3,"symbol":"Target","target_file":"src/target.ts"}`,
		`{"file":"./src/b.ts","line":4,"symbol":"Target","target_file":"./src/target.ts"}`,
	}, "\n")
	path := filepath.Join(root, "refs.jsonl")
	if err := os.WriteFile(path, []byte(raw), 0o644); err != nil {
		t.Fatalf("write jsonl: %v", err)
	}
	imported, err := readPrecisionImport(root, path)
	if err != nil {
		t.Fatalf("readPrecisionImport JSONL: %v", err)
	}
	normalized := normalizePrecisionIndex(imported)
	if len(normalized.References) != 2 {
		t.Fatalf("JSONL refs = %d, want 2: %+v", len(normalized.References), normalized.References)
	}
	if normalized.References[0].File != "src/a.ts" || normalized.References[1].TargetFile != "src/target.ts" {
		t.Fatalf("unexpected JSONL refs: %+v", normalized.References)
	}
}
