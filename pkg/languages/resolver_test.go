package languages

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestDetectLanguageSupported(t *testing.T) {
	lang, err := DetectLanguage("src/main.GO")
	if err != nil {
		t.Fatalf("DetectLanguage returned error: %v", err)
	}
	if lang != LanguageGo {
		t.Fatalf("DetectLanguage got %q, want %q", lang, LanguageGo)
	}
}

func TestDetectLanguageSupportedPHP(t *testing.T) {
	lang, err := DetectLanguage("api/index.php")
	if err != nil {
		t.Fatalf("DetectLanguage returned error: %v", err)
	}
	if lang != LanguagePHP {
		t.Fatalf("DetectLanguage got %q, want %q", lang, LanguagePHP)
	}
}

func TestDetectLanguageSupportedExpandedSet(t *testing.T) {
	tests := []struct {
		path string
		want Language
	}{
		{path: "src/main.java", want: LanguageJava},
		{path: "src/lib.rs", want: LanguageRust},
		{path: "src/app.ts", want: LanguageTypeScript},
		{path: "src/components/FlashMessage.vue", want: LanguageVue},
		{path: "src/api.rb", want: LanguageRuby},
		{path: "src/infra.tf", want: LanguageHCL},
		{path: "src/kernel.c", want: LanguageC},
		{path: "src/engine.cpp", want: LanguageCPP},
		{path: "src/tool.kt", want: LanguageKotlin},
		{path: "src/index.swift", want: LanguageSwift},
		{path: "src/code.d", want: LanguageD},
		{path: "src/calc.dart", want: LanguageDart},
		{path: "src/config.el", want: LanguageElisp},
		{path: "src/query.ql", want: LanguageQL},
		{path: "src/contract.sol", want: LanguageSolidity},
		{path: "README.md", want: LanguageMarkdown},
		{path: "package.json", want: LanguageJSON},
		{path: "config.yaml", want: LanguageYAML},
		{path: "pyproject.toml", want: LanguageTOML},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.path, func(t *testing.T) {
			got, err := DetectLanguage(tt.path)
			if err != nil {
				t.Fatalf("DetectLanguage returned error: %v", err)
			}
			if got != tt.want {
				t.Fatalf("DetectLanguage got %q, want %q", got, tt.want)
			}
		})
	}

	unsupportedPaths := []string{"src/notes.txt", "src/data.bin", "src/archive.tar.gz"}
	for _, path := range unsupportedPaths {
		path := path
		t.Run(path, func(t *testing.T) {
			_, err := DetectLanguage(path)
			var unsupported *UnsupportedLanguageError
			if !errors.As(err, &unsupported) {
				t.Fatalf("DetectLanguage(%q) error = %T %v, want UnsupportedLanguageError", path, err, err)
			}
		})
	}
}

func TestDetectLanguageUnsupported(t *testing.T) {
	_, err := DetectLanguage("README.txt")
	if err == nil {
		t.Fatalf("expected error for unsupported extension")
	}

	var unsupported *UnsupportedLanguageError
	if !errors.As(err, &unsupported) {
		t.Fatalf("expected UnsupportedLanguageError, got %T", err)
	}
}

func TestResolveLoadsEmbeddedQuery(t *testing.T) {
	resolver := NewResolver(Options{})
	lang, query, err := resolver.Resolve("main.go")
	if err != nil {
		t.Fatalf("Resolve returned error: %v", err)
	}
	if lang != LanguageGo {
		t.Fatalf("Resolve language got %q, want %q", lang, LanguageGo)
	}
	if len(query) == 0 {
		t.Fatalf("expected embedded query content")
	}
}

func TestResolveLoadsEmbeddedQueryPHP(t *testing.T) {
	resolver := NewResolver(Options{})
	lang, query, err := resolver.Resolve("index.php")
	if err != nil {
		t.Fatalf("Resolve returned error: %v", err)
	}
	if lang != LanguagePHP {
		t.Fatalf("Resolve language got %q, want %q", lang, LanguagePHP)
	}
	if len(query) == 0 {
		t.Fatalf("expected embedded query content")
	}
}

func TestResolveLoadsEmbeddedQueryExpandedSet(t *testing.T) {
	resolver := NewResolver(Options{})
	tests := []struct {
		path string
		want Language
	}{
		{path: "main.java", want: LanguageJava},
		{path: "main.rs", want: LanguageRust},
		{path: "main.ts", want: LanguageTypeScript},
	}

	for _, tt := range tests {
		tt := tt
		t.Run(tt.path, func(t *testing.T) {
			lang, query, err := resolver.Resolve(tt.path)
			if err != nil {
				t.Fatalf("Resolve returned error: %v", err)
			}
			if lang != tt.want {
				t.Fatalf("Resolve language got %q, want %q", lang, tt.want)
			}
			if len(query) == 0 {
				t.Fatalf("expected embedded query content")
			}
		})
	}
}

func TestResolveUsesOverrideDirectoryFirst(t *testing.T) {
	dir := t.TempDir()
	override := "(identifier) @override"
	if err := os.WriteFile(filepath.Join(dir, "go.scm"), []byte(override), 0o644); err != nil {
		t.Fatalf("write override query: %v", err)
	}

	resolver := NewResolver(Options{QueryDir: dir})
	_, query, err := resolver.Resolve("main.go")
	if err != nil {
		t.Fatalf("Resolve returned error: %v", err)
	}
	if string(query) != override {
		t.Fatalf("expected override query, got %q", string(query))
	}
}

func TestLoadQueryMissingForUnknownLanguageKey(t *testing.T) {
	resolver := NewResolver(Options{})
	_, err := resolver.LoadQuery(Language("internal_test_missing"))
	if err == nil {
		t.Fatalf("expected missing query error")
	}

	var missing *MissingQueryError
	if !errors.As(err, &missing) {
		t.Fatalf("expected MissingQueryError, got %T", err)
	}
}

func TestMissingQueryIsNonFatalError(t *testing.T) {
	resolver := NewResolver(Options{})
	_, err := resolver.LoadQuery(Language("internal_test_missing"))
	if err == nil {
		t.Fatalf("expected error")
	}

	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("resolver panicked: %v", r)
		}
	}()

	var missing *MissingQueryError
	if !errors.As(err, &missing) {
		t.Fatalf("expected MissingQueryError, got %T", err)
	}
}
