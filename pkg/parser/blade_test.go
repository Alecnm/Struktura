package parser

import (
	"context"
	"testing"

	"github.com/alecnm/struktura/pkg/languages"
	"github.com/alecnm/struktura/pkg/model"
)

func TestParseBladeTemplate(t *testing.T) {
	engine := NewEngine(languages.NewResolver(languages.Options{}))
	source := []byte(`@extends('layouts.app')

@section('content')
  <x-alert type="warning">{{ $message }}</x-alert>
  @if($user && $user->isAdmin())
    <livewire:user-table :users="$users" />
  @endif
  @foreach($items as $item)
    {!! format_title($item) !!}
  @endforeach
  @php
    $title = format_title($page->title);
    function helper() {}
  @endphp
  @php($count = count($items))
  {{ $title }}
  @verbatim
    {{ ignoredVerbatim }}
  @endverbatim
@endsection
`)

	result, err := engine.ParseFile(context.Background(), "resources/views/pages/show.blade.php", source)
	if err != nil {
		t.Fatalf("ParseFile returned error: %v", err)
	}
	if result.Language != languages.LanguagePHP {
		t.Fatalf("language = %q, want php", result.Language)
	}
	has := func(kind model.TagKind, symbol string) bool {
		for _, tag := range result.Tags {
			if tag.Kind == kind && tag.Symbol == symbol {
				return true
			}
		}
		return false
	}
	for _, ref := range []string{"layouts.app", "x-alert", "livewire:user-table", "message", "user", "isAdmin", "items", "item", "format_title", "count", "title"} {
		if !has(model.KindRef, ref) {
			t.Errorf("missing Blade ref %q; tags=%+v", ref, result.Tags)
		}
	}
	if !has(model.KindDef, "helper") {
		t.Errorf("missing PHP definition from @php block; tags=%+v", result.Tags)
	}
	for _, tag := range result.Tags {
		if tag.Symbol == "ignoredVerbatim" {
			t.Errorf("verbatim content should be ignored: %+v", tag)
		}
	}
}

func TestParseBladeComponentDefinition(t *testing.T) {
	engine := NewEngine(languages.NewResolver(languages.Options{}))
	source := []byte(`<div class="alert">
  {{ $slot }}
</div>
`)
	result, err := engine.ParseFile(context.Background(), "resources/views/components/forms/alert.blade.php", source)
	if err != nil {
		t.Fatalf("ParseFile returned error: %v", err)
	}
	found := false
	for _, tag := range result.Tags {
		if tag.Kind == model.KindDef && tag.Symbol == "x-forms.alert" {
			found = true
			if tag.Line != 1 || tag.EndLine != 3 {
				t.Fatalf("component bounds = %d-%d, want 1-3", tag.Line, tag.EndLine)
			}
		}
	}
	if !found {
		t.Fatalf("missing Blade component definition x-forms.alert; tags=%+v", result.Tags)
	}
}
