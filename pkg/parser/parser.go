package parser

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"slices"
	"strings"
	"sync"

	tsc "github.com/alexaandru/go-sitter-forest/c"
	tscsharp "github.com/alexaandru/go-sitter-forest/c_sharp"
	tscpp "github.com/alexaandru/go-sitter-forest/cpp"
	tsd "github.com/alexaandru/go-sitter-forest/d"
	tsdart "github.com/alexaandru/go-sitter-forest/dart"
	tselisp "github.com/alexaandru/go-sitter-forest/elisp"
	tselixir "github.com/alexaandru/go-sitter-forest/elixir"
	tselm "github.com/alexaandru/go-sitter-forest/elm"
	tsgolang "github.com/alexaandru/go-sitter-forest/go"
	tshcl "github.com/alexaandru/go-sitter-forest/hcl"
	tsjava "github.com/alexaandru/go-sitter-forest/java"
	tsjavascript "github.com/alexaandru/go-sitter-forest/javascript"
	tsjson "github.com/alexaandru/go-sitter-forest/json"
	tskotlin "github.com/alexaandru/go-sitter-forest/kotlin"
	tslua "github.com/alexaandru/go-sitter-forest/lua"
	tsmarkdown "github.com/alexaandru/go-sitter-forest/markdown"
	tsocaml "github.com/alexaandru/go-sitter-forest/ocaml"
	tsphp "github.com/alexaandru/go-sitter-forest/php"
	tspython "github.com/alexaandru/go-sitter-forest/python"
	tsql "github.com/alexaandru/go-sitter-forest/ql"
	tsruby "github.com/alexaandru/go-sitter-forest/ruby"
	tsrust "github.com/alexaandru/go-sitter-forest/rust"
	tsscala "github.com/alexaandru/go-sitter-forest/scala"
	tssolidity "github.com/alexaandru/go-sitter-forest/solidity"
	tsswift "github.com/alexaandru/go-sitter-forest/swift"
	tstoml "github.com/alexaandru/go-sitter-forest/toml"
	tstypescript "github.com/alexaandru/go-sitter-forest/typescript"
	tsyaml "github.com/alexaandru/go-sitter-forest/yaml"
	sitter "github.com/alexaandru/go-tree-sitter-bare"

	"github.com/alecnm/struktura/pkg/languages"
	"github.com/alecnm/struktura/pkg/model"
	"github.com/alecnm/struktura/pkg/treecontext"
)

// UnsupportedParserLanguageError indicates that a language was resolved but no
// tree-sitter grammar binding is configured yet.
type UnsupportedParserLanguageError struct {
	Language languages.Language
}

func (e *UnsupportedParserLanguageError) Error() string {
	return fmt.Sprintf("unsupported parser language %q", e.Language)
}

// QueryCompileError wraps query compilation failures for a specific file/language.
type QueryCompileError struct {
	Path     string
	Language languages.Language
	Err      error
}

func (e *QueryCompileError) Error() string {
	return fmt.Sprintf("compile query for %q (%s): %v", e.Path, e.Language, e.Err)
}

func (e *QueryCompileError) Unwrap() error {
	return e.Err
}

// ParseError wraps tree-sitter parse failures for a specific file.
type ParseError struct {
	Path     string
	Language languages.Language
	Err      error
}

func (e *ParseError) Error() string {
	return fmt.Sprintf("parse file %q (%s): %v", e.Path, e.Language, e.Err)
}

func (e *ParseError) Unwrap() error {
	return e.Err
}

// FileInput contains one file to parse.
type FileInput struct {
	Path    string
	Content []byte
}

// FileResult contains canonical extraction output for one parsed file.
type FileResult struct {
	Path         string
	Language     languages.Language
	Tags         []model.Tag
	Imports      []model.Import      `json:",omitempty"`
	TypeBindings []model.TypeBinding `json:",omitempty"`
	Report       model.FileReport
}

// FileFailure captures a per-file non-fatal error.
type FileFailure struct {
	Path string
	Err  error
}

// ParseFilesOpts configures concurrent parsing behavior for ParseFiles.
type ParseFilesOpts struct {
	// Workers is the number of goroutines used to parse files concurrently.
	// Zero or negative values default to runtime.NumCPU(). The effective worker
	// count is also capped at len(files) for each ParseFiles call.
	Workers int
}

type indexedInput struct {
	idx  int
	file FileInput
}

// Engine performs language-aware parse and query capture extraction.
//
// An Engine caches compiled tree-sitter queries for the languages it parses.
// Call Close to release those native queries when the engine is no longer
// needed. Copies of an Engine share the same query cache.
type Engine struct {
	resolver languages.Resolver
	queries  *queryCache
}

// NewEngine creates a parse engine with explicit resolver dependency.
func NewEngine(resolver languages.Resolver) Engine {
	return Engine{resolver: resolver, queries: newQueryCache()}
}

// Close releases compiled queries cached by the engine. Do not call Close
// concurrently with ParseFile or ParseFiles on the same engine or a copy. The
// engine may be reused after Close, in which case queries compile again.
func (e Engine) Close() {
	if e.queries == nil {
		return
	}
	e.queries.close()
}

type queryKey struct {
	language languages.Language
	query    string
}

type queryCache struct {
	mu      sync.Mutex
	queries map[queryKey]*sitter.Query
}

func newQueryCache() *queryCache {
	return &queryCache{queries: make(map[queryKey]*sitter.Query)}
}

func (c *queryCache) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.queries = make(map[queryKey]*sitter.Query)
}

func (c *queryCache) get(lang languages.Language, queryText []byte, grammar *sitter.Language) (*sitter.Query, error) {
	key := queryKey{language: lang, query: string(queryText)}

	c.mu.Lock()
	defer c.mu.Unlock()

	if query, ok := c.queries[key]; ok {
		return query, nil
	}

	query, err := sitter.NewQuery(grammar, queryText)
	if err != nil {
		return nil, err
	}
	c.queries[key] = query
	return query, nil
}

func (e Engine) compiledQuery(lang languages.Language, queryText []byte, grammar *sitter.Language) (*sitter.Query, func(), error) {
	if e.queries == nil {
		query, err := sitter.NewQuery(grammar, queryText)
		if err != nil {
			return nil, nil, err
		}
		return query, func() {}, nil
	}

	query, err := e.queries.get(lang, queryText, grammar)
	if err != nil {
		return nil, nil, err
	}
	return query, func() {}, nil
}

// ParseFile extracts canonical tags from one file.
func (e Engine) ParseFile(ctx context.Context, path string, content []byte) (FileResult, error) {
	result, _, err := e.parseFile(ctx, path, content, false)
	return result, err
}

// ParseFileWithTreeContext extracts canonical tags and, when the result has at
// least one definition tag, a prewalked TreeContext built from the same parse
// tree. The tree is closed before return. Files without definition tags return
// a nil TreeContext.
func (e Engine) ParseFileWithTreeContext(ctx context.Context, path string, content []byte) (FileResult, *treecontext.TreeContext, error) {
	return e.parseFile(ctx, path, content, true)
}

func (e Engine) parseFile(ctx context.Context, path string, content []byte, wantTreeContext bool) (FileResult, *treecontext.TreeContext, error) {
	lang, queryText, err := e.resolver.Resolve(path)
	if err != nil {
		return FileResult{}, nil, err
	}

	parseContent := content
	var vueTags []model.Tag
	var bladeTags []model.Tag
	if lang == languages.LanguageVue {
		parseContent, vueTags = prepareVue(path, content)
	} else if lang == languages.LanguagePHP && isBladePath(path) {
		parseContent, bladeTags = prepareBlade(path, content)
	}

	grammar := LanguageGrammar(lang)
	if grammar == nil {
		return FileResult{}, nil, &UnsupportedParserLanguageError{Language: lang}
	}

	parser := sitter.NewParser()
	if !parser.SetLanguage(grammar) {
		return FileResult{}, nil, &ParseError{Path: path, Language: lang, Err: fmt.Errorf("incompatible grammar version")}
	}

	tree, err := parser.ParseString(ctx, nil, parseContent)
	if err != nil {
		return FileResult{}, nil, &ParseError{Path: path, Language: lang, Err: err}
	}
	defer tree.Close()

	query, releaseQuery, err := e.compiledQuery(lang, queryText, grammar)
	if err != nil {
		return FileResult{}, nil, &QueryCompileError{Path: path, Language: lang, Err: err}
	}
	defer releaseQuery()

	cursor := sitter.NewQueryCursor()
	matches := cursor.Matches(query, tree.RootNode(), parseContent)

	tags := make([]model.Tag, 0, 32)
	imports := make([]model.Import, 0)
	typeBindings := make([]model.TypeBinding, 0)
	for {
		match := matches.Next()
		if match == nil {
			break
		}
		type matchCapture struct {
			node sitter.Node
			kind model.TagKind
			keep bool
		}
		captures := make([]matchCapture, 0, len(match.Captures))
		qualifier := ""
		receiver := ""
		interfaceOwner := ""
		importModule, importAlias, importSymbol := "", "", ""
		bindingNames := make([]string, 0, 1)
		bindingType := ""
		for _, capture := range match.Captures {
			name := query.CaptureNameForID(capture.Index)
			lower := strings.ToLower(strings.TrimSpace(name))
			switch {
			case strings.HasSuffix(lower, ".qualifier"):
				qualifier = strings.TrimSpace(capture.Node.Content(parseContent))
			case lower == "method.receiver":
				receiver = normalizeTypeName(capture.Node.Content(parseContent))
			case lower == "type.definition.owner":
				interfaceOwner = strings.TrimSpace(capture.Node.Content(parseContent))
			case lower == "type.binding.name":
				bindingName := strings.TrimSpace(capture.Node.Content(parseContent))
				if bindingName != "" {
					bindingNames = append(bindingNames, bindingName)
				}
			case lower == "type.binding.type":
				bindingType = normalizeTypeName(capture.Node.Content(parseContent))
			case lower == "import.module":
				importModule = strings.TrimSpace(capture.Node.Content(parseContent))
			case lower == "import.alias":
				importAlias = strings.TrimSpace(capture.Node.Content(parseContent))
			case lower == "import.symbol":
				importSymbol = strings.TrimSpace(capture.Node.Content(parseContent))
			default:
				kind, keep := kindFromCapture(name)
				captures = append(captures, matchCapture{node: capture.Node, kind: kind, keep: keep})
			}
		}
		if importModule != "" {
			imports = append(imports, normalizeImport(lang, importModule, importAlias, importSymbol))
		}
		if bindingType != "" {
			for _, bindingName := range bindingNames {
				typeBindings = append(typeBindings, model.TypeBinding{Name: bindingName, Type: bindingType})
			}
		}
		if interfaceOwner != "" {
			receiver = interfaceOwner
		}
		for _, capture := range captures {
			if !capture.keep {
				continue
			}

			symbol := strings.TrimSpace(capture.node.Content(parseContent))
			if (lang == languages.LanguageYAML || lang == languages.LanguageTOML) && len(symbol) >= 2 {
				if (symbol[0] == '"' && symbol[len(symbol)-1] == '"') || (symbol[0] == '\'' && symbol[len(symbol)-1] == '\'') {
					symbol = strings.TrimSpace(symbol[1 : len(symbol)-1])
				}
			}
			if symbol == "" {
				continue
			}

			startNode := capture.node
			endNode := capture.node
			if capture.kind == model.KindDef {
				for _, candidate := range captures {
					if candidate.node.IsNull() || candidate.node.Equal(capture.node) {
						continue
					}
					if candidate.node.StartByte() > capture.node.StartByte() || candidate.node.EndByte() < capture.node.EndByte() {
						continue
					}
					if candidate.node.EndByte()-candidate.node.StartByte() > endNode.EndByte()-endNode.StartByte() {
						endNode = candidate.node
					}
				}
			}

			start := startNode.StartPoint()
			end := endNode.EndPoint()
			line := int(start.Row) + 1
			endLine := int(end.Row) + 1
			if end.Column == 0 && endLine > line {
				endLine--
			}
			tag := model.Tag{
				Kind:    capture.kind,
				Symbol:  symbol,
				Line:    line,
				Column:  int(start.Column) + 1,
				EndLine: endLine,
			}
			if capture.kind == model.KindRef {
				tag.Qualifier = qualifier
			}
			if capture.kind == model.KindDef {
				tag.Receiver = receiver
				tag.Interface = interfaceOwner != ""
			}
			tags = append(tags, tag)
		}
	}

	if len(bladeTags) > 0 {
		tags = append(tags, bladeTags...)
	}

	if lang == languages.LanguageVue && len(vueTags) > 0 {
		componentName := vueComponentName(path)
		hasComponentDef := false
		for _, tag := range tags {
			if tag.Kind == model.KindDef && tag.Symbol == componentName {
				hasComponentDef = true
				break
			}
		}
		for _, tag := range vueTags {
			if hasComponentDef && tag.Kind == model.KindDef && tag.Symbol == componentName {
				continue
			}
			tags = append(tags, tag)
		}
	}

	slices.SortFunc(tags, func(a, b model.Tag) int {
		if a.Line != b.Line {
			if a.Line < b.Line {
				return -1
			}
			return 1
		}
		if a.Column != b.Column {
			if a.Column < b.Column {
				return -1
			}
			return 1
		}
		if a.Kind != b.Kind {
			if a.Kind < b.Kind {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Symbol, b.Symbol)
	})

	normalizedTags, report := normalizeTags(path, tags)
	result := FileResult{
		Path:         path,
		Language:     lang,
		Tags:         normalizedTags,
		Imports:      normalizeImports(imports),
		TypeBindings: normalizeTypeBindings(typeBindings),
		Report:       report,
	}

	if wantTreeContext && hasDefinitionTag(normalizedTags) {
		root := tree.RootNode()
		if !root.IsNull() {
			tc, tcErr := treecontext.NewTreeContext(parseContent, root, treecontext.Config{})
			if tcErr != nil {
				return FileResult{}, nil, fmt.Errorf("build tree context for %q: %w", path, tcErr)
			}
			return result, tc, nil
		}
	}

	return result, nil, nil
}

func hasDefinitionTag(tags []model.Tag) bool {
	for _, tag := range tags {
		if tag.Kind == model.KindDef {
			return true
		}
	}
	return false
}

// ParseFiles parses files concurrently using a bounded worker pool and returns
// successes plus failures without stopping on individual file errors.
//
// opts controls worker-pool parallelism via ParseFilesOpts.Workers. Values less
// than or equal to zero default to runtime.NumCPU(), and the effective worker
// count is capped at len(files).
//
// Output slices are deterministic: successful results and per-file failures are
// collected in the same relative order as the input files slice regardless of
// worker completion order.
func (e Engine) ParseFiles(ctx context.Context, files []FileInput, opts ParseFilesOpts) ([]FileResult, []FileFailure) {
	if len(files) == 0 {
		return []FileResult{}, []FileFailure{}
	}

	if err := ctx.Err(); err != nil {
		failures := make([]FileFailure, 0, len(files))
		for _, file := range files {
			failures = append(failures, FileFailure{Path: file.Path, Err: err})
		}
		return []FileResult{}, failures
	}

	workers := opts.Workers
	if workers <= 0 {
		workers = runtime.NumCPU()
	}
	if workers > len(files) {
		workers = len(files)
	}

	resultSlots := make([]*FileResult, len(files))
	failSlots := make([]*FileFailure, len(files))

	ch := make(chan indexedInput, len(files))

	go func() {
		defer close(ch)
		for i, file := range files {
			select {
			case <-ctx.Done():
				for j := i; j < len(files); j++ {
					err := ctx.Err()
					failSlots[j] = &FileFailure{Path: files[j].Path, Err: err}
				}
				return
			case ch <- indexedInput{idx: i, file: file}:
			}
		}
	}()

	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for item := range ch {
				if err := ctx.Err(); err != nil {
					failSlots[item.idx] = &FileFailure{Path: item.file.Path, Err: err}
					continue
				}

				result, err := e.ParseFile(ctx, item.file.Path, item.file.Content)
				if err != nil {
					failSlots[item.idx] = &FileFailure{Path: item.file.Path, Err: err}
					continue
				}
				resultSlots[item.idx] = &result
			}
		}()
	}
	wg.Wait()

	results := make([]FileResult, 0, len(files))
	failures := make([]FileFailure, 0, len(files))
	for i := range files {
		if resultSlots[i] != nil {
			results = append(results, *resultSlots[i])
			continue
		}
		if failSlots[i] != nil {
			failures = append(failures, *failSlots[i])
		}
	}

	return results, failures
}

func kindFromCapture(name string) (model.TagKind, bool) {
	lower := strings.ToLower(strings.TrimSpace(name))
	if lower == "" {
		return "", false
	}

	// Tree-sitter query files typically expose both structural captures (for full
	// nodes) and symbol captures (prefixed with name.). We only emit symbol tags.
	if !strings.Contains(lower, "name.") {
		return "", false
	}

	if strings.Contains(lower, "definition") {
		return model.KindDef, true
	}
	if strings.Contains(lower, "reference") || strings.Contains(lower, "call") {
		return model.KindRef, true
	}
	return "", false
}

// LanguageGrammar returns the tree-sitter grammar for a resolved language.
// It returns nil when no grammar binding is configured.
func LanguageGrammar(lang languages.Language) *sitter.Language {
	switch lang {
	case languages.LanguageC:
		return sitter.NewLanguage(tsc.GetLanguage())
	case languages.LanguageCPP, languages.LanguageArduino:
		return sitter.NewLanguage(tscpp.GetLanguage())
	case languages.LanguageCSharp:
		return sitter.NewLanguage(tscsharp.GetLanguage())
	case languages.LanguageD:
		return sitter.NewLanguage(tsd.GetLanguage())
	case languages.LanguageDart:
		return sitter.NewLanguage(tsdart.GetLanguage())
	case languages.LanguageElisp:
		return sitter.NewLanguage(tselisp.GetLanguage())
	case languages.LanguageElixir:
		return sitter.NewLanguage(tselixir.GetLanguage())
	case languages.LanguageElm:
		return sitter.NewLanguage(tselm.GetLanguage())
	case languages.LanguageGo:
		return sitter.NewLanguage(tsgolang.GetLanguage())
	case languages.LanguageHCL:
		return sitter.NewLanguage(tshcl.GetLanguage())
	case languages.LanguageJava:
		return sitter.NewLanguage(tsjava.GetLanguage())
	case languages.LanguageJavaScript:
		return sitter.NewLanguage(tsjavascript.GetLanguage())
	case languages.LanguageJSON:
		return sitter.NewLanguage(tsjson.GetLanguage())
	case languages.LanguageKotlin:
		return sitter.NewLanguage(tskotlin.GetLanguage())
	case languages.LanguageLua:
		return sitter.NewLanguage(tslua.GetLanguage())
	case languages.LanguageMarkdown:
		return sitter.NewLanguage(tsmarkdown.GetLanguage())
	case languages.LanguageOCaml:
		return sitter.NewLanguage(tsocaml.GetLanguage())
	case languages.LanguagePHP:
		return sitter.NewLanguage(tsphp.GetLanguage())
	case languages.LanguagePython:
		return sitter.NewLanguage(tspython.GetLanguage())
	case languages.LanguageQL:
		return sitter.NewLanguage(tsql.GetLanguage())
	case languages.LanguageRuby:
		return sitter.NewLanguage(tsruby.GetLanguage())
	case languages.LanguageRust:
		return sitter.NewLanguage(tsrust.GetLanguage())
	case languages.LanguageScala:
		return sitter.NewLanguage(tsscala.GetLanguage())
	case languages.LanguageSolidity:
		return sitter.NewLanguage(tssolidity.GetLanguage())
	case languages.LanguageSwift:
		return sitter.NewLanguage(tsswift.GetLanguage())
	case languages.LanguageTOML:
		return sitter.NewLanguage(tstoml.GetLanguage())
	case languages.LanguageYAML:
		return sitter.NewLanguage(tsyaml.GetLanguage())
	case languages.LanguageTypeScript, languages.LanguageVue:
		return sitter.NewLanguage(tstypescript.GetLanguage())
	default:
		return nil
	}
}

func normalizeTags(path string, tags []model.Tag) ([]model.Tag, model.FileReport) {
	report := model.FileReport{Path: path}
	if len(tags) == 0 {
		return tags, report
	}

	type tagKey struct {
		kind      model.TagKind
		symbol    string
		line      int
		column    int
		qualifier string
		receiver  string
		iface     bool
	}

	seen := make(map[tagKey]struct{}, len(tags))
	normalized := make([]model.Tag, 0, len(tags))

	for _, tag := range tags {
		symbol := strings.TrimSpace(tag.Symbol)
		if symbol == "" {
			report.Errors = append(report.Errors, fmt.Sprintf("skipped empty symbol at line %d", tag.Line))
			continue
		}

		tag.Symbol = symbol
		tag.Qualifier = strings.TrimSpace(tag.Qualifier)
		tag.Receiver = normalizeTypeName(tag.Receiver)
		key := tagKey{
			kind:      tag.Kind,
			symbol:    tag.Symbol,
			line:      tag.Line,
			column:    tag.Column,
			qualifier: tag.Qualifier,
			receiver:  tag.Receiver,
			iface:     tag.Interface,
		}
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}

		switch tag.Kind {
		case model.KindDef:
			report.DefCount++
		case model.KindRef:
			report.RefCount++
		}

		normalized = append(normalized, tag)
	}

	return normalized, report
}

func normalizeImport(lang languages.Language, module, alias, symbol string) model.Import {
	module = trimImportPath(module)
	alias = strings.TrimSpace(alias)
	symbol = strings.TrimSpace(symbol)
	if alias == "" {
		if symbol != "" {
			alias = symbol
		} else {
			alias = defaultImportAlias(lang, module)
		}
	}
	return model.Import{Alias: alias, Path: module, Symbol: symbol}
}

func normalizeImports(imports []model.Import) []model.Import {
	if len(imports) == 0 {
		return nil
	}

	normalized := make([]model.Import, 0, len(imports))
	for _, imp := range imports {
		imp.Alias = strings.TrimSpace(imp.Alias)
		imp.Path = strings.TrimSpace(imp.Path)
		imp.Symbol = strings.TrimSpace(imp.Symbol)
		if imp.Path == "" {
			continue
		}
		normalized = append(normalized, imp)
	}
	if len(normalized) == 0 {
		return nil
	}

	slices.SortFunc(normalized, func(a, b model.Import) int {
		if c := strings.Compare(a.Path, b.Path); c != 0 {
			return c
		}
		if c := strings.Compare(a.Alias, b.Alias); c != 0 {
			return c
		}
		return strings.Compare(a.Symbol, b.Symbol)
	})

	out := normalized[:1]
	for _, imp := range normalized[1:] {
		if imp == out[len(out)-1] {
			continue
		}
		out = append(out, imp)
	}
	return out
}

func normalizeTypeBindings(bindings []model.TypeBinding) []model.TypeBinding {
	if len(bindings) == 0 {
		return nil
	}

	normalized := make([]model.TypeBinding, 0, len(bindings))
	for _, binding := range bindings {
		binding.Name = strings.TrimSpace(binding.Name)
		binding.Type = normalizeTypeName(binding.Type)
		if binding.Name == "" || binding.Type == "" {
			continue
		}
		normalized = append(normalized, binding)
	}
	if len(normalized) == 0 {
		return nil
	}

	slices.SortFunc(normalized, func(a, b model.TypeBinding) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.Type, b.Type)
	})

	out := normalized[:1]
	for _, binding := range normalized[1:] {
		if binding == out[len(out)-1] {
			continue
		}
		out = append(out, binding)
	}
	return out
}

func normalizeTypeName(raw string) string {
	value := strings.TrimSpace(raw)
	value = strings.TrimPrefix(value, "*")
	if idx := strings.IndexAny(value, "[("); idx >= 0 {
		value = value[:idx]
	}
	if idx := strings.LastIndex(value, "."); idx >= 0 {
		value = value[idx+1:]
	}
	return strings.TrimSpace(value)
}

func trimImportPath(raw string) string {
	value := strings.TrimSpace(raw)
	if len(value) >= 2 {
		first, last := value[0], value[len(value)-1]
		if (first == '"' && last == '"') ||
			(first == '\'' && last == '\'') ||
			(first == '`' && last == '`') {
			return value[1 : len(value)-1]
		}
	}
	return value
}

func defaultImportAlias(lang languages.Language, module string) string {
	module = strings.TrimSuffix(module, "/")
	if module == "" {
		return ""
	}
	if lang == languages.LanguagePython {
		if idx := strings.IndexAny(module, "./"); idx >= 0 {
			return module[:idx]
		}
		return module
	}
	if lang == languages.LanguagePHP {
		if idx := strings.LastIndexAny(module, `\/`); idx >= 0 {
			return module[idx+1:]
		}
		return module
	}
	if lang == languages.LanguageJava || lang == languages.LanguageCSharp || lang == languages.LanguageKotlin {
		if idx := strings.LastIndexAny(module, `./\`); idx >= 0 {
			return module[idx+1:]
		}
		return module
	}
	if lang == languages.LanguageRust {
		if idx := strings.LastIndex(module, "::"); idx >= 0 {
			return module[idx+2:]
		}
		return module
	}
	if idx := strings.LastIndex(module, "/"); idx >= 0 {
		return module[idx+1:]
	}
	return module
}

// IsPerFileNonFatal returns true when an error should be treated as isolated to
// the current file and should not terminate an overall run.
func IsPerFileNonFatal(err error) bool {
	if err == nil {
		return false
	}

	var unsupportedParser *UnsupportedParserLanguageError
	if errors.As(err, &unsupportedParser) {
		return true
	}

	var unsupportedLanguage *languages.UnsupportedLanguageError
	if errors.As(err, &unsupportedLanguage) {
		return true
	}

	var missingQuery *languages.MissingQueryError
	if errors.As(err, &missingQuery) {
		return true
	}

	var queryCompile *QueryCompileError
	if errors.As(err, &queryCompile) {
		return true
	}

	var parseErr *ParseError
	return errors.As(err, &parseErr)
}
