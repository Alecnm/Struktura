package parser

import (
	"context"
	"testing"

	"github.com/alecnm/struktura/pkg/languages"
	"github.com/alecnm/struktura/pkg/model"
)

func TestParseConfigAndDocumentationLanguages(t *testing.T) {
	t.Parallel()

	engine := NewEngine(languages.NewResolver(languages.Options{}))
	defer engine.Close()

	tests := []struct {
		name      string
		path      string
		source    string
		wantLang  languages.Language
		wantDefs  []string
		wantCount int
	}{
		{
			name:     "json",
			path:     "config.json",
			source:   "{\n  \"name\": \"demo\",\n  \"scripts\": {\"build\": \"go build\"}\n}\n",
			wantLang: languages.LanguageJSON,
			wantDefs: []string{"name", "scripts", "build"},
		},
		{
			name:     "yaml",
			path:     "config.yaml",
			source:   "name: demo\n\"quoted-key\": value\n'single': 1\nservices:\n  web:\n    image: nginx\n",
			wantLang: languages.LanguageYAML,
			wantDefs: []string{"name", "quoted-key", "single", "services", "web", "image"},
		},
		{
			name:     "toml",
			path:     "config.toml",
			source:   "name = \"demo\"\n\"quoted-key\" = 1\n[server.http]\nport = 8080\n[[jobs]]\nname = \"a\"\n",
			wantLang: languages.LanguageTOML,
			wantDefs: []string{"name", "quoted-key", "server.http", "port", "jobs"},
		},
		{
			name:     "markdown",
			path:     "README.md",
			source:   "# Title\n\n## Section One\n\nText.\n",
			wantLang: languages.LanguageMarkdown,
			wantDefs: []string{"Title", "Section One"},
		},
	}
	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			result, err := engine.ParseFile(context.Background(), tc.path, []byte(tc.source))
			if err != nil {
				t.Fatalf("ParseFile returned error: %v", err)
			}
			if result.Language != tc.wantLang {
				t.Fatalf("language = %q, want %q", result.Language, tc.wantLang)
			}
			defs := make(map[string]bool)
			for _, tag := range result.Tags {
				if tag.Kind == model.KindDef {
					defs[tag.Symbol] = true
				}
			}
			for _, want := range tc.wantDefs {
				if !defs[want] {
					t.Errorf("missing definition %q; tags=%+v", want, result.Tags)
				}
			}
			if len(result.Tags) == 0 {
				t.Fatalf("no tags produced for %s", tc.name)
			}
		})
	}
}
