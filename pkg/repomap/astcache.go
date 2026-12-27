package repomap

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"

	sitter "github.com/alexaandru/go-tree-sitter-bare"

	"github.com/alecnm/struktura/pkg/containment"
	"github.com/alecnm/struktura/pkg/languages"
	"github.com/alecnm/struktura/pkg/parser"
	"github.com/alecnm/struktura/pkg/treecontext"
)

type parsedEntry struct {
	tree *sitter.Tree
	src  []byte
	root sitter.Node
	tc   *treecontext.TreeContext
}

// ASTCache caches parsed ASTs for one GenerateRepoMap call.
type ASTCache struct {
	mu          sync.Mutex
	closed      bool
	absRoot     string
	maxFileSize int64
	resolver    languages.Resolver
	entries     map[string]*parsedEntry
}

// NewASTCache creates a new request-scoped AST cache.
// A non-positive maxFileSize uses containment.DefaultMaxReadSize.
func NewASTCache(absRoot string, resolver languages.Resolver, maxFileSize int64) *ASTCache {
	return &ASTCache{
		absRoot:     absRoot,
		maxFileSize: maxFileSize,
		resolver:    resolver,
		entries:     make(map[string]*parsedEntry),
	}
}

// GetAST returns cached AST + source, lazily parsing on first request.
func (c *ASTCache) GetAST(relPath string) (sitter.Node, []byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return sitter.Node{}, nil, errors.New("ast cache closed")
	}
	entry, err := c.getOrParseLocked(relPath)
	if err != nil || entry == nil {
		return sitter.Node{}, nil, err
	}
	return entry.root, entry.src, nil
}

// GetTreeContext returns a cached read-only TreeContext base for relPath,
// lazily parsing the AST and prewalking it on first request.
func (c *ASTCache) GetTreeContext(relPath string) (*treecontext.TreeContext, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return nil, errors.New("ast cache closed")
	}
	entry, err := c.getOrParseLocked(relPath)
	if err != nil || entry == nil {
		return nil, err
	}
	if entry.tc == nil {
		tc, tcErr := treecontext.NewTreeContext(entry.src, entry.root, treecontext.Config{})
		if tcErr != nil {
			return nil, tcErr
		}
		entry.tc = tc
	}
	return entry.tc, nil
}

func (c *ASTCache) getOrParseLocked(relPath string) (*parsedEntry, error) {
	if entry, ok := c.entries[relPath]; ok {
		return entry, nil
	}

	lang, _, err := c.resolver.Resolve(relPath)
	if err != nil {
		var unsupported *languages.UnsupportedLanguageError
		if errors.As(err, &unsupported) {
			return nil, nil
		}
		var missing *languages.MissingQueryError
		if errors.As(err, &missing) {
			return nil, nil
		}
		return nil, nil
	}

	grammar := parser.LanguageGrammar(lang)
	if grammar == nil {
		return nil, nil
	}

	canonicalRoot, err := containment.CanonicalRoot(c.absRoot)
	if err != nil {
		return nil, fmt.Errorf("canonicalize ast cache root %q: %w", c.absRoot, err)
	}

	absPath := filepath.Join(c.absRoot, filepath.FromSlash(relPath))
	src, err := containment.ReadFile(canonicalRoot, absPath, c.maxFileSize)
	if err != nil {
		var outside *containment.OutsideRootError
		if errors.As(err, &outside) {
			return nil, err
		}
		var tooLarge *containment.FileTooLargeError
		if errors.As(err, &tooLarge) {
			return nil, err
		}
		return nil, nil
	}

	src = parser.PrepareSource(lang, src)

	p := sitter.NewParser()
	if !p.SetLanguage(grammar) {
		return nil, nil
	}

	tree, parseErr := p.ParseString(context.Background(), nil, src)
	if parseErr != nil || tree == nil {
		return nil, nil
	}
	root := tree.RootNode()
	if root.IsNull() {
		tree.Close()
		return nil, nil
	}

	entry := &parsedEntry{tree: tree, src: src, root: root}
	c.entries[relPath] = entry
	return entry, nil
}

// Close releases all cached native tree allocations.
func (c *ASTCache) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return nil
	}

	for path, entry := range c.entries {
		if entry != nil && entry.tree != nil {
			entry.tree.Close()
		}
		delete(c.entries, path)
	}

	c.closed = true
	return nil
}
