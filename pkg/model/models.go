package model

import "fmt"

// TagKind classifies extracted symbols as definitions or references.
type TagKind string

const (
	KindDef TagKind = "def"
	KindRef TagKind = "ref"
)

// Validate ensures TagKind remains within the canonical contract.
func (k TagKind) Validate() error {
	switch k {
	case KindDef, KindRef:
		return nil
	default:
		return fmt.Errorf("invalid tag kind %q: expected one of %q, %q", k, KindDef, KindRef)
	}
}

// ParseTagKind validates and returns a canonical TagKind.
func ParseTagKind(raw string) (TagKind, error) {
	kind := TagKind(raw)
	if err := kind.Validate(); err != nil {
		return "", err
	}
	return kind, nil
}

// Tag is a canonical symbol unit extracted during parsing.
type Tag struct {
	Kind      TagKind `json:"kind"`
	Symbol    string  `json:"symbol"`
	Line      int     `json:"line"`
	Column    int     `json:"column,omitempty"`
	EndLine   int     `json:"end_line,omitempty"`
	Qualifier string  `json:"qualifier,omitempty"`
	Receiver  string  `json:"receiver,omitempty"`
	Interface bool    `json:"interface,omitempty"`
}

// TypeBinding describes one local name bound to a type name in a parsed file.
type TypeBinding struct {
	Name string `json:"name,omitempty"`
	Type string `json:"type,omitempty"`
}

// Import describes one import binding observed in a parsed file.
//
// Alias is the local binding name. Path is the imported package or module path.
// Symbol is set for from-style imports that bind a specific symbol.
type Import struct {
	Alias  string `json:"alias,omitempty"`
	Path   string `json:"path,omitempty"`
	Symbol string `json:"symbol,omitempty"`
}

// FileReport summarizes per-file extraction diagnostics.
type FileReport struct {
	Path     string   `json:"path"`
	DefCount int      `json:"def_count"`
	RefCount int      `json:"ref_count"`
	Errors   []string `json:"errors,omitempty"`
}

// RankedTag combines ranking output with the originating tag.
type RankedTag struct {
	File string  `json:"file"`
	Rank float64 `json:"rank"`
	Tag  Tag     `json:"tag"`
}

// MapResult is the canonical output payload for map generation stages.
type MapResult struct {
	Files        []FileReport `json:"files"`
	RankedTags   []RankedTag  `json:"ranked_tags"`
	Warnings     []string     `json:"warnings,omitempty"`
	ChangedFiles []string     `json:"changed_files,omitempty"`
}

// NeighborDirection classifies a neighborhood item relative to a target.
type NeighborDirection string

const (
	// NeighborCaller is a file or symbol that references the target.
	NeighborCaller NeighborDirection = "caller"
	// NeighborCallee is a symbol referenced by the target symbol.
	NeighborCallee NeighborDirection = "callee"
	// NeighborDependency is a file referenced by the target file.
	NeighborDependency NeighborDirection = "dependency"
)

// NeighborhoodRequest is the transport-agnostic input for a Level 1
// neighborhood query.
type NeighborhoodRequest struct {
	Root         string   `json:"root"`
	Target       string   `json:"target"`
	Hops         int      `json:"hops"`
	TokenBudget  int      `json:"token_budget"`
	MaxFileSize  int64    `json:"max_file_size,omitempty"`
	IgnoreDirs   []string `json:"ignore_dirs,omitempty"`
	ChatFiles    []string `json:"chat_files,omitempty"`
	ChangedFiles []string `json:"changed_files,omitempty"`
	GitChanged   bool     `json:"git_changed,omitempty"`
}

// NeighborhoodItem is one caller, callee, or dependency entry.
type NeighborhoodItem struct {
	Direction  NeighborDirection `json:"direction"`
	File       string            `json:"file"`
	Line       int               `json:"line"`
	Symbol     string            `json:"symbol,omitempty"`
	Weight     float64           `json:"weight"`
	Hops       int               `json:"hops"`
	Confidence string            `json:"confidence,omitempty"`
}

// NeighborhoodResponse is the transport-agnostic output of a Level 1
// neighborhood query.
type NeighborhoodResponse struct {
	Target       string             `json:"target"`
	TargetFiles  []string           `json:"target_files,omitempty"`
	Items        []NeighborhoodItem `json:"items"`
	Truncated    bool               `json:"truncated"`
	TokenCount   int                `json:"token_count"`
	Warnings     []string           `json:"warnings,omitempty"`
	ChangedFiles []string           `json:"changed_files,omitempty"`
}

// SymbolBodyRequest is the transport-agnostic input for a Level 2 surgical
// symbol-body query.
type SymbolBodyRequest struct {
	Root        string `json:"root"`
	File        string `json:"file"`
	Symbol      string `json:"symbol"`
	MaxLines    int    `json:"max_lines,omitempty"`
	MaxFileSize int64  `json:"max_file_size,omitempty"`
}

// SymbolBodyResponse is the transport-agnostic output of a Level 2 surgical
// symbol-body query.
type SymbolBodyResponse struct {
	File       string   `json:"file"`
	Symbol     string   `json:"symbol"`
	StartLine  int      `json:"start_line"`
	EndLine    int      `json:"end_line"`
	Lines      []string `json:"lines"`
	Truncated  bool     `json:"truncated"`
	TokenCount int      `json:"token_count"`
}

// SearchMatchKind classifies one lexical search result.
type SearchMatchKind string

const (
	// SearchMatchSymbol is a definition or reference tag match.
	SearchMatchSymbol SearchMatchKind = "symbol"
	// SearchMatchFile is a repo-relative file path match.
	SearchMatchFile SearchMatchKind = "file"
)

// SearchMode selects the search ranking strategy.
type SearchMode string

const (
	// SearchModeLexical uses whole-query substring matching (default).
	SearchModeLexical SearchMode = "lexical"
	// SearchModeVector uses deterministic local feature-hashed vector similarity.
	SearchModeVector SearchMode = "vector"
	// SearchModeHybrid fuses lexical BM25, local vector, and optional semantic
	// provider results.
	SearchModeHybrid SearchMode = "hybrid"
)

// SearchSymbolsRequest is the transport-agnostic input for a lexical or vector
// symbol and file search.
type SearchSymbolsRequest struct {
	Root              string     `json:"root"`
	Query             string     `json:"query"`
	TokenBudget       int        `json:"token_budget"`
	IncludeReferences bool       `json:"include_references,omitempty"`
	MaxFileSize       int64      `json:"max_file_size,omitempty"`
	IgnoreDirs        []string   `json:"ignore_dirs,omitempty"`
	Mode              SearchMode `json:"mode,omitempty"`
}

// SearchItem is one lexical symbol or file search result.
type SearchItem struct {
	Kind    SearchMatchKind `json:"kind"`
	File    string          `json:"file"`
	Line    int             `json:"line,omitempty"`
	Column  int             `json:"column,omitempty"`
	EndLine int             `json:"end_line,omitempty"`
	Symbol  string          `json:"symbol,omitempty"`
	TagKind TagKind         `json:"tag_kind,omitempty"`
	Score   float64         `json:"score,omitempty"`
}

// SearchSymbolsResponse is the transport-agnostic output of a search.
type SearchSymbolsResponse struct {
	Query      string       `json:"query"`
	Mode       SearchMode   `json:"mode,omitempty"`
	Items      []SearchItem `json:"items"`
	Truncated  bool         `json:"truncated"`
	TokenCount int          `json:"token_count"`
	Warnings   []string     `json:"warnings,omitempty"`
}

// FileOutlineRequest is the transport-agnostic input for a file structural
// outline.
type FileOutlineRequest struct {
	Root        string `json:"root"`
	File        string `json:"file"`
	TokenBudget int    `json:"token_budget"`
	MaxFileSize int64  `json:"max_file_size,omitempty"`
}

// OutlineItem is one definition entry in a file outline.
type OutlineItem struct {
	Kind      TagKind `json:"kind"`
	Symbol    string  `json:"symbol"`
	Line      int     `json:"line"`
	Column    int     `json:"column,omitempty"`
	EndLine   int     `json:"end_line,omitempty"`
	Receiver  string  `json:"receiver,omitempty"`
	Interface bool    `json:"interface,omitempty"`
}

// FileOutlineResponse is the transport-agnostic output of a file outline.
type FileOutlineResponse struct {
	File       string        `json:"file"`
	Items      []OutlineItem `json:"items"`
	Truncated  bool          `json:"truncated"`
	TokenCount int           `json:"token_count"`
}

// ContextItem is one budgeted context unit returned by BuildContext.
type ContextItem struct {
	Kind       string  `json:"kind"`
	File       string  `json:"file"`
	Symbol     string  `json:"symbol,omitempty"`
	Line       int     `json:"line,omitempty"`
	EndLine    int     `json:"end_line,omitempty"`
	Detail     string  `json:"detail,omitempty"`
	Text       string  `json:"text,omitempty"`
	Tokens     int     `json:"tokens,omitempty"`
	Score      float64 `json:"score,omitempty"`
	Confidence string  `json:"confidence,omitempty"`
}

// BuildContextRequest is the transport-agnostic input for budgeted cross-file
// context assembly.
type BuildContextRequest struct {
	Root         string   `json:"root"`
	Query        string   `json:"query,omitempty"`
	Targets      []string `json:"targets,omitempty"`
	TokenBudget  int      `json:"token_budget"`
	DetailLevel  string   `json:"detail_level,omitempty"`
	MaxFileSize  int64    `json:"max_file_size,omitempty"`
	IgnoreDirs   []string `json:"ignore_dirs,omitempty"`
	ChatFiles    []string `json:"chat_files,omitempty"`
	ChangedFiles []string `json:"changed_files,omitempty"`
	GitChanged   bool     `json:"git_changed,omitempty"`
}

// BuildContextResponse is the transport-agnostic output of BuildContext.
type BuildContextResponse struct {
	Query      string        `json:"query,omitempty"`
	Targets    []string      `json:"targets,omitempty"`
	Items      []ContextItem `json:"items"`
	Truncated  bool          `json:"truncated"`
	TokenCount int           `json:"token_count"`
	Warnings   []string      `json:"warnings,omitempty"`
}

// ImpactItem is one impacted file entry returned by ImpactAnalysis.
type ImpactItem struct {
	File       string   `json:"file"`
	Hops       int      `json:"hops"`
	Weight     float64  `json:"weight,omitempty"`
	Symbols    []string `json:"symbols,omitempty"`
	Test       bool     `json:"test,omitempty"`
	Confidence string   `json:"confidence,omitempty"`
}

// ImpactAnalysisRequest is the transport-agnostic input for reverse
// caller/impact analysis.
type ImpactAnalysisRequest struct {
	Root        string   `json:"root"`
	Target      string   `json:"target"`
	Hops        int      `json:"hops,omitempty"`
	TokenBudget int      `json:"token_budget"`
	MaxFileSize int64    `json:"max_file_size,omitempty"`
	IgnoreDirs  []string `json:"ignore_dirs,omitempty"`
}

// ImpactAnalysisResponse is the transport-agnostic output of ImpactAnalysis.
type ImpactAnalysisResponse struct {
	Target       string       `json:"target"`
	TargetFiles  []string     `json:"target_files,omitempty"`
	Items        []ImpactItem `json:"items"`
	RelatedTests []string     `json:"related_tests,omitempty"`
	Truncated    bool         `json:"truncated"`
	TokenCount   int          `json:"token_count"`
	Warnings     []string     `json:"warnings,omitempty"`
}
