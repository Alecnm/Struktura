package render

import (
	"fmt"
	"slices"
	"strings"

	sitter "github.com/alexaandru/go-tree-sitter-bare"

	"github.com/alecnm/struktura/pkg/parser"
	"github.com/alecnm/struktura/pkg/treecontext"
)

const noMap = "(no map)"

// ContentLoader returns the lines of a source file identified by path.
// Returned lines are 1-indexed: lines[n-1] is line n of the file.
type ContentLoader func(path string) ([]string, error)

// ASTProvider supplies parsed AST data for files during render.
// Implementations may return (nil, nil, nil) for files they cannot parse;
// the renderer will fall back to naive line extraction for those files.
type ASTProvider interface {
	GetAST(relPath string) (sitter.Node, []byte, error)
}

// TreeContextProvider optionally supplies prewalked TreeContext bases so
// repeated renders for different LOI sets avoid re-walking the AST.
// Returned contexts are treated as read-only by the renderer.
type TreeContextProvider interface {
	GetTreeContext(relPath string) (*treecontext.TreeContext, error)
}

// RenderOptions configures output tuning for a Renderer.
// A zero-value RenderOptions applies default behavior.
type RenderOptions struct {
	// MaxFiles caps the number of file sections in output.
	// Zero means no cap.
	MaxFiles int

	// FileSeparator is the string inserted between consecutive file blocks.
	// Default (empty string) uses a single blank line ("\n").
	FileSeparator string

	// ASTProvider enables AST-aware structural rendering per file.
	// Nil preserves the existing naive line-extraction path.
	ASTProvider ASTProvider
}

// RenderInput combines all inputs needed to produce one map string.
type RenderInput struct {
	// Ranks maps file path to rank score, as produced by pkg/rank.Rank.
	Ranks map[string]float64

	// Files are parsed tag sets, as produced by pkg/parser.
	Files []parser.FileResult

	// Loader is the caller-supplied content loader.
	// Loader must be non-nil for non-empty ranked inputs.
	Loader ContentLoader

	// Options tunes rendering behavior for this render call.
	Options RenderOptions

	// ChatFiles are excluded from rendered output entirely.
	ChatFiles map[string]struct{}
}

// FileSection is a rendered file block before final map assembly.
type FileSection struct {
	Path   string
	Rank   float64
	Lines  []string
	Warn   string
	Output string
}

// Renderer produces code map strings from ranked file/tag data.
// A zero-value Renderer applies default options.
type Renderer struct {
	opts RenderOptions
}

// NewRenderer creates a Renderer with the given options.
func NewRenderer(opts RenderOptions) Renderer {
	return Renderer{opts: opts}
}

// Render assembles and returns a complete map string for the given input.
func (r Renderer) Render(input RenderInput) (string, error) {
	if len(input.Ranks) == 0 {
		return noMap, nil
	}

	index := buildFileIndex(input.Files)
	opts := r.effectiveOptions(input.Options)
	entries := intersectAndSort(input.Ranks, index, opts.MaxFiles)
	if len(entries) == 0 {
		return noMap, nil
	}

	if input.Loader == nil {
		return "", fmt.Errorf("render content loader is required for non-empty ranked input")
	}

	sep := opts.FileSeparator
	if sep == "" {
		sep = "\n"
	}

	var b strings.Builder
	wroteSection := false
	for _, entry := range entries {
		if _, isChat := input.ChatFiles[entry.path]; isChat {
			continue
		}
		if wroteSection {
			b.WriteString(sep)
		}

		lines, loaderErr := input.Loader(entry.path)
		renderFileSection(&b, entry, index[entry.path], lines, loaderErr, opts)
		wroteSection = true
	}
	if !wroteSection {
		return noMap, nil
	}

	return b.String(), nil
}

// Render is a package-level convenience function using default options.
func Render(input RenderInput) (string, error) {
	return Renderer{}.Render(input)
}

type fileEntry struct {
	path string
	rank float64
}

func (r Renderer) effectiveOptions(call RenderOptions) RenderOptions {
	opts := r.opts
	if call.MaxFiles > 0 {
		opts.MaxFiles = call.MaxFiles
	}
	if call.FileSeparator != "" {
		opts.FileSeparator = call.FileSeparator
	}
	if call.ASTProvider != nil {
		opts.ASTProvider = call.ASTProvider
	}
	return opts
}

func buildFileIndex(files []parser.FileResult) map[string]parser.FileResult {
	index := make(map[string]parser.FileResult, len(files))
	for _, fr := range files {
		index[fr.Path] = fr
	}
	return index
}

func intersectAndSort(ranks map[string]float64, index map[string]parser.FileResult, maxFiles int) []fileEntry {
	entries := make([]fileEntry, 0, len(ranks))
	for path, rank := range ranks {
		if _, ok := index[path]; !ok {
			continue
		}
		entries = append(entries, fileEntry{path: path, rank: rank})
	}

	slices.SortStableFunc(entries, func(a, b fileEntry) int {
		if a.rank > b.rank {
			return -1
		}
		if a.rank < b.rank {
			return 1
		}
		return strings.Compare(a.path, b.path)
	})

	if maxFiles > 0 && len(entries) > maxFiles {
		return entries[:maxFiles]
	}
	return entries
}

func collectLines(fr parser.FileResult) []int {
	lineSet := make(map[int]struct{}, len(fr.Tags))
	for _, tag := range fr.Tags {
		lineSet[tag.Line] = struct{}{}
	}

	lines := make([]int, 0, len(lineSet))
	for line := range lineSet {
		lines = append(lines, line)
	}

	slices.Sort(lines)
	return lines
}

func renderFileSection(b *strings.Builder, entry fileEntry, fr parser.FileResult, lines []string, loaderErr error, opts RenderOptions) {
	if loaderErr != nil {
		b.WriteString(fmt.Sprintf("%s  (rank: %.4f)\n", entry.path, entry.rank))
		b.WriteString(fmt.Sprintf("# (content unavailable: %v)\n", loaderErr))
		return
	}

	selected := collectLines(fr)
	if opts.ASTProvider != nil {
		if provider, ok := opts.ASTProvider.(TreeContextProvider); ok {
			tc, err := provider.GetTreeContext(entry.path)
			if err == nil && tc != nil {
				b.WriteString(fmt.Sprintf("%s:\n", entry.path))
				b.WriteString(tc.FormatWithLOIs(selected))
				return
			}
		}
		root, src, err := opts.ASTProvider.GetAST(entry.path)
		if err == nil && !root.IsNull() {
			tc, tcErr := treecontext.NewTreeContext(src, root, treecontext.Config{})
			if tcErr == nil {
				tc.AddLinesOfInterest(selected)
				b.WriteString(fmt.Sprintf("%s:\n", entry.path))
				b.WriteString(tc.Format())
				return
			}
		}
	}

	b.WriteString(fmt.Sprintf("%s  (rank: %.4f)\n", entry.path, entry.rank))
	prev := 0
	havePrev := false

	for _, lineNum := range selected {
		if lineNum < 1 || lineNum > len(lines) {
			continue
		}
		if havePrev && lineNum-prev > 1 {
			b.WriteString("⋮...\n")
		}
		b.WriteString(lines[lineNum-1])
		b.WriteByte('\n')
		prev = lineNum
		havePrev = true
	}
}
