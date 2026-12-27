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

// TreeContextCache caches read-only prewalked TreeContexts for one
// GenerateRepoMap call without retaining native sitter trees afterward.
type TreeContextCache struct {
	mu          sync.Mutex
	closed      bool
	absRoot     string
	maxFileSize int64
	entries     map[string]*treecontext.TreeContext
	onParse     func(relPath string) // optional test hook invoked before a lazy parse
}

// NewTreeContextCache creates a request-scoped TreeContext cache rooted at
// absRoot.
func NewTreeContextCache(absRoot string, maxFileSize int64) *TreeContextCache {
	return &TreeContextCache{
		absRoot:     absRoot,
		maxFileSize: maxFileSize,
		entries:     make(map[string]*treecontext.TreeContext),
	}
}

// Store registers a precomputed read-only TreeContext for relPath. Nil
// contexts and stores after Close are ignored.
func (c *TreeContextCache) Store(relPath string, tc *treecontext.TreeContext) {
	if tc == nil {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed || c.entries == nil {
		return
	}
	c.entries[relPath] = tc
}

// GetTreeContext lazily parses/prewalks relPath and returns a read-only base.
// Native trees are closed immediately after the context is prewalked.
func (c *TreeContextCache) GetTreeContext(relPath string) (*treecontext.TreeContext, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.closed {
		return nil, errors.New("tree context cache closed")
	}
	if tc, ok := c.entries[relPath]; ok {
		if tc.HasLines() {
			return tc, nil
		}
		src, err := c.readSourceLocked(relPath)
		if err != nil {
			return nil, err
		}
		if src == nil {
			return nil, nil
		}
		tc.SetSource(src)
		return tc, nil
	}

	if c.onParse != nil {
		c.onParse(relPath)
	}

	lang, err := languages.DetectLanguage(relPath)
	if err != nil {
		return nil, nil
	}
	grammar := parser.LanguageGrammar(lang)
	if grammar == nil {
		return nil, nil
	}

	src, err := c.readSourceLocked(relPath)
	if err != nil || src == nil {
		return nil, err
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
	tc, tcErr := treecontext.NewTreeContext(src, root, treecontext.Config{})
	tree.Close()
	if tcErr != nil {
		return nil, tcErr
	}
	c.entries[relPath] = tc
	return tc, nil
}

func (c *TreeContextCache) readSourceLocked(relPath string) ([]byte, error) {
	canonicalRoot, err := containment.CanonicalRoot(c.absRoot)
	if err != nil {
		return nil, fmt.Errorf("canonicalize tree context cache root %q: %w", c.absRoot, err)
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
	return src, nil
}

// GetAST satisfies render.ASTProvider; rendering uses GetTreeContext first.
func (c *TreeContextCache) GetAST(string) (sitter.Node, []byte, error) {
	return sitter.Node{}, nil, nil
}

// Close clears cached TreeContexts.
func (c *TreeContextCache) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	c.entries = nil
	return nil
}
