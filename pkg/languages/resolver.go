package languages

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

//go:embed queries/*.scm
var embeddedQueries embed.FS

// Language is a canonical parser language identifier.
type Language string

const (
	LanguageArduino    Language = "arduino"
	LanguageC          Language = "c"
	LanguageCPP        Language = "cpp"
	LanguageCSharp     Language = "csharp"
	LanguageD          Language = "d"
	LanguageDart       Language = "dart"
	LanguageElisp      Language = "elisp"
	LanguageElixir     Language = "elixir"
	LanguageElm        Language = "elm"
	LanguageGo         Language = "go"
	LanguageHCL        Language = "hcl"
	LanguageJava       Language = "java"
	LanguagePython     Language = "python"
	LanguageJavaScript Language = "javascript"
	LanguageKotlin     Language = "kotlin"
	LanguageLua        Language = "lua"
	LanguageMarkdown   Language = "markdown"
	LanguageJSON       Language = "json"
	LanguageOCaml      Language = "ocaml"
	LanguageQL         Language = "ql"
	LanguageSolidity   Language = "solidity"
	LanguageTypeScript Language = "typescript"
	LanguageVue        Language = "vue"
	LanguagePHP        Language = "php"
	LanguageRuby       Language = "ruby"
	LanguageRust       Language = "rust"
	LanguageScala      Language = "scala"
	LanguageSwift      Language = "swift"
	LanguageTOML       Language = "toml"
	LanguageYAML       Language = "yaml"
)

var extensionToLanguage = map[string]Language{
	".ino":        LanguageArduino,
	".c":          LanguageC,
	".h":          LanguageC,
	".cpp":        LanguageCPP,
	".cc":         LanguageCPP,
	".cxx":        LanguageCPP,
	".hpp":        LanguageCPP,
	".cs":         LanguageCSharp,
	".d":          LanguageD,
	".dart":       LanguageDart,
	".el":         LanguageElisp,
	".ex":         LanguageElixir,
	".exs":        LanguageElixir,
	".elm":        LanguageElm,
	".go":         LanguageGo,
	".hcl":        LanguageHCL,
	".tf":         LanguageHCL,
	".java":       LanguageJava,
	".js":         LanguageJavaScript,
	".mjs":        LanguageJavaScript,
	".kts":        LanguageKotlin,
	".kt":         LanguageKotlin,
	".lua":        LanguageLua,
	".ml":         LanguageOCaml,
	".mli":        LanguageOCaml,
	".php":        LanguagePHP,
	".py":         LanguagePython,
	".ql":         LanguageQL,
	".rb":         LanguageRuby,
	".rs":         LanguageRust,
	".scala":      LanguageScala,
	".sol":        LanguageSolidity,
	".swift":      LanguageSwift,
	".ts":         LanguageTypeScript,
	".tsx":        LanguageTypeScript,
	".vue":        LanguageVue,
	".mts":        LanguageTypeScript,
	".properties": LanguageHCL,
	".md":         LanguageMarkdown,
	".markdown":   LanguageMarkdown,
	".json":       LanguageJSON,
	".toml":       LanguageTOML,
	".yaml":       LanguageYAML,
	".yml":        LanguageYAML,
}

// UnsupportedLanguageError signals a file extension not mapped to a known language.
type UnsupportedLanguageError struct {
	Path      string
	Extension string
}

func (e *UnsupportedLanguageError) Error() string {
	return fmt.Sprintf("unsupported language for %q (extension %q)", e.Path, e.Extension)
}

// MissingQueryError signals that no query file exists for a known language.
type MissingQueryError struct {
	Language Language
}

func (e *MissingQueryError) Error() string {
	return fmt.Sprintf("missing query file for language %q", e.Language)
}

// Options controls query resolver behavior.
type Options struct {
	QueryDir string
}

// Resolver handles extension-based language detection and query loading.
type Resolver struct {
	queryDir string
}

// NewResolver creates a resolver with optional query directory override.
func NewResolver(opts Options) Resolver {
	return Resolver{queryDir: strings.TrimSpace(opts.QueryDir)}
}

// DetectLanguage resolves canonical language identifier from file extension.
func DetectLanguage(path string) (Language, error) {
	ext := strings.ToLower(filepath.Ext(path))
	if lang, ok := extensionToLanguage[ext]; ok {
		return lang, nil
	}
	return "", &UnsupportedLanguageError{Path: path, Extension: ext}
}

// Resolve detects language and loads its query text.
func (r Resolver) Resolve(path string) (Language, []byte, error) {
	lang, err := DetectLanguage(path)
	if err != nil {
		return "", nil, err
	}

	query, err := r.LoadQuery(lang)
	if err != nil {
		return "", nil, err
	}
	return lang, query, nil
}

// LoadQuery loads query content for a known language from override directory,
// then falls back to embedded queries.
func (r Resolver) LoadQuery(language Language) ([]byte, error) {
	name := fmt.Sprintf("%s.scm", language)

	if r.queryDir != "" {
		// Query overrides come from trusted configuration, not repository
		// discovery. Do not apply repository-root containment or size caps here.
		overridePath := filepath.Join(r.queryDir, name)
		data, err := os.ReadFile(overridePath)
		if err == nil {
			return data, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("read query override %q: %w", overridePath, err)
		}
	}

	embeddedPath := filepath.ToSlash(filepath.Join("queries", name))
	data, err := embeddedQueries.ReadFile(embeddedPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, &MissingQueryError{Language: language}
		}
		return nil, fmt.Errorf("read embedded query %q: %w", embeddedPath, err)
	}
	return data, nil
}
