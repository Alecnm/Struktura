package graph

import (
	"testing"

	"github.com/alecnm/struktura/pkg/languages"
	"github.com/alecnm/struktura/pkg/model"
	"github.com/alecnm/struktura/pkg/parser"
)

func TestBuildResolvesVueImportsAndTemplateRefs(t *testing.T) {
	t.Parallel()

	results := []parser.FileResult{
		{
			Path:     "packages/ui/src/components/Child.vue",
			Language: languages.LanguageVue,
			Tags:     []model.Tag{{Kind: model.KindDef, Symbol: "Child"}},
		},
		{
			Path:     "packages/ui/src/components/Parent.vue",
			Language: languages.LanguageVue,
			Imports:  []model.Import{{Alias: "Child", Path: "./Child.vue", Symbol: "Child"}},
			Tags:     []model.Tag{{Kind: model.KindRef, Symbol: "Child"}},
		},
		{
			Path:     "packages/utils/src/composables/useTheme.ts",
			Language: languages.LanguageTypeScript,
			Tags:     []model.Tag{{Kind: model.KindDef, Symbol: "useTheme"}},
		},
		{
			Path:     "packages/ui/src/components/DarkModeToggle.vue",
			Language: languages.LanguageVue,
			Imports:  []model.Import{{Alias: "useTheme", Path: "../composables/useTheme.js", Symbol: "useTheme"}},
			Tags:     []model.Tag{{Kind: model.KindRef, Symbol: "useTheme"}},
		},
	}

	g := Build(results)
	if !g.HasEdge("packages/ui/src/components/Parent.vue", "packages/ui/src/components/Child.vue") {
		t.Fatalf("missing Vue component edge; edges=%+v", g.Edges("packages/ui/src/components/Parent.vue"))
	}
	if !g.HasEdge("packages/ui/src/components/DarkModeToggle.vue", "packages/utils/src/composables/useTheme.ts") {
		t.Fatalf("missing Vue-to-TS edge; edges=%+v", g.Edges("packages/ui/src/components/DarkModeToggle.vue"))
	}
}
