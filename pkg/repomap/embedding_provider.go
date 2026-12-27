package repomap

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"slices"
	"strings"

	"github.com/alecnm/struktura/pkg/model"
)

// QueryEmbedder turns a search query into a vector matching a precomputed
// embedding index. The deterministic HashQueryEmbedder is used when nil is
// passed to LoadFileEmbeddingProvider; callers with an external/local model can
// supply their own implementation without adding credentials to the server.
type QueryEmbedder interface {
	EmbedQuery(ctx context.Context, query string) ([]float64, error)
}

// QueryEmbedderFunc adapts a function to QueryEmbedder.
type QueryEmbedderFunc func(ctx context.Context, query string) ([]float64, error)

// EmbedQuery calls f.
func (f QueryEmbedderFunc) EmbedQuery(ctx context.Context, query string) ([]float64, error) {
	return f(ctx, query)
}

// HashQueryEmbedder is the built-in deterministic, model-free query embedder.
// It uses the same token/trigram feature hashing as local vector search.
type HashQueryEmbedder struct{}

// EmbedQuery hashes query text into the default 256-dimensional feature vector.
func (HashQueryEmbedder) EmbedQuery(ctx context.Context, query string) ([]float64, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return vectorizeText(query), nil
}

// EmbeddingEntry is one precomputed embedding record in a file-backed index.
type EmbeddingEntry struct {
	Kind    model.SearchMatchKind `json:"kind,omitempty"`
	File    string                `json:"file"`
	Symbol  string                `json:"symbol,omitempty"`
	Line    int                   `json:"line,omitempty"`
	Column  int                   `json:"column,omitempty"`
	EndLine int                   `json:"end_line,omitempty"`
	TagKind model.TagKind         `json:"tag_kind,omitempty"`
	Vector  []float64             `json:"vector"`
}

// EmbeddingIndex is the JSON format loaded from a local/offline embeddings
// file. Vectors are expected to be produced by the same embedder used for
// queries; dimensions is optional metadata validated against entries.
type EmbeddingIndex struct {
	Version    string           `json:"version,omitempty"`
	Dimensions int              `json:"dimensions,omitempty"`
	Entries    []EmbeddingEntry `json:"entries"`
}

// FileEmbeddingProvider implements SemanticSearchProvider over a JSON file of
// precomputed vectors. It requires no external service or network call at query
// time.
type FileEmbeddingProvider struct {
	entries  []EmbeddingEntry
	embedder QueryEmbedder
	minScore float64
}

// LoadEmbeddingIndexFile reads and validates an EmbeddingIndex JSON file.
func LoadEmbeddingIndexFile(path string) (EmbeddingIndex, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return EmbeddingIndex{}, fmt.Errorf("read embedding index: %w", err)
	}
	var index EmbeddingIndex
	if err := json.Unmarshal(raw, &index); err != nil {
		return EmbeddingIndex{}, fmt.Errorf("decode embedding index: %w", err)
	}
	return index, nil
}

// LoadFileEmbeddingProvider loads a file-backed provider. A nil embedder uses
// HashQueryEmbedder.
func LoadFileEmbeddingProvider(path string, embedder QueryEmbedder) (*FileEmbeddingProvider, error) {
	index, err := LoadEmbeddingIndexFile(path)
	if err != nil {
		return nil, err
	}
	return NewFileEmbeddingProvider(index, embedder)
}

// NewFileEmbeddingProvider validates an in-memory embedding index and creates
// a provider.
func NewFileEmbeddingProvider(index EmbeddingIndex, embedder QueryEmbedder) (*FileEmbeddingProvider, error) {
	if embedder == nil {
		embedder = HashQueryEmbedder{}
	}
	entries := make([]EmbeddingEntry, 0, len(index.Entries))
	dimensions := index.Dimensions
	for _, entry := range index.Entries {
		entry.File = strings.TrimSpace(entry.File)
		if entry.File == "" || len(entry.Vector) == 0 {
			continue
		}
		if dimensions == 0 {
			dimensions = len(entry.Vector)
		}
		if len(entry.Vector) != dimensions {
			return nil, fmt.Errorf("embedding index entry %q has dimension %d, want %d", entry.File, len(entry.Vector), dimensions)
		}
		if entry.Kind == "" {
			if entry.Symbol != "" {
				entry.Kind = model.SearchMatchSymbol
			} else {
				entry.Kind = model.SearchMatchFile
			}
		}
		if entry.Symbol != "" && entry.TagKind == "" {
			entry.TagKind = model.KindDef
		}
		entries = append(entries, entry)
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("embedding index has no usable entries")
	}
	return &FileEmbeddingProvider{entries: entries, embedder: embedder, minScore: 0.02}, nil
}

// SetMinScore overrides the minimum cosine similarity accepted by Search.
func (p *FileEmbeddingProvider) SetMinScore(score float64) {
	if p == nil {
		return
	}
	if score < 0 {
		score = 0
	}
	if score > 1 {
		score = 1
	}
	p.minScore = score
}

// Search returns the top cosine-similar precomputed entries for query.
func (p *FileEmbeddingProvider) Search(ctx context.Context, query string, limit int) ([]model.SearchItem, error) {
	if p == nil {
		return nil, nil
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	queryVec, err := p.embedder.EmbedQuery(ctx, query)
	if err != nil {
		return nil, fmt.Errorf("embed query: %w", err)
	}
	if len(queryVec) == 0 {
		return nil, fmt.Errorf("embed query: empty vector")
	}
	if len(queryVec) != len(p.entries[0].Vector) {
		return nil, fmt.Errorf("embedding dimension mismatch: query=%d index=%d", len(queryVec), len(p.entries[0].Vector))
	}
	if limit <= 0 {
		limit = 50
	}
	type scored struct {
		item  model.SearchItem
		score float64
	}
	candidates := make([]scored, 0, len(p.entries))
	for _, entry := range p.entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		score := cosineSimilarityNormalized(queryVec, entry.Vector)
		if score < p.minScore {
			continue
		}
		if score > 1 {
			score = 1
		}
		candidates = append(candidates, scored{
			item: model.SearchItem{
				Kind:    entry.Kind,
				File:    entry.File,
				Line:    entry.Line,
				Column:  entry.Column,
				EndLine: entry.EndLine,
				Symbol:  entry.Symbol,
				TagKind: entry.TagKind,
			},
			score: score,
		})
	}
	slices.SortStableFunc(candidates, func(a, b scored) int {
		if a.score != b.score {
			if a.score > b.score {
				return -1
			}
			return 1
		}
		if a.item.File != b.item.File {
			return strings.Compare(a.item.File, b.item.File)
		}
		if a.item.Line != b.item.Line {
			if a.item.Line < b.item.Line {
				return -1
			}
			return 1
		}
		return strings.Compare(a.item.Symbol, b.item.Symbol)
	})
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	items := make([]model.SearchItem, 0, len(candidates))
	for _, candidate := range candidates {
		item := candidate.item
		item.Score = roundScore(candidate.score)
		items = append(items, item)
	}
	return items, nil
}

func cosineSimilarityNormalized(a, b []float64) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return 0
	}
	var dot, normA, normB float64
	for i := range a {
		dot += a[i] * b[i]
		normA += a[i] * a[i]
		normB += b[i] * b[i]
	}
	if normA == 0 || normB == 0 {
		return 0
	}
	return math.Max(0, dot/(math.Sqrt(normA)*math.Sqrt(normB)))
}
