// Command struktura-precision-export generates an optional Go precision
// sidecar (.struktura/precision.json) from local Go package function and
// method calls. Richer LSP/SCIP bridges can emit the same JSON schema and be
// merged with -import.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/alecnm/struktura/pkg/repomap"
)

type parsedFile struct {
	absPath string
	relPath string
	imports map[string]string // local alias -> import path
	ast     *ast.File
}

type funcDef struct {
	name string
	file string
	line int
}

type packageSymbols struct {
	funcs   map[string]funcDef
	methods map[string]map[string]funcDef // receiver type -> method name -> def
	returns map[string]string             // function name -> return type name
}

type typeRef struct {
	dir  string
	name string
}

type stringSliceFlag []string

func (f *stringSliceFlag) String() string { return strings.Join(*f, ",") }
func (f *stringSliceFlag) Set(value string) error {
	*f = append(*f, value)
	return nil
}

func main() {
	var root, out string
	var imports stringSliceFlag
	var skipGo bool
	flag.StringVar(&root, "root", "", "Go module or repository root to export (required)")
	flag.StringVar(&out, "out", "", "output precision JSON path (default <root>/.struktura/precision.json)")
	flag.Var(&imports, "import", "additional precision JSON file to merge (repeatable; LSP/SCIP bridge output)")
	flag.BoolVar(&skipGo, "skip-go", false, "skip Go AST export and only write imported precision references")
	flag.Parse()
	if strings.TrimSpace(root) == "" {
		fmt.Fprintln(os.Stderr, "struktura-precision-export: -root is required")
		os.Exit(2)
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		fmt.Fprintf(os.Stderr, "struktura-precision-export: resolve root: %v\n", err)
		os.Exit(1)
	}
	index := repomap.PrecisionIndex{Version: "1"}
	if !skipGo {
		index, err = export(absRoot)
		if err != nil {
			fmt.Fprintf(os.Stderr, "struktura-precision-export: %v\n", err)
			os.Exit(1)
		}
	}
	for _, importPath := range imports {
		imported, importErr := readPrecisionImport(absRoot, importPath)
		if importErr != nil {
			fmt.Fprintf(os.Stderr, "struktura-precision-export: %v\n", importErr)
			os.Exit(1)
		}
		index.References = append(index.References, imported.References...)
	}
	index = normalizePrecisionIndex(index)
	if strings.TrimSpace(out) == "" {
		out = filepath.Join(absRoot, ".struktura", "precision.json")
	} else if !filepath.IsAbs(out) {
		out = filepath.Join(absRoot, out)
	}
	if err := writeIndex(out, index); err != nil {
		fmt.Fprintf(os.Stderr, "struktura-precision-export: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("wrote %d precision references to %s\n", len(index.References), out)
}

func export(root string) (repomap.PrecisionIndex, error) {
	moduleRoot := findModuleRoot(root)
	modulePath := readModulePath(moduleRoot)
	fset := token.NewFileSet()
	parsedByDir := make(map[string][]parsedFile)
	dirsByImport := make(map[string]string)

	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			name := entry.Name()
			if path != root && (name == ".git" || name == "node_modules" || name == "vendor" || strings.HasPrefix(name, ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(entry.Name(), ".go") {
			return nil
		}
		absPath, err := filepath.Abs(path)
		if err != nil {
			return err
		}
		file, err := parser.ParseFile(fset, absPath, nil, 0)
		if err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
		rel, err := filepath.Rel(root, absPath)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		dir := filepath.Dir(absPath)
		imports := make(map[string]string)
		for _, spec := range file.Imports {
			if spec.Path == nil {
				continue
			}
			importPath := strings.Trim(spec.Path.Value, `"`)
			if importPath == "" {
				continue
			}
			alias := filepath.Base(importPath)
			if spec.Name != nil && spec.Name.Name != "" && spec.Name.Name != "_" && spec.Name.Name != "." {
				alias = spec.Name.Name
			}
			imports[alias] = importPath
		}
		parsedByDir[dir] = append(parsedByDir[dir], parsedFile{
			absPath: absPath,
			relPath: rel,
			imports: imports,
			ast:     file,
		})
		if modulePath != "" {
			if relDir, relErr := filepath.Rel(moduleRoot, dir); relErr == nil && !strings.HasPrefix(relDir, "..") {
				importPath := modulePath
				if relDir != "." {
					importPath = modulePath + "/" + filepath.ToSlash(relDir)
				}
				dirsByImport[importPath] = dir
			}
		}
		return nil
	})
	if err != nil {
		return repomap.PrecisionIndex{}, err
	}

	symbolsByDir := buildPackageSymbols(fset, parsedByDir)

	refs := make([]repomap.PrecisionReference, 0)
	seen := make(map[string]struct{})
	addRef := func(callerFile string, line int, def funcDef) {
		key := fmt.Sprintf("%s\x00%d\x00%s\x00%s", callerFile, line, def.name, def.file)
		if _, exists := seen[key]; exists {
			return
		}
		seen[key] = struct{}{}
		refs = append(refs, repomap.PrecisionReference{
			File:         callerFile,
			Line:         line,
			Symbol:       def.name,
			TargetFile:   def.file,
			TargetSymbol: def.name,
			Weight:       1,
		})
	}

	for dir, files := range parsedByDir {
		pkgSymbols := symbolsByDir[dir]
		for _, file := range files {
			importAliases := make(map[string]string)
			for alias, importPath := range file.imports {
				if importDir, ok := dirsByImport[importPath]; ok {
					importAliases[alias] = importDir
				}
			}
			for _, decl := range file.ast.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Body == nil {
					continue
				}
				varTypes := collectVarTypes(fn, dir, pkgSymbols, importAliases, symbolsByDir)
				ast.Inspect(fn.Body, func(node ast.Node) bool {
					call, ok := node.(*ast.CallExpr)
					if !ok {
						return true
					}
					line := fset.Position(call.Pos()).Line
					switch fun := call.Fun.(type) {
					case *ast.Ident:
						if def, exists := pkgSymbols.funcs[fun.Name]; exists {
							addRef(file.relPath, line, def)
						}
					case *ast.SelectorExpr:
						ident, ok := fun.X.(*ast.Ident)
						if !ok {
							return true
						}
						if importDir, ok := importAliases[ident.Name]; ok {
							if def, exists := symbolsByDir[importDir].funcs[fun.Sel.Name]; exists {
								addRef(file.relPath, line, def)
								return true
							}
						}
						if recvType, ok := varTypes[ident.Name]; ok {
							if methods := symbolsByDir[recvType.dir].methods[recvType.name]; methods != nil {
								if def, exists := methods[fun.Sel.Name]; exists {
									addRef(file.relPath, line, def)
								}
							}
						}
					}
					return true
				})
			}
		}
	}

	return normalizePrecisionIndex(repomap.PrecisionIndex{Version: "1", References: refs}), nil
}

func buildPackageSymbols(fset *token.FileSet, parsedByDir map[string][]parsedFile) map[string]*packageSymbols {
	out := make(map[string]*packageSymbols, len(parsedByDir))
	for dir, files := range parsedByDir {
		symbols := &packageSymbols{
			funcs:   make(map[string]funcDef),
			methods: make(map[string]map[string]funcDef),
			returns: make(map[string]string),
		}
		for _, file := range files {
			for _, decl := range file.ast.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Name == nil {
					continue
				}
				def := funcDef{name: fn.Name.Name, file: file.relPath, line: fset.Position(fn.Pos()).Line}
				if fn.Recv == nil {
					if _, exists := symbols.funcs[fn.Name.Name]; !exists {
						symbols.funcs[fn.Name.Name] = def
					}
					if ret := firstResultTypeName(fn.Type.Results); ret != "" {
						symbols.returns[fn.Name.Name] = ret
					}
					continue
				}
				if len(fn.Recv.List) == 0 {
					continue
				}
				recv := typeName(fn.Recv.List[0].Type)
				if recv == "" {
					continue
				}
				if symbols.methods[recv] == nil {
					symbols.methods[recv] = make(map[string]funcDef)
				}
				if _, exists := symbols.methods[recv][fn.Name.Name]; !exists {
					symbols.methods[recv][fn.Name.Name] = def
				}
			}
		}
		out[dir] = symbols
	}
	return out
}

func collectVarTypes(
	fn *ast.FuncDecl,
	localDir string,
	symbols *packageSymbols,
	importAliases map[string]string,
	symbolsByDir map[string]*packageSymbols,
) map[string]typeRef {
	types := make(map[string]typeRef)
	if fn.Recv != nil && len(fn.Recv.List) > 0 {
		recvType := typeRefFromTypeExpr(fn.Recv.List[0].Type, localDir, importAliases)
		for _, name := range fn.Recv.List[0].Names {
			if recvType.name != "" && name.Name != "" {
				types[name.Name] = recvType
			}
		}
	}
	addFieldTypes(fn.Type.Params, localDir, importAliases, types)
	addFieldTypes(fn.Type.Results, localDir, importAliases, types)
	ast.Inspect(fn.Body, func(node ast.Node) bool {
		switch stmt := node.(type) {
		case *ast.AssignStmt:
			if stmt.Tok == token.DEFINE && len(stmt.Lhs) == len(stmt.Rhs) {
				for i, lhs := range stmt.Lhs {
					id, ok := lhs.(*ast.Ident)
					if !ok || id.Name == "_" {
						continue
					}
					if inferred := exprTypeRef(stmt.Rhs[i], localDir, symbols, importAliases, symbolsByDir); inferred.name != "" {
						types[id.Name] = inferred
					}
				}
			}
		case *ast.DeclStmt:
			gen, ok := stmt.Decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.VAR {
				break
			}
			for _, spec := range gen.Specs {
				valueSpec, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, name := range valueSpec.Names {
					var inferred typeRef
					if valueSpec.Type != nil {
						inferred = typeRefFromTypeExpr(valueSpec.Type, localDir, importAliases)
					} else if i < len(valueSpec.Values) {
						inferred = exprTypeRef(valueSpec.Values[i], localDir, symbols, importAliases, symbolsByDir)
					}
					if inferred.name != "" && name.Name != "_" {
						types[name.Name] = inferred
					}
				}
			}
		}
		return true
	})
	return types
}

func addFieldTypes(list *ast.FieldList, localDir string, importAliases map[string]string, types map[string]typeRef) {
	if list == nil {
		return
	}
	for _, field := range list.List {
		t := typeRefFromTypeExpr(field.Type, localDir, importAliases)
		if t.name == "" {
			continue
		}
		for _, name := range field.Names {
			if name.Name != "" && name.Name != "_" {
				types[name.Name] = t
			}
		}
	}
}

func firstResultTypeName(results *ast.FieldList) string {
	if results == nil || len(results.List) == 0 {
		return ""
	}
	return typeName(results.List[0].Type)
}

func typeName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.StarExpr:
		return typeName(e.X)
	case *ast.IndexExpr:
		return typeName(e.X)
	case *ast.IndexListExpr:
		return typeName(e.X)
	case *ast.ParenExpr:
		return typeName(e.X)
	default:
		return ""
	}
}

func typeRefFromTypeExpr(expr ast.Expr, localDir string, importAliases map[string]string) typeRef {
	switch e := expr.(type) {
	case *ast.Ident:
		return typeRef{dir: localDir, name: e.Name}
	case *ast.StarExpr:
		return typeRefFromTypeExpr(e.X, localDir, importAliases)
	case *ast.IndexExpr:
		return typeRefFromTypeExpr(e.X, localDir, importAliases)
	case *ast.IndexListExpr:
		return typeRefFromTypeExpr(e.X, localDir, importAliases)
	case *ast.ParenExpr:
		return typeRefFromTypeExpr(e.X, localDir, importAliases)
	case *ast.SelectorExpr:
		if ident, ok := e.X.(*ast.Ident); ok {
			if importDir, ok := importAliases[ident.Name]; ok {
				return typeRef{dir: importDir, name: e.Sel.Name}
			}
		}
	}
	return typeRef{}
}

func exprTypeRef(
	expr ast.Expr,
	localDir string,
	symbols *packageSymbols,
	importAliases map[string]string,
	symbolsByDir map[string]*packageSymbols,
) typeRef {
	switch e := expr.(type) {
	case *ast.Ident:
		return typeRef{dir: localDir, name: e.Name}
	case *ast.StarExpr:
		return exprTypeRef(e.X, localDir, symbols, importAliases, symbolsByDir)
	case *ast.IndexExpr:
		return exprTypeRef(e.X, localDir, symbols, importAliases, symbolsByDir)
	case *ast.IndexListExpr:
		return exprTypeRef(e.X, localDir, symbols, importAliases, symbolsByDir)
	case *ast.ParenExpr:
		return exprTypeRef(e.X, localDir, symbols, importAliases, symbolsByDir)
	case *ast.CompositeLit:
		return typeRefFromTypeExpr(e.Type, localDir, importAliases)
	case *ast.UnaryExpr:
		if e.Op == token.AND {
			return exprTypeRef(e.X, localDir, symbols, importAliases, symbolsByDir)
		}
	case *ast.CallExpr:
		switch fun := e.Fun.(type) {
		case *ast.Ident:
			if ret := symbols.returns[fun.Name]; ret != "" {
				return typeRef{dir: localDir, name: ret}
			}
		case *ast.SelectorExpr:
			if ident, ok := fun.X.(*ast.Ident); ok {
				if importDir, ok := importAliases[ident.Name]; ok {
					if ret := symbolsByDir[importDir].returns[fun.Sel.Name]; ret != "" {
						return typeRef{dir: importDir, name: ret}
					}
				}
			}
		}
	}
	return typeRef{}
}

func readPrecisionImport(root, path string) (repomap.PrecisionIndex, error) {
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, filepath.FromSlash(path))
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return repomap.PrecisionIndex{}, fmt.Errorf("read precision import %q: %w", path, err)
	}
	var index repomap.PrecisionIndex
	if err := json.Unmarshal(raw, &index); err != nil {
		return repomap.PrecisionIndex{}, fmt.Errorf("decode precision import %q: %w", path, err)
	}
	return index, nil
}

func normalizePrecisionIndex(index repomap.PrecisionIndex) repomap.PrecisionIndex {
	if strings.TrimSpace(index.Version) == "" {
		index.Version = "1"
	}
	seen := make(map[string]struct{}, len(index.References))
	refs := make([]repomap.PrecisionReference, 0, len(index.References))
	for _, ref := range index.References {
		ref.File = filepath.ToSlash(filepath.Clean(strings.TrimSpace(ref.File)))
		ref.TargetFile = filepath.ToSlash(filepath.Clean(strings.TrimSpace(ref.TargetFile)))
		ref.Symbol = strings.TrimSpace(ref.Symbol)
		ref.TargetSymbol = strings.TrimSpace(ref.TargetSymbol)
		if ref.File == "" || ref.File == "." || ref.TargetFile == "" || ref.TargetFile == "." || ref.Symbol == "" {
			continue
		}
		if ref.TargetSymbol == "" {
			ref.TargetSymbol = ref.Symbol
		}
		if ref.Weight <= 0 {
			ref.Weight = 1
		}
		key := fmt.Sprintf("%s\x00%d\x00%s\x00%s\x00%s", ref.File, ref.Line, ref.Symbol, ref.TargetFile, ref.TargetSymbol)
		if _, exists := seen[key]; exists {
			continue
		}
		seen[key] = struct{}{}
		refs = append(refs, ref)
	}
	slices.SortStableFunc(refs, func(a, b repomap.PrecisionReference) int {
		if a.File != b.File {
			return strings.Compare(a.File, b.File)
		}
		if a.Line != b.Line {
			if a.Line < b.Line {
				return -1
			}
			return 1
		}
		if a.Symbol != b.Symbol {
			return strings.Compare(a.Symbol, b.Symbol)
		}
		return strings.Compare(a.TargetFile, b.TargetFile)
	})
	index.References = refs
	return index
}

func writeIndex(path string, index repomap.PrecisionIndex) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create output dir: %w", err)
	}
	raw, err := json.MarshalIndent(index, "", "  ")
	if err != nil {
		return fmt.Errorf("encode precision index: %w", err)
	}
	raw = append(raw, '\n')
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return fmt.Errorf("write precision index: %w", err)
	}
	return nil
}

func findModuleRoot(root string) string {
	dir := root
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return root
		}
		dir = parent
	}
}

func readModulePath(moduleRoot string) string {
	raw, err := os.ReadFile(filepath.Join(moduleRoot, "go.mod"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "module" {
			return strings.TrimSpace(fields[1])
		}
	}
	return ""
}
