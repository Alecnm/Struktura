package graph

import (
	pathpkg "path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/alecnm/struktura/pkg/languages"
	"github.com/alecnm/struktura/pkg/model"
	"github.com/alecnm/struktura/pkg/parser"
)

type definition struct {
	path            string
	language        languages.Language
	receiver        string
	interfaceMethod bool
}

type pythonModuleEntry struct {
	key  string
	path string
}

type goTypeKey struct {
	dir  string
	name string
}

type refResolver struct {
	goDirs            []string
	goInterfaces      map[goTypeKey]map[string]struct{}
	goConcrete        map[goTypeKey]map[string]struct{}
	goInterfaceKeys   []goTypeKey
	goConcreteKeys    []goTypeKey
	goImplementations map[goTypeKey]map[goTypeKey]struct{}
	pythonFiles       []pythonModuleEntry
	scriptFiles       map[string]struct{}
	phpFiles          []pythonModuleEntry
	moduleFiles       map[languages.Language][]pythonModuleEntry
	languageTypes     map[languages.Language]*languageTypeIndex
}

func newRefResolver(results []parser.FileResult) refResolver {
	goDirSet := make(map[string]struct{})
	goInterfaces := make(map[goTypeKey]map[string]struct{})
	goConcrete := make(map[goTypeKey]map[string]struct{})
	pythonFiles := make([]pythonModuleEntry, 0)
	scriptFiles := make(map[string]struct{})
	phpFiles := make([]pythonModuleEntry, 0)
	moduleFiles := make(map[languages.Language][]pythonModuleEntry)
	for _, result := range results {
		path := slashPath(result.Path)
		dir := slashDir(path)
		switch result.Language {
		case languages.LanguageGo:
			if dir != "" {
				goDirSet[dir] = struct{}{}
			}
			for _, tag := range result.Tags {
				if tag.Kind != model.KindDef || tag.Receiver == "" {
					continue
				}
				key := goTypeKey{dir: dir, name: tag.Receiver}
				if tag.Interface {
					addGoMethod(goInterfaces, key, tag.Symbol)
				} else {
					addGoMethod(goConcrete, key, tag.Symbol)
				}
			}
		case languages.LanguagePython:
			key := strings.TrimSuffix(path, pathpkg.Ext(path))
			pythonFiles = append(pythonFiles, pythonModuleEntry{key: key, path: path})
		case languages.LanguageJavaScript, languages.LanguageTypeScript, languages.LanguageVue:
			scriptFiles[path] = struct{}{}
		case languages.LanguagePHP:
			key := strings.ToLower(strings.TrimSuffix(path, pathpkg.Ext(path)))
			phpFiles = append(phpFiles, pythonModuleEntry{key: key, path: path})
		case languages.LanguageJava, languages.LanguageCSharp, languages.LanguageKotlin, languages.LanguageRust:
			key := strings.TrimSuffix(path, pathpkg.Ext(path))
			moduleFiles[result.Language] = append(moduleFiles[result.Language], pythonModuleEntry{key: key, path: path})
		}
	}

	goDirs := make([]string, 0, len(goDirSet))
	for dir := range goDirSet {
		goDirs = append(goDirs, dir)
	}
	slices.Sort(goDirs)

	slices.SortFunc(pythonFiles, func(a, b pythonModuleEntry) int {
		if c := strings.Compare(a.key, b.key); c != 0 {
			return c
		}
		return strings.Compare(a.path, b.path)
	})
	slices.SortFunc(phpFiles, func(a, b pythonModuleEntry) int {
		if c := strings.Compare(a.key, b.key); c != 0 {
			return c
		}
		return strings.Compare(a.path, b.path)
	})
	for lang := range moduleFiles {
		entries := moduleFiles[lang]
		slices.SortFunc(entries, func(a, b pythonModuleEntry) int {
			if c := strings.Compare(a.key, b.key); c != 0 {
				return c
			}
			return strings.Compare(a.path, b.path)
		})
		moduleFiles[lang] = entries
	}

	goInterfaceKeys := sortedGoTypeKeys(goInterfaces)
	goConcreteKeys := sortedGoTypeKeys(goConcrete)
	goImplementations := buildGoImplementations(goInterfaceKeys, goInterfaces, goConcreteKeys, goConcrete)

	return refResolver{
		goDirs:            goDirs,
		goInterfaces:      goInterfaces,
		goConcrete:        goConcrete,
		goInterfaceKeys:   goInterfaceKeys,
		goConcreteKeys:    goConcreteKeys,
		goImplementations: goImplementations,
		pythonFiles:       pythonFiles,
		scriptFiles:       scriptFiles,
		phpFiles:          phpFiles,
		moduleFiles:       moduleFiles,
		languageTypes:     buildLanguageTypeIndexes(results),
	}
}

func addGoMethod(index map[goTypeKey]map[string]struct{}, key goTypeKey, method string) {
	if index[key] == nil {
		index[key] = make(map[string]struct{})
	}
	index[key][method] = struct{}{}
}

func sortedGoTypeKeys(index map[goTypeKey]map[string]struct{}) []goTypeKey {
	keys := make([]goTypeKey, 0, len(index))
	for key := range index {
		keys = append(keys, key)
	}
	slices.SortFunc(keys, func(a, b goTypeKey) int {
		if c := strings.Compare(a.dir, b.dir); c != 0 {
			return c
		}
		return strings.Compare(a.name, b.name)
	})
	return keys
}

func buildGoImplementations(
	interfaceKeys []goTypeKey,
	interfaces map[goTypeKey]map[string]struct{},
	concreteKeys []goTypeKey,
	concrete map[goTypeKey]map[string]struct{},
) map[goTypeKey]map[goTypeKey]struct{} {
	implementations := make(map[goTypeKey]map[goTypeKey]struct{})
	for _, interfaceKey := range interfaceKeys {
		interfaceMethods := interfaces[interfaceKey]
		if len(interfaceMethods) == 0 {
			continue
		}
		for _, concreteKey := range concreteKeys {
			if !hasAllMethods(concrete[concreteKey], interfaceMethods) {
				continue
			}
			if implementations[interfaceKey] == nil {
				implementations[interfaceKey] = make(map[goTypeKey]struct{})
			}
			implementations[interfaceKey][concreteKey] = struct{}{}
		}
	}
	return implementations
}

func hasAllMethods(methods, required map[string]struct{}) bool {
	for name := range required {
		if _, ok := methods[name]; !ok {
			return false
		}
	}
	return true
}

func (r refResolver) resolve(result parser.FileResult, tag model.Tag, defIndex map[string][]definition) []definition {
	symbol := tag.Symbol
	switch result.Language {
	case languages.LanguagePython, languages.LanguageJavaScript, languages.LanguageTypeScript, languages.LanguageVue:
		if tag.Qualifier == "" {
			for _, imp := range result.Imports {
				if imp.Alias == tag.Symbol && imp.Symbol != "" {
					symbol = imp.Symbol
					break
				}
			}
		}
	}
	defs := filterDefinitionsByScriptFamily(defIndex[symbol], result.Language)
	if len(defs) == 0 {
		return defs
	}
	switch result.Language {
	case languages.LanguageGo:
		return r.resolveGo(result, tag, defs)
	case languages.LanguagePython:
		return r.resolvePython(result, tag, defs)
	case languages.LanguageJavaScript, languages.LanguageTypeScript, languages.LanguageVue:
		return r.resolveScript(result, tag, defs)
	case languages.LanguagePHP:
		return r.resolvePHP(result, tag, defs)
	case languages.LanguageJava, languages.LanguageCSharp, languages.LanguageKotlin, languages.LanguageRust:
		return r.resolveModuleLanguage(result, tag, defs)
	default:
		return defs
	}
}

func (r refResolver) resolveGo(result parser.FileResult, tag model.Tag, defs []definition) []definition {
	localDir := slashDir(slashPath(result.Path))
	if tag.Qualifier != "" {
		for _, imp := range result.Imports {
			if imp.Alias != tag.Qualifier {
				continue
			}
			if dir := r.resolveGoModule(imp.Path); dir != "" {
				if scoped := filterPackageDefinitions(defs, dir); len(scoped) > 0 {
					return scoped
				}
			}
		}
		if boundType, ok := lookupTypeBinding(result.TypeBindings, tag.Qualifier); ok {
			if scoped := r.resolveGoTypedMethod(result, boundType, defs); len(scoped) > 0 {
				return scoped
			}
		}
	}
	if scoped := filterPackageDefinitions(defs, localDir); len(scoped) > 0 {
		return scoped
	}
	return defs
}

func (r refResolver) resolveGoTypedMethod(result parser.FileResult, typeName string, defs []definition) []definition {
	localDir := slashDir(slashPath(result.Path))
	if matched := matchGoTypeKeys(r.goInterfaceKeys, typeName, localDir); len(matched) == 1 {
		interfaceKey := matched[0]
		implementations := r.goImplementations[interfaceKey]
		scoped := make([]definition, 0)
		for _, def := range defs {
			dir := slashDir(slashPath(def.path))
			if def.receiver == "" {
				continue
			}
			key := goTypeKey{dir: dir, name: def.receiver}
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

	if matched := matchGoTypeKeys(r.goConcreteKeys, typeName, localDir); len(matched) == 1 {
		concreteKey := matched[0]
		scoped := make([]definition, 0, len(defs))
		for _, def := range defs {
			if def.interfaceMethod || def.receiver != concreteKey.name {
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

func matchGoTypeKeys(keys []goTypeKey, name, localDir string) []goTypeKey {
	matches := make([]goTypeKey, 0, 2)
	for _, key := range keys {
		if key.name == name {
			matches = append(matches, key)
		}
	}
	if len(matches) <= 1 {
		return matches
	}
	localMatches := make([]goTypeKey, 0, 1)
	for _, key := range matches {
		if key.dir == localDir {
			localMatches = append(localMatches, key)
		}
	}
	if len(localMatches) == 1 {
		return localMatches
	}
	return matches
}

func lookupTypeBinding(bindings []model.TypeBinding, name string) (string, bool) {
	for _, binding := range bindings {
		if binding.Name == name && binding.Type != "" {
			return binding.Type, true
		}
	}
	return "", false
}

func (r refResolver) resolvePython(result parser.FileResult, tag model.Tag, defs []definition) []definition {
	localDir := slashDir(slashPath(result.Path))
	if tag.Qualifier != "" {
		for _, imp := range result.Imports {
			if imp.Alias != tag.Qualifier || imp.Symbol != "" {
				continue
			}
			if file := r.resolvePythonModule(imp.Path); file != "" {
				if scoped := filterDefinitionsByFile(defs, file); len(scoped) > 0 {
					return scoped
				}
			}
		}
	} else {
		for _, imp := range result.Imports {
			if imp.Symbol == "" || imp.Alias != tag.Symbol {
				continue
			}
			if file := r.resolvePythonModule(imp.Path); file != "" {
				if scoped := filterDefinitionsByFile(defs, file); len(scoped) > 0 {
					return scoped
				}
			}
		}
	}
	if scoped := filterDefinitionsByDir(defs, localDir); len(scoped) > 0 {
		return scoped
	}
	return defs
}

func (r refResolver) resolveScript(result parser.FileResult, tag model.Tag, defs []definition) []definition {
	localDir := slashDir(slashPath(result.Path))
	if tag.Qualifier != "" {
		for _, imp := range result.Imports {
			if imp.Alias != tag.Qualifier {
				continue
			}
			if file := r.resolveScriptModule(result.Path, imp.Path); file != "" {
				if scoped := filterDefinitionsByFile(defs, file); len(scoped) > 0 {
					return scoped
				}
			}
		}
	} else {
		for _, imp := range result.Imports {
			if imp.Alias != tag.Symbol {
				continue
			}
			if file := r.resolveScriptModule(result.Path, imp.Path); file != "" {
				if scoped := filterDefinitionsByFile(defs, file); len(scoped) > 0 {
					return scoped
				}
			}
		}
	}
	if scoped := filterDefinitionsByDir(defs, localDir); len(scoped) > 0 {
		return scoped
	}
	return defs
}

func (r refResolver) resolveScriptModule(sourcePath, module string) string {
	module = strings.TrimSpace(module)
	if module == "" || (!strings.HasPrefix(module, "./") && !strings.HasPrefix(module, "../")) {
		return ""
	}
	baseDir := slashDir(slashPath(sourcePath))
	target := pathpkg.Clean(pathpkg.Join(baseDir, module))
	if target == ".." || strings.HasPrefix(target, "../") || strings.HasPrefix(target, "/") {
		return ""
	}
	candidates := []string{target}
	extensions := []string{".ts", ".tsx", ".mts", ".js", ".mjs", ".vue"}
	for _, ext := range extensions {
		candidates = append(candidates, target+ext)
	}
	for _, ext := range extensions {
		candidates = append(candidates, pathpkg.Join(target, "index"+ext))
	}
	for _, candidate := range candidates {
		if _, ok := r.scriptFiles[candidate]; ok {
			return candidate
		}
	}
	return ""
}

func (r refResolver) resolvePHP(result parser.FileResult, tag model.Tag, defs []definition) []definition {
	localDir := slashDir(slashPath(result.Path))
	if tag.Qualifier != "" {
		if boundType, ok := lookupTypeBinding(result.TypeBindings, tag.Qualifier); ok {
			if scoped := r.resolveLanguageTypedMethod(result, boundType, defs); len(scoped) > 0 {
				return scoped
			}
		}
		qualifier := strings.TrimSpace(tag.Qualifier)
		if strings.Contains(qualifier, `\`) {
			if file := r.resolvePHPModule(qualifier); file != "" {
				if scoped := filterDefinitionsByFile(defs, file); len(scoped) > 0 {
					return scoped
				}
			}
		}
		for _, imp := range result.Imports {
			if !strings.EqualFold(imp.Alias, qualifier) {
				continue
			}
			if file := r.resolvePHPModule(imp.Path); file != "" {
				if scoped := filterDefinitionsByFile(defs, file); len(scoped) > 0 {
					return scoped
				}
			}
		}
	}
	if scoped := filterDefinitionsByDir(defs, localDir); len(scoped) > 0 {
		return scoped
	}
	return defs
}

func (r refResolver) resolvePHPModule(module string) string {
	module = strings.Trim(module, `\`)
	if module == "" {
		return ""
	}
	moduleKey := strings.ToLower(strings.ReplaceAll(module, `\`, "/"))

	bestKey := ""
	bestPath := ""
	ambiguous := false
	for _, entry := range r.phpFiles {
		if entry.key != moduleKey && !strings.HasSuffix(entry.key, "/"+moduleKey) {
			continue
		}
		if len(entry.key) > len(bestKey) {
			bestKey = entry.key
			bestPath = entry.path
			ambiguous = false
			continue
		}
		if len(entry.key) == len(bestKey) && entry.path != bestPath {
			ambiguous = true
		}
	}
	if ambiguous {
		return ""
	}
	return bestPath
}

func (r refResolver) resolveGoModule(module string) string {
	module = strings.Trim(strings.TrimSpace(module), `/`)
	if module == "" {
		return ""
	}

	best := ""
	for _, dir := range r.goDirs {
		if dir == "." || dir == "" {
			continue
		}
		if module == dir || strings.HasSuffix(module, "/"+dir) {
			if len(dir) > len(best) {
				best = dir
			}
		}
	}
	if best != "" {
		return best
	}

	leaf := pathpkg.Base(module)
	if leaf == "" || leaf == "." {
		return ""
	}
	matched := ""
	for _, dir := range r.goDirs {
		if pathpkg.Base(dir) != leaf {
			continue
		}
		if matched != "" {
			return ""
		}
		matched = dir
	}
	return matched
}

func (r refResolver) resolvePythonModule(module string) string {
	module = strings.TrimSpace(module)
	module = strings.TrimLeft(module, ".")
	if module == "" {
		return ""
	}
	moduleKey := strings.ReplaceAll(module, ".", "/")

	bestKey := ""
	bestPath := ""
	ambiguous := false
	for _, entry := range r.pythonFiles {
		if entry.key != moduleKey && !strings.HasSuffix(entry.key, "/"+moduleKey) {
			continue
		}
		if len(entry.key) > len(bestKey) {
			bestKey = entry.key
			bestPath = entry.path
			ambiguous = false
			continue
		}
		if len(entry.key) == len(bestKey) && entry.path != bestPath {
			ambiguous = true
		}
	}
	if ambiguous {
		return ""
	}
	return bestPath
}

func filterPackageDefinitions(defs []definition, dir string) []definition {
	out := make([]definition, 0, len(defs))
	functions := make([]definition, 0, len(defs))
	for _, def := range defs {
		if slashDir(slashPath(def.path)) != dir {
			continue
		}
		out = append(out, def)
		if def.receiver == "" && !def.interfaceMethod {
			functions = append(functions, def)
		}
	}
	if len(functions) > 0 {
		return functions
	}
	return out
}

func filterDefinitionsByDir(defs []definition, dir string) []definition {
	out := make([]definition, 0, len(defs))
	for _, def := range defs {
		if slashDir(slashPath(def.path)) == dir {
			out = append(out, def)
		}
	}
	return out
}

func filterDefinitionsByFile(defs []definition, file string) []definition {
	out := make([]definition, 0, len(defs))
	for _, def := range defs {
		if slashPath(def.path) == file {
			out = append(out, def)
		}
	}
	return out
}

func filterDefinitionsByLanguage(defs []definition, lang languages.Language) []definition {
	out := make([]definition, 0, len(defs))
	for _, def := range defs {
		if def.language == lang {
			out = append(out, def)
		}
	}
	return out
}

func isScriptLanguage(lang languages.Language) bool {
	return lang == languages.LanguageJavaScript || lang == languages.LanguageTypeScript || lang == languages.LanguageVue
}

func filterDefinitionsByScriptFamily(defs []definition, lang languages.Language) []definition {
	if !isScriptLanguage(lang) {
		return filterDefinitionsByLanguage(defs, lang)
	}
	out := make([]definition, 0, len(defs))
	for _, def := range defs {
		if isScriptLanguage(def.language) {
			out = append(out, def)
		}
	}
	return out
}

func (r refResolver) resolveModuleLanguage(result parser.FileResult, tag model.Tag, defs []definition) []definition {
	localDir := slashDir(slashPath(result.Path))
	if tag.Qualifier != "" {
		for _, imp := range result.Imports {
			if imp.Alias != tag.Qualifier {
				continue
			}
			if file := r.resolveLanguageModule(result.Language, imp.Path); file != "" {
				if scoped := filterDefinitionsByFile(defs, file); len(scoped) > 0 {
					return scoped
				}
			}
		}
		if boundType, ok := lookupTypeBinding(result.TypeBindings, tag.Qualifier); ok {
			if scoped := r.resolveLanguageTypedMethod(result, boundType, defs); len(scoped) > 0 {
				return scoped
			}
		}
	} else {
		for _, imp := range result.Imports {
			if imp.Symbol == "" || imp.Alias != tag.Symbol {
				continue
			}
			if file := r.resolveLanguageModule(result.Language, imp.Path); file != "" {
				if scoped := filterDefinitionsByFile(defs, file); len(scoped) > 0 {
					return scoped
				}
			}
		}
	}
	if result.Language == languages.LanguageRust {
		if scoped := filterDefinitionsByFile(defs, slashPath(result.Path)); len(scoped) > 0 {
			return scoped
		}
	}
	if scoped := filterDefinitionsByDir(defs, localDir); len(scoped) > 0 {
		return scoped
	}
	return defs
}

func (r refResolver) resolveLanguageModule(lang languages.Language, module string) string {
	entries := r.moduleFiles[lang]
	if len(entries) == 0 {
		return ""
	}
	module = strings.TrimSpace(module)
	if module == "" {
		return ""
	}
	var moduleKey string
	switch lang {
	case languages.LanguageRust:
		module = strings.TrimPrefix(module, "crate::")
		module = strings.TrimPrefix(module, "self::")
		moduleKey = strings.ReplaceAll(module, "::", "/")
	case languages.LanguageJava, languages.LanguageCSharp, languages.LanguageKotlin:
		moduleKey = strings.ReplaceAll(module, ".", "/")
	default:
		return ""
	}
	moduleKey = strings.Trim(moduleKey, "/")
	if moduleKey == "" {
		return ""
	}
	return resolveUniqueModuleEntry(moduleKey, entries)
}

func resolveUniqueModuleEntry(moduleKey string, entries []pythonModuleEntry) string {
	bestKey := ""
	bestPath := ""
	ambiguous := false
	for _, entry := range entries {
		if entry.key != moduleKey && !strings.HasSuffix(entry.key, "/"+moduleKey) {
			continue
		}
		if len(entry.key) > len(bestKey) {
			bestKey = entry.key
			bestPath = entry.path
			ambiguous = false
			continue
		}
		if len(entry.key) == len(bestKey) && entry.path != bestPath {
			ambiguous = true
		}
	}
	if ambiguous {
		return ""
	}
	return bestPath
}

func slashPath(path string) string {
	return filepath.ToSlash(path)
}

func slashDir(path string) string {
	return pathpkg.Dir(pathpkg.Clean(slashPath(path)))
}
