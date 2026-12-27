package graph

import (
	"slices"
	"strings"

	"github.com/alecnm/struktura/pkg/languages"
	"github.com/alecnm/struktura/pkg/model"
	"github.com/alecnm/struktura/pkg/parser"
)

type methodTypeKey struct {
	language languages.Language
	dir      string
	name     string
}

type languageTypeIndex struct {
	interfaces      map[methodTypeKey]map[string]struct{}
	concrete        map[methodTypeKey]map[string]struct{}
	interfaceKeys   []methodTypeKey
	concreteKeys    []methodTypeKey
	implementations map[methodTypeKey]map[methodTypeKey]struct{}
}

func buildLanguageTypeIndexes(results []parser.FileResult) map[languages.Language]*languageTypeIndex {
	indexes := make(map[languages.Language]*languageTypeIndex)
	for _, result := range results {
		if result.Language == "" || result.Language == languages.LanguageGo {
			continue
		}
		dir := slashDir(slashPath(result.Path))
		for _, tag := range result.Tags {
			if tag.Kind != model.KindDef || tag.Receiver == "" {
				continue
			}
			index := indexes[result.Language]
			if index == nil {
				index = &languageTypeIndex{
					interfaces: make(map[methodTypeKey]map[string]struct{}),
					concrete:   make(map[methodTypeKey]map[string]struct{}),
				}
				indexes[result.Language] = index
			}
			key := methodTypeKey{language: result.Language, dir: dir, name: tag.Receiver}
			if tag.Interface {
				addMethodSet(index.interfaces, key, tag.Symbol)
			} else {
				addMethodSet(index.concrete, key, tag.Symbol)
			}
		}
	}
	for _, index := range indexes {
		index.interfaceKeys = sortedMethodTypeKeys(index.interfaces)
		index.concreteKeys = sortedMethodTypeKeys(index.concrete)
		index.implementations = buildMethodImplementations(index.interfaceKeys, index.interfaces, index.concreteKeys, index.concrete)
	}
	return indexes
}

func addMethodSet(index map[methodTypeKey]map[string]struct{}, key methodTypeKey, method string) {
	if index[key] == nil {
		index[key] = make(map[string]struct{})
	}
	index[key][method] = struct{}{}
}

func sortedMethodTypeKeys(index map[methodTypeKey]map[string]struct{}) []methodTypeKey {
	keys := make([]methodTypeKey, 0, len(index))
	for key := range index {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b methodTypeKey) int {
		if c := strings.Compare(string(a.language), string(b.language)); c != 0 {
			return c
		}
		if c := strings.Compare(a.dir, b.dir); c != 0 {
			return c
		}
		return strings.Compare(a.name, b.name)
	})
	return keys
}

func buildMethodImplementations(
	interfaceKeys []methodTypeKey,
	interfaces map[methodTypeKey]map[string]struct{},
	concreteKeys []methodTypeKey,
	concrete map[methodTypeKey]map[string]struct{},
) map[methodTypeKey]map[methodTypeKey]struct{} {
	implementations := make(map[methodTypeKey]map[methodTypeKey]struct{})
	for _, interfaceKey := range interfaceKeys {
		required := interfaces[interfaceKey]
		if len(required) == 0 {
			continue
		}
		for _, concreteKey := range concreteKeys {
			if concreteKey.language != interfaceKey.language {
				continue
			}
			if !hasAllMethods(concrete[concreteKey], required) {
				continue
			}
			if implementations[interfaceKey] == nil {
				implementations[interfaceKey] = make(map[methodTypeKey]struct{})
			}
			implementations[interfaceKey][concreteKey] = struct{}{}
		}
	}
	return implementations
}

func matchMethodTypeKeys(keys []methodTypeKey, name, localDir string) []methodTypeKey {
	matches := make([]methodTypeKey, 0, 2)
	for _, key := range keys {
		if key.name == name {
			matches = append(matches, key)
		}
	}
	if len(matches) <= 1 {
		return matches
	}
	local := make([]methodTypeKey, 0, 1)
	for _, key := range matches {
		if key.dir == localDir {
			local = append(local, key)
		}
	}
	if len(local) == 1 {
		return local
	}
	return matches
}

func (r refResolver) resolveLanguageTypedMethod(result parser.FileResult, typeName string, defs []definition) []definition {
	index := r.languageTypes[result.Language]
	if index == nil {
		return nil
	}
	localDir := slashDir(slashPath(result.Path))

	if matched := matchMethodTypeKeys(index.interfaceKeys, typeName, localDir); len(matched) == 1 {
		interfaceKey := matched[0]
		implementations := index.implementations[interfaceKey]
		scoped := make([]definition, 0, len(defs))
		for _, def := range defs {
			if def.language != result.Language || def.receiver == "" {
				continue
			}
			key := methodTypeKey{
				language: result.Language,
				dir:      slashDir(slashPath(def.path)),
				name:     def.receiver,
			}
			if def.interfaceMethod {
				if key == interfaceKey {
					scoped = append(scoped, def)
				}
				continue
			}
			if _, ok := implementations[key]; ok {
				scoped = append(scoped, def)
			}
		}
		if len(scoped) > 0 {
			return scoped
		}
	}

	if matched := matchMethodTypeKeys(index.concreteKeys, typeName, localDir); len(matched) == 1 {
		concreteKey := matched[0]
		scoped := make([]definition, 0, len(defs))
		for _, def := range defs {
			if def.language != result.Language || def.interfaceMethod || def.receiver != concreteKey.name {
				continue
			}
			if slashDir(slashPath(def.path)) == concreteKey.dir {
				scoped = append(scoped, def)
			}
		}
		if len(scoped) > 0 {
			return scoped
		}
	}
	return nil
}
