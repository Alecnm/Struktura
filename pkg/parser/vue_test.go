package parser

import (
	"context"
	"strings"
	"testing"

	"github.com/alecnm/struktura/pkg/languages"
	"github.com/alecnm/struktura/pkg/model"
)

func TestParseVueSingleFileComponent(t *testing.T) {
	engine := NewEngine(languages.NewResolver(languages.Options{}))
	source := []byte(`<template>
  <TransitionGroup name="flash">
    <Message v-for="x in xs" :key="x" />
  </TransitionGroup>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import Message from 'primevue/message'

const count = ref(0)
const increment = () => {
  count.value++
}
function reset() {}
</script>

<style scoped>
.x { color: red; }
</style>
`)

	result, err := engine.ParseFile(context.Background(), "packages/ui/src/components/FlashMessage.vue", source)
	if err != nil {
		t.Fatalf("ParseFile returned error: %v", err)
	}
	if result.Language != languages.LanguageVue {
		t.Fatalf("language = %q, want %q", result.Language, languages.LanguageVue)
	}

	findTag := func(kind model.TagKind, symbol string) (model.Tag, bool) {
		for _, tag := range result.Tags {
			if tag.Kind == kind && tag.Symbol == symbol {
				return tag, true
			}
		}
		return model.Tag{}, false
	}

	component, ok := findTag(model.KindDef, "FlashMessage")
	if !ok {
		t.Fatalf("missing component definition FlashMessage; tags=%+v", result.Tags)
	}
	if component.Line != 8 || component.EndLine != 15 {
		t.Fatalf("component range = %d-%d, want 8-15", component.Line, component.EndLine)
	}
	if _, ok := findTag(model.KindDef, "increment"); !ok {
		t.Fatalf("missing script-setup variable definition increment; tags=%+v", result.Tags)
	}
	if _, ok := findTag(model.KindDef, "reset"); !ok {
		t.Fatalf("missing function definition reset; tags=%+v", result.Tags)
	}
	messageTag, ok := findTag(model.KindRef, "Message")
	if !ok {
		t.Fatalf("missing template reference Message; tags=%+v", result.Tags)
	}
	if messageTag.Line != 3 {
		t.Fatalf("Message template ref line = %d, want 3", messageTag.Line)
	}
	if _, ok := findTag(model.KindRef, "TransitionGroup"); !ok {
		t.Fatalf("missing template reference TransitionGroup; tags=%+v", result.Tags)
	}

	aliases := make(map[string]bool)
	for _, imp := range result.Imports {
		aliases[imp.Alias] = true
	}
	for _, want := range []string{"computed", "ref", "Message"} {
		if !aliases[want] {
			t.Fatalf("missing import alias %q in %+v", want, result.Imports)
		}
	}

	tc, treeContext, err := engine.ParseFileWithTreeContext(context.Background(), "FlashMessage.vue", source)
	if err != nil {
		t.Fatalf("ParseFileWithTreeContext returned error: %v", err)
	}
	if treeContext == nil {
		t.Fatal("expected non-nil TreeContext for Vue component")
	}
	if len(tc.Tags) == 0 {
		t.Fatal("expected tags from ParseFileWithTreeContext")
	}
	out := treeContext.FormatWithLOIs([]int{15})
	if !strings.Contains(out, "function reset()") {
		t.Fatalf("TreeContext output missing script content at original line:\n%s", out)
	}
}

func TestVueComponentNameFallback(t *testing.T) {
	t.Parallel()

	if got := vueComponentName("packages/ui/src/components/FlashMessage.vue"); got != "FlashMessage" {
		t.Fatalf("vueComponentName(FlashMessage.vue) = %q", got)
	}
	if got := vueComponentName("resources/js/pages/Ticket/index.vue"); got != "Ticket" {
		t.Fatalf("vueComponentName(Ticket/index.vue) = %q", got)
	}
}
