package budget

import (
	"fmt"
	"slices"
	"strings"

	"github.com/alecnm/struktura/pkg/model"
	"github.com/alecnm/struktura/pkg/parser"
	"github.com/alecnm/struktura/pkg/render"
	"github.com/alecnm/struktura/pkg/token"
)

// Compile-time interface note:
//
// This package intentionally exports a function (Fit), not a type that
// implements an interface. Therefore, there is no package-level interface
// assertion needed for Fit itself.

// BudgetOptions configures optional Fit behavior.
// A zero-value BudgetOptions applies default behavior.
type BudgetOptions struct{}

// FitInput carries all inputs required for token-budget fitting.
type FitInput struct {
	// Tags is the ranked tag slice produced by the pipeline.
	// Fit makes an internal copy before sorting; the caller's slice is not mutated.
	Tags []model.RankedTag

	// TokenLimit is the maximum number of tokens allowed in the rendered map.
	// Zero or negative means no content fits; Fit returns an empty FitResult
	// without error.
	TokenLimit int

	// Renderer produces map strings from ranked file/tag data.
	Renderer render.Renderer

	// Loader returns source file lines for a given file path.
	Loader render.ContentLoader

	// Tokenizer counts tokens in a rendered map string.
	Tokenizer token.Tokenizer

	// Options tunes Fit behavior. A zero-value Options applies defaults.
	Options BudgetOptions

	// ChatFiles are excluded from rendered output.
	ChatFiles []string
}

// FitResult is the output of a successful Fit call.
type FitResult struct {
	// Map is the rendered map string for the winning tag subset.
	Map string

	// TagCount is the number of tags in the winning subset.
	TagCount int

	// TokenCount is the exact token count of Map as reported by the Tokenizer.
	TokenCount int

	// TokenLimit echoes the caller-supplied limit for diagnostic use.
	TokenLimit int

	// Warnings holds any non-fatal diagnostics accumulated during fitting.
	Warnings []string
}

// Fit selects the largest prefix of ranked tags whose rendered map fits within
// TokenLimit tokens, using binary search over a deterministically sorted tag
// slice.
func Fit(input FitInput) (FitResult, error) {
	if len(input.Tags) == 0 || input.TokenLimit <= 0 {
		return FitResult{TokenLimit: input.TokenLimit}, nil
	}

	sorted := sortTags(input.Tags)

	mapStr, count, err := tryTags(len(sorted), sorted, input)
	if err != nil {
		return FitResult{}, fmt.Errorf("budget: evaluate full map: %w", err)
	}
	if count <= input.TokenLimit {
		return FitResult{
			Map:        mapStr,
			TagCount:   len(sorted),
			TokenCount: count,
			TokenLimit: input.TokenLimit,
			// Intentionally no warnings yet. Keep nil/empty until
			// budget-level diagnostics are explicitly introduced.
		}, nil
	}

	lo, hi := 0, len(sorted)
	for lo < hi {
		mid := (lo + hi + 1) / 2

		_, midCount, err := tryTags(mid, sorted, input)
		if err != nil {
			return FitResult{}, fmt.Errorf("budget: fitting iteration: %w", err)
		}

		if midCount <= input.TokenLimit {
			lo = mid
		} else {
			hi = mid - 1
		}
	}

	winnerMap, winnerCount, err := tryTags(lo, sorted, input)
	if err != nil {
		return FitResult{}, fmt.Errorf("budget: evaluate winner: %w", err)
	}

	return FitResult{
		Map:        winnerMap,
		TagCount:   lo,
		TokenCount: winnerCount,
		TokenLimit: input.TokenLimit,
		// Intentionally no warnings yet. Keep nil/empty until
		// budget-level diagnostics are explicitly introduced.
	}, nil
}

func sortTags(tags []model.RankedTag) []model.RankedTag {
	sorted := make([]model.RankedTag, len(tags))
	copy(sorted, tags)

	slices.SortStableFunc(sorted, func(a, b model.RankedTag) int {
		if a.Rank > b.Rank {
			return -1
		}
		if a.Rank < b.Rank {
			return 1
		}

		if cmp := strings.Compare(a.File, b.File); cmp != 0 {
			return cmp
		}

		if a.Tag.Line != b.Tag.Line {
			if a.Tag.Line < b.Tag.Line {
				return -1
			}
			return 1
		}

		if a.Tag.Column != b.Tag.Column {
			if a.Tag.Column < b.Tag.Column {
				return -1
			}
			return 1
		}

		if cmp := strings.Compare(a.Tag.Symbol, b.Tag.Symbol); cmp != 0 {
			return cmp
		}

		if a.Tag.Kind < b.Tag.Kind {
			return -1
		}
		if a.Tag.Kind > b.Tag.Kind {
			return 1
		}

		return 0
	})

	return sorted
}

func buildRenderInput(prefix []model.RankedTag, loader render.ContentLoader, chatFiles []string) render.RenderInput {
	ranks := make(map[string]float64, len(prefix))
	fileTagsMap := make(map[string][]model.Tag, len(prefix))

	for _, rankedTag := range prefix {
		if existing, ok := ranks[rankedTag.File]; !ok || rankedTag.Rank > existing {
			ranks[rankedTag.File] = rankedTag.Rank
		}
		fileTagsMap[rankedTag.File] = append(fileTagsMap[rankedTag.File], rankedTag.Tag)
	}

	files := make([]parser.FileResult, 0, len(fileTagsMap))
	for path, tags := range fileTagsMap {
		files = append(files, parser.FileResult{Path: path, Tags: tags})
	}

	slices.SortFunc(files, func(a, b parser.FileResult) int {
		return strings.Compare(a.Path, b.Path)
	})

	excluded := make(map[string]struct{}, len(chatFiles))
	for _, path := range chatFiles {
		excluded[path] = struct{}{}
	}

	return render.RenderInput{Ranks: ranks, Files: files, Loader: loader, ChatFiles: excluded}
}

func tryTags(n int, sorted []model.RankedTag, input FitInput) (string, int, error) {
	prefix := sorted[:n]
	renderInput := buildRenderInput(prefix, input.Loader, input.ChatFiles)

	rendered, err := input.Renderer.Render(renderInput)
	if err != nil {
		return "", 0, fmt.Errorf("budget: render: %w", err)
	}

	count, err := input.Tokenizer.CountTokens(rendered)
	if err != nil {
		return "", 0, fmt.Errorf("budget: tokenizer: %w", err)
	}

	return rendered, count, nil
}
