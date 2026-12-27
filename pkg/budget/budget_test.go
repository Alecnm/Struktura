package budget

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/alecnm/struktura/pkg/model"
	"github.com/alecnm/struktura/pkg/render"
	"github.com/alecnm/struktura/pkg/token"
)

type stubTokenizer struct {
	divisor int
	errAt   int
	calls   int
	err     error
}

func (s *stubTokenizer) CountTokens(text string) (int, error) {
	s.calls++
	if s.errAt > 0 && s.calls >= s.errAt {
		err := s.err
		if err == nil {
			err = errors.New("stub tokenizer error")
		}
		return 0, err
	}

	divisor := s.divisor
	if divisor <= 0 {
		divisor = 1
	}

	return len(text)/divisor + 1, nil
}

type headerCountTokenizer struct {
	errAt int
	calls int
	err   error
}

func (t *headerCountTokenizer) CountTokens(text string) (int, error) {
	t.calls++
	if t.errAt > 0 && t.calls >= t.errAt {
		err := t.err
		if err == nil {
			err = errors.New("header tokenizer error")
		}
		return 0, err
	}

	return strings.Count(text, "  (rank: "), nil
}

var _ token.Tokenizer = (*stubTokenizer)(nil)
var _ token.Tokenizer = (*headerCountTokenizer)(nil)

func mapLoader(files map[string][]string) render.ContentLoader {
	return func(path string) ([]string, error) {
		lines, ok := files[path]
		if !ok {
			return nil, fmt.Errorf("missing file %q", path)
		}
		return lines, nil
	}
}

func makeRankedTags(count int) []model.RankedTag {
	tags := make([]model.RankedTag, 0, count)
	for i := range count {
		tags = append(tags, model.RankedTag{
			File: fmt.Sprintf("pkg/f%03d.go", i),
			Rank: float64(count - i),
			Tag: model.Tag{
				Kind:   model.KindDef,
				Symbol: fmt.Sprintf("sym%03d", i),
				Line:   1,
				Column: 1,
			},
		})
	}
	return tags
}

func loaderForTags(tags []model.RankedTag) render.ContentLoader {
	files := make(map[string][]string, len(tags))
	for _, tagged := range tags {
		files[tagged.File] = []string{"line1"}
	}
	return mapLoader(files)
}

func TestFitDegenerateCases(t *testing.T) {
	t.Parallel()

	someTags := makeRankedTags(5)

	tests := []struct {
		name       string
		input      FitInput
		wantResult FitResult
	}{
		{
			name: "EmptyTags",
			input: FitInput{
				Tags:       nil,
				TokenLimit: 500,
				Renderer:   render.Renderer{},
				Loader:     nil,
				Tokenizer:  &stubTokenizer{},
			},
			wantResult: FitResult{TokenLimit: 500},
		},
		{
			name: "ZeroLimit",
			input: FitInput{
				Tags:       someTags,
				TokenLimit: 0,
				Renderer:   render.Renderer{},
				Loader:     nil,
				Tokenizer:  &stubTokenizer{},
			},
			wantResult: FitResult{TokenLimit: 0},
		},
		{
			name: "EmptyAndZeroLimit",
			input: FitInput{
				Tags:       nil,
				TokenLimit: 0,
				Renderer:   render.Renderer{},
				Loader:     nil,
				Tokenizer:  &stubTokenizer{},
			},
			wantResult: FitResult{TokenLimit: 0},
		},
		{
			name: "NegativeLimit",
			input: FitInput{
				Tags:       someTags,
				TokenLimit: -5,
				Renderer:   render.Renderer{},
				Loader:     nil,
				Tokenizer:  &stubTokenizer{},
			},
			wantResult: FitResult{TokenLimit: -5},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tok := &stubTokenizer{}
			tc.input.Tokenizer = tok

			got, err := Fit(tc.input)
			if err != nil {
				t.Fatalf("Fit returned error: %v", err)
			}
			assertFitResultEqual(t, got, tc.wantResult)
			if tok.calls != 0 {
				t.Fatalf("expected tokenizer to not be called, got %d calls", tok.calls)
			}
		})
	}
}

func TestFitBudgetScenarios(t *testing.T) {
	t.Parallel()

	tags := makeRankedTags(12)
	loader := loaderForTags(tags)

	tests := []struct {
		name           string
		tokenLimit     int
		wantTagCount   int
		wantExactCount bool
	}{
		{name: "FullMapFits", tokenLimit: 20, wantTagCount: 12, wantExactCount: true},
		{name: "ExactFullMapEqualsTokenLimit", tokenLimit: 12, wantTagCount: 12, wantExactCount: true},
		{name: "PartialSubsetFits", tokenLimit: 7, wantTagCount: 7, wantExactCount: true},
		{name: "ExactBoundary", tokenLimit: 5, wantTagCount: 5, wantExactCount: true},
		{name: "LimitLargerThanFullMap", tokenLimit: 999999, wantTagCount: 12, wantExactCount: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tok := &headerCountTokenizer{}
			result, err := Fit(FitInput{
				Tags:       tags,
				TokenLimit: tc.tokenLimit,
				Renderer:   render.Renderer{},
				Loader:     loader,
				Tokenizer:  tok,
			})
			if err != nil {
				t.Fatalf("Fit returned error: %v", err)
			}

			if tc.wantExactCount {
				if result.TagCount != tc.wantTagCount {
					t.Fatalf("TagCount mismatch: got %d want %d", result.TagCount, tc.wantTagCount)
				}
			}
			if result.TokenCount > result.TokenLimit {
				t.Fatalf("token budget exceeded: got=%d limit=%d", result.TokenCount, result.TokenLimit)
			}
			if result.TokenLimit != tc.tokenLimit {
				t.Fatalf("TokenLimit mismatch: got %d want %d", result.TokenLimit, tc.tokenLimit)
			}
		})
	}
}

func TestFitErrorPropagation(t *testing.T) {
	t.Parallel()

	tags := makeRankedTags(16)
	loader := loaderForTags(tags)

	t.Run("TokenizerAlwaysFails", func(t *testing.T) {
		sentinel := errors.New("tokenizer fail")
		tok := &stubTokenizer{errAt: 1, err: sentinel}

		result, err := Fit(FitInput{
			Tags:       tags,
			TokenLimit: 100,
			Renderer:   render.Renderer{},
			Loader:     loader,
			Tokenizer:  tok,
		})
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !errors.Is(err, sentinel) {
			t.Fatalf("expected wrapped sentinel error, got %v", err)
		}
		assertZeroFitResult(t, result)
	})

	t.Run("TokenizerFailsMidSearch", func(t *testing.T) {
		sentinel := errors.New("tokenizer fail mid-search")
		tok := &stubTokenizer{divisor: 1, errAt: 3, err: sentinel}

		result, err := Fit(FitInput{
			Tags:       tags,
			TokenLimit: 1,
			Renderer:   render.Renderer{},
			Loader:     loader,
			Tokenizer:  tok,
		})
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !errors.Is(err, sentinel) {
			t.Fatalf("expected wrapped sentinel error, got %v", err)
		}
		assertZeroFitResult(t, result)
	})

	t.Run("RendererAlwaysFails", func(t *testing.T) {
		tok := &stubTokenizer{}

		result, err := Fit(FitInput{
			Tags:       tags,
			TokenLimit: 100,
			Renderer:   render.Renderer{},
			Loader:     nil,
			Tokenizer:  tok,
		})
		if err == nil {
			t.Fatal("expected error, got nil")
		}
		if !strings.Contains(err.Error(), "budget: render") {
			t.Fatalf("expected render-wrapped error, got %v", err)
		}
		assertZeroFitResult(t, result)
	})
}

func assertZeroFitResult(t *testing.T, result FitResult) {
	t.Helper()
	if result.Map != "" || result.TagCount != 0 || result.TokenCount != 0 || result.TokenLimit != 0 || len(result.Warnings) != 0 {
		t.Fatalf("expected zero FitResult on error, got %+v", result)
	}
}

func assertFitResultEqual(t *testing.T, got, want FitResult) {
	t.Helper()
	if got.Map != want.Map || got.TagCount != want.TagCount || got.TokenCount != want.TokenCount || got.TokenLimit != want.TokenLimit {
		t.Fatalf("Fit result mismatch: got %+v want %+v", got, want)
	}
	if len(got.Warnings) != len(want.Warnings) {
		t.Fatalf("warning length mismatch: got=%d want=%d", len(got.Warnings), len(want.Warnings))
	}
}

func TestSortTagsOrder(t *testing.T) {
	t.Parallel()

	t.Run("SortOrderByRankDesc", func(t *testing.T) {
		sorted := sortTags([]model.RankedTag{
			{File: "pkg/c.go", Rank: 0.1, Tag: model.Tag{Line: 1, Column: 1}},
			{File: "pkg/a.go", Rank: 0.9, Tag: model.Tag{Line: 1, Column: 1}},
			{File: "pkg/b.go", Rank: 0.5, Tag: model.Tag{Line: 1, Column: 1}},
		})

		if sorted[0].Rank != 0.9 || sorted[1].Rank != 0.5 || sorted[2].Rank != 0.1 {
			t.Fatalf("unexpected rank ordering: %+v", sorted)
		}
	})

	t.Run("SortOrderTieBreakPath", func(t *testing.T) {
		sorted := sortTags([]model.RankedTag{
			{File: "pkg/b.go", Rank: 0.7, Tag: model.Tag{Line: 1, Column: 1}},
			{File: "pkg/a.go", Rank: 0.7, Tag: model.Tag{Line: 1, Column: 1}},
		})

		if sorted[0].File != "pkg/a.go" || sorted[1].File != "pkg/b.go" {
			t.Fatalf("unexpected path ordering: %+v", sorted)
		}
	})

	t.Run("SortOrderTieBreakLine", func(t *testing.T) {
		sorted := sortTags([]model.RankedTag{
			{File: "pkg/a.go", Rank: 0.7, Tag: model.Tag{Line: 10, Column: 1}},
			{File: "pkg/a.go", Rank: 0.7, Tag: model.Tag{Line: 5, Column: 1}},
		})

		if sorted[0].Tag.Line != 5 || sorted[1].Tag.Line != 10 {
			t.Fatalf("unexpected line ordering: %+v", sorted)
		}
	})

	t.Run("SortOrderTieBreakColumn", func(t *testing.T) {
		sorted := sortTags([]model.RankedTag{
			{File: "pkg/a.go", Rank: 0.7, Tag: model.Tag{Line: 5, Column: 20}},
			{File: "pkg/a.go", Rank: 0.7, Tag: model.Tag{Line: 5, Column: 5}},
		})

		if sorted[0].Tag.Column != 5 || sorted[1].Tag.Column != 20 {
			t.Fatalf("unexpected column ordering: %+v", sorted)
		}
	})
}

func TestFitDeterminism(t *testing.T) {
	t.Parallel()

	tags := makeRankedTags(15)
	loader := loaderForTags(tags)

	resultA, err := Fit(FitInput{
		Tags:       tags,
		TokenLimit: 8,
		Renderer:   render.Renderer{},
		Loader:     loader,
		Tokenizer:  &headerCountTokenizer{},
	})
	if err != nil {
		t.Fatalf("first Fit returned error: %v", err)
	}

	resultB, err := Fit(FitInput{
		Tags:       tags,
		TokenLimit: 8,
		Renderer:   render.Renderer{},
		Loader:     loader,
		Tokenizer:  &headerCountTokenizer{},
	})
	if err != nil {
		t.Fatalf("second Fit returned error: %v", err)
	}

	if resultA.Map != resultB.Map || resultA.TagCount != resultB.TagCount || resultA.TokenCount != resultB.TokenCount {
		t.Fatalf("expected deterministic output, got A=%+v B=%+v", resultA, resultB)
	}
}

func TestFitProperties(t *testing.T) {
	t.Parallel()

	t.Run("BudgetNeverExceeded", func(t *testing.T) {
		for i := 1; i <= 50; i++ {
			tags := makeRankedTags(i)
			limit := (i*7)%50 + 1
			result, err := Fit(FitInput{
				Tags:       tags,
				TokenLimit: limit,
				Renderer:   render.Renderer{},
				Loader:     loaderForTags(tags),
				Tokenizer:  &headerCountTokenizer{},
			})
			if err != nil {
				t.Fatalf("Fit returned error for i=%d: %v", i, err)
			}
			if result.TokenCount > result.TokenLimit {
				t.Fatalf("budget exceeded for i=%d: got=%d limit=%d", i, result.TokenCount, result.TokenLimit)
			}
		}
	})

	t.Run("MonotonicityLargerLimitMoreTags", func(t *testing.T) {
		tags := makeRankedTags(30)
		loader := loaderForTags(tags)

		resultSmall, err := Fit(FitInput{
			Tags:       tags,
			TokenLimit: 10,
			Renderer:   render.Renderer{},
			Loader:     loader,
			Tokenizer:  &headerCountTokenizer{},
		})
		if err != nil {
			t.Fatalf("Fit small limit returned error: %v", err)
		}

		resultLarge, err := Fit(FitInput{
			Tags:       tags,
			TokenLimit: 20,
			Renderer:   render.Renderer{},
			Loader:     loader,
			Tokenizer:  &headerCountTokenizer{},
		})
		if err != nil {
			t.Fatalf("Fit large limit returned error: %v", err)
		}

		if resultSmall.TagCount > resultLarge.TagCount {
			t.Fatalf("monotonicity violated: small=%d large=%d", resultSmall.TagCount, resultLarge.TagCount)
		}
	})

	t.Run("EqualLimitsEqualResults", func(t *testing.T) {
		tags := makeRankedTags(30)
		loader := loaderForTags(tags)

		resultA, err := Fit(FitInput{
			Tags:       tags,
			TokenLimit: 14,
			Renderer:   render.Renderer{},
			Loader:     loader,
			Tokenizer:  &headerCountTokenizer{},
		})
		if err != nil {
			t.Fatalf("Fit resultA returned error: %v", err)
		}

		resultB, err := Fit(FitInput{
			Tags:       tags,
			TokenLimit: 14,
			Renderer:   render.Renderer{},
			Loader:     loader,
			Tokenizer:  &headerCountTokenizer{},
		})
		if err != nil {
			t.Fatalf("Fit resultB returned error: %v", err)
		}

		if resultA.TagCount != resultB.TagCount || resultA.TokenCount != resultB.TokenCount {
			t.Fatalf("equal limits produced unequal counts: A=%+v B=%+v", resultA, resultB)
		}
	})
}
