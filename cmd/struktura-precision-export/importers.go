package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/alecnm/struktura/pkg/repomap"
)

// decodePrecisionImport accepts native Struktura precision JSON, SCIP JSON,
// LSIF JSONL, JSONL PrecisionReference records, or a JSON array of references.
func decodePrecisionImport(root string, raw []byte, path string) (repomap.PrecisionIndex, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return repomap.PrecisionIndex{Version: "1"}, nil
	}
	// JSON array of PrecisionReference records.
	if trimmed[0] == '[' {
		var refs []repomap.PrecisionReference
		if err := json.Unmarshal(trimmed, &refs); err != nil {
			return repomap.PrecisionIndex{}, fmt.Errorf("decode precision JSON array %q: %w", path, err)
		}
		return repomap.PrecisionIndex{Version: "1", References: refs}, nil
	}
	// JSON object: native precision sidecar, SCIP JSON, or single JSONL line.
	if trimmed[0] == '{' {
		var probe map[string]json.RawMessage
		if err := json.Unmarshal(trimmed, &probe); err != nil {
			// May be JSONL (multiple objects).
			return decodeJSONLines(root, trimmed, path)
		}
		if _, ok := probe["documents"]; ok {
			return decodeSCIPJSON(trimmed)
		}
		if _, ok := probe["references"]; ok {
			var index repomap.PrecisionIndex
			if err := json.Unmarshal(trimmed, &index); err != nil {
				return repomap.PrecisionIndex{}, fmt.Errorf("decode precision import %q: %w", path, err)
			}
			return index, nil
		}
		if _, ok := probe["type"]; ok {
			return decodeJSONLines(root, trimmed, path)
		}
		// A single reference object.
		var ref repomap.PrecisionReference
		if err := json.Unmarshal(trimmed, &ref); err != nil {
			return repomap.PrecisionIndex{}, fmt.Errorf("decode precision import %q: %w", path, err)
		}
		if ref.File != "" && ref.TargetFile != "" {
			return repomap.PrecisionIndex{Version: "1", References: []repomap.PrecisionReference{ref}}, nil
		}
		return repomap.PrecisionIndex{}, fmt.Errorf("decode precision import %q: unrecognized JSON object", path)
	}
	return repomap.PrecisionIndex{}, fmt.Errorf("decode precision import %q: unsupported content", path)
}

type scipOccurrence struct {
	Range       []int  `json:"range"`
	Symbol      string `json:"symbol"`
	SymbolRoles int    `json:"symbol_roles"`
}

type scipDocument struct {
	RelativePath string           `json:"relative_path"`
	Occurrences  []scipOccurrence `json:"occurrences"`
	Symbols      []struct {
		Symbol      string `json:"symbol"`
		DisplayName string `json:"display_name"`
	} `json:"symbols"`
}

type scipIndexJSON struct {
	Documents []scipDocument `json:"documents"`
}

func decodeSCIPJSON(raw []byte) (repomap.PrecisionIndex, error) {
	var scip scipIndexJSON
	if err := json.Unmarshal(raw, &scip); err != nil {
		return repomap.PrecisionIndex{}, fmt.Errorf("decode SCIP JSON: %w", err)
	}
	type definition struct {
		file string
		line int
		name string
	}
	displayNames := make(map[string]string)
	for _, doc := range scip.Documents {
		for _, symbol := range doc.Symbols {
			if symbol.Symbol != "" && symbol.DisplayName != "" {
				displayNames[symbol.Symbol] = symbol.DisplayName
			}
		}
	}
	defs := make(map[string]definition)
	for _, doc := range scip.Documents {
		file := normalizeImportPath(doc.RelativePath)
		if file == "" {
			continue
		}
		for _, occ := range doc.Occurrences {
			if occ.Symbol == "" || len(occ.Range) < 3 || occ.SymbolRoles&1 == 0 {
				continue
			}
			if _, exists := defs[occ.Symbol]; exists {
				continue
			}
			name := displayNames[occ.Symbol]
			if name == "" {
				name = scipSymbolName(occ.Symbol)
			}
			defs[occ.Symbol] = definition{file: file, line: occ.Range[0] + 1, name: name}
		}
	}
	refs := make([]repomap.PrecisionReference, 0)
	for _, doc := range scip.Documents {
		file := normalizeImportPath(doc.RelativePath)
		if file == "" {
			continue
		}
		for _, occ := range doc.Occurrences {
			if occ.Symbol == "" || len(occ.Range) < 3 || occ.SymbolRoles&1 != 0 {
				continue
			}
			def, ok := defs[occ.Symbol]
			if !ok || def.file == file {
				continue
			}
			name := def.name
			if name == "" {
				name = scipSymbolName(occ.Symbol)
			}
			if name == "" {
				continue
			}
			refs = append(refs, repomap.PrecisionReference{
				File:         file,
				Line:         occ.Range[0] + 1,
				Symbol:       name,
				TargetFile:   def.file,
				TargetSymbol: name,
				Weight:       1,
			})
		}
	}
	return normalizePrecisionIndex(repomap.PrecisionIndex{Version: "1", References: refs}), nil
}

func scipSymbolName(symbol string) string {
	symbol = strings.TrimSpace(symbol)
	if symbol == "" {
		return ""
	}
	fields := strings.Fields(symbol)
	desc := fields[len(fields)-1]
	desc = strings.TrimRight(desc, ".!$#")
	desc = strings.TrimSuffix(desc, "()")
	// Prefer the last descriptor segment (Class#method(). / namespace/name).
	for _, sep := range []string{"/", "#"} {
		if idx := strings.LastIndex(desc, sep); idx >= 0 {
			desc = desc[idx+1:]
		}
	}
	desc = strings.TrimRight(desc, ".!#$~")
	if idx := strings.LastIndex(desc, "."); idx >= 0 {
		desc = desc[idx+1:]
	}
	return strings.TrimSpace(desc)
}

type lsifPosition struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type lsifEntry struct {
	ID       int           `json:"id"`
	Type     string        `json:"type"`
	Label    string        `json:"label"`
	URI      string        `json:"uri"`
	Start    *lsifPosition `json:"start"`
	End      *lsifPosition `json:"end"`
	OutV     int           `json:"outV"`
	InV      int           `json:"inV"`
	InVs     []int         `json:"inVs"`
	Document int           `json:"document"`
}

type lsifRange struct {
	file string
	line int
	col  int
}

// decodeJSONLines handles LSIF JSONL and plain PrecisionReference JSONL.
func decodeJSONLines(root string, raw []byte, path string) (repomap.PrecisionIndex, error) {
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	entries := make([]lsifEntry, 0)
	refs := make([]repomap.PrecisionReference, 0)
	isLSIF := false
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 {
			continue
		}
		var entry lsifEntry
		if err := json.Unmarshal(line, &entry); err != nil {
			return repomap.PrecisionIndex{}, fmt.Errorf("decode JSONL import %q: %w", path, err)
		}
		if entry.Type == "vertex" || entry.Type == "edge" {
			isLSIF = true
			entries = append(entries, entry)
			continue
		}
		var ref repomap.PrecisionReference
		if err := json.Unmarshal(line, &ref); err != nil {
			return repomap.PrecisionIndex{}, fmt.Errorf("decode reference JSONL %q: %w", path, err)
		}
		if ref.File != "" && ref.TargetFile != "" {
			refs = append(refs, ref)
		}
	}
	if err := scanner.Err(); err != nil {
		return repomap.PrecisionIndex{}, err
	}
	if isLSIF {
		lsifRefs, err := decodeLSIF(root, entries)
		if err != nil {
			return repomap.PrecisionIndex{}, err
		}
		refs = append(refs, lsifRefs...)
	}
	return normalizePrecisionIndex(repomap.PrecisionIndex{Version: "1", References: refs}), nil
}

func decodeLSIF(root string, entries []lsifEntry) ([]repomap.PrecisionReference, error) {
	docs := make(map[int]string)
	ranges := make(map[int]lsifRange)
	for _, e := range entries {
		if e.Type != "vertex" {
			continue
		}
		switch e.Label {
		case "document":
			if p := lsifDocumentPath(root, e.URI); p != "" {
				docs[e.ID] = p
			}
		case "range":
			if e.Start != nil {
				ranges[e.ID] = lsifRange{line: e.Start.Line + 1, col: e.Start.Character}
			}
		}
	}
	for _, e := range entries {
		if e.Type != "edge" {
			continue
		}
		if e.Label == "contains" {
			file := docs[e.OutV]
			for _, id := range e.InVs {
				r := ranges[id]
				r.file = file
				ranges[id] = r
			}
		}
	}
	items := make(map[int][]int)
	links := make(map[int][]int) // source range -> result ids
	for _, e := range entries {
		if e.Type != "edge" {
			continue
		}
		switch e.Label {
		case "item":
			items[e.OutV] = append(items[e.OutV], e.InVs...)
			if e.InV != 0 {
				items[e.OutV] = append(items[e.OutV], e.InV)
			}
		case "definition", "reference", "next":
			if e.OutV != 0 && e.InV != 0 {
				links[e.OutV] = append(links[e.OutV], e.InV)
			}
		}
	}
	lineCache := make(map[string][]string)
	lineAt := func(file string, line int) string {
		lines, ok := lineCache[file]
		if !ok {
			abs := file
			if !filepath.IsAbs(abs) {
				abs = filepath.Join(root, filepath.FromSlash(file))
			}
			raw, err := os.ReadFile(abs)
			if err == nil {
				lines = strings.Split(string(raw), "\n")
			}
			lineCache[file] = lines
		}
		if line < 1 || line > len(lines) {
			return ""
		}
		return lines[line-1]
	}
	symbolName := func(r lsifRange) string {
		text := lineAt(r.file, r.line)
		if text != "" {
			start := r.col
			if start < 0 {
				start = 0
			}
			if start > len(text) {
				start = len(text)
			}
			rest := text[start:]
			rest = strings.TrimLeft(rest, " \t")
			end := 0
			for i, ch := range rest {
				if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || ch == '$' {
					end = i + 1
					continue
				}
				break
			}
			if end > 0 {
				return rest[:end]
			}
			fields := strings.FieldsFunc(text, func(r rune) bool {
				return !((r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_' || r == '$')
			})
			if len(fields) > 0 {
				return fields[len(fields)-1]
			}
		}
		base := filepath.Base(r.file)
		return strings.TrimSuffix(base, filepath.Ext(base))
	}
	refs := make([]repomap.PrecisionReference, 0)
	for srcID, resultIDs := range links {
		src, ok := ranges[srcID]
		if !ok || src.file == "" {
			continue
		}
		for _, resultID := range resultIDs {
			for _, targetID := range items[resultID] {
				dst, ok := ranges[targetID]
				if !ok || dst.file == "" {
					continue
				}
				if dst.file == src.file && dst.line == src.line {
					continue
				}
				name := symbolName(dst)
				if name == "" {
					continue
				}
				refs = append(refs, repomap.PrecisionReference{
					File:         src.file,
					Line:         src.line,
					Symbol:       name,
					TargetFile:   dst.file,
					TargetSymbol: name,
					Weight:       1,
				})
			}
		}
	}
	return refs, nil
}

func lsifDocumentPath(root, uri string) string {
	value := strings.TrimSpace(uri)
	value = strings.TrimPrefix(value, "file://")
	if value == "" {
		return ""
	}
	if filepath.IsAbs(value) {
		if rel, err := filepath.Rel(root, value); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
		return filepath.ToSlash(value)
	}
	return normalizeImportPath(value)
}

func normalizeImportPath(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	value = filepath.ToSlash(filepath.Clean(value))
	value = strings.TrimPrefix(value, "./")
	if value == "." {
		return ""
	}
	return value
}
