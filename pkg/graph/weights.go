package graph

import "unicode"

// Scaling constants for edge-weight heuristics.
// Named and exported to enable future calibration against the parity suite.
// Aider source: aider/repomap.py:365 (get_ranked_tags).
const (
	// MentionedIdentScale boosts edges whose symbol appears in MentionedIdents.
	// Aider: MENTIONS_IDENT_SCALE = 10.0.
	MentionedIdentScale = 10.0

	// ChatFileRefScale boosts edges whose source file is in ChatFiles.
	// Aider: CHAT_FILE_SCALE = 10.0.
	ChatFileRefScale = 10.0

	// ChangedFileRefScale boosts edges whose source file is in ChangedFiles.
	ChangedFileRefScale = 5.0

	// StructuredNameMax is the cap for long structured-name boost
	// (snake_case / kebab-case / camelCase inflection).
	// Aider: approximately 1.5 for highly structured names.
	StructuredNameMax = 1.5

	// PrivateNameScale downweights symbols with a leading underscore.
	// Aider: 0.1.
	PrivateNameScale = 0.1

	// CommonNameFloor is the minimum factor for globally common symbols.
	// Aider: 0.1.
	CommonNameFloor = 0.1

	// CommonNameThreshold is the definition-frequency trigger (0-1 fraction)
	// above which a symbol is considered common and downweighted.
	// Aider: 0.10.
	CommonNameThreshold = 0.10
)

const minPositiveWeight = 1e-6

// SymbolWeight returns a composite multiplier (baseline 1.0) for a symbol
// reference from src, applying heuristics in this order:
// mentioned-ident boost, structured-name boost, private-name downweight,
// common-name downweight, and chat-file source boost.
//
// globalDefCount is the number of files defining symbol.
// totalFiles is the total number of files in the snapshot.
//
// SymbolWeight is pure and never returns a value <= 0.
func SymbolWeight(symbol, src string, globalDefCount, totalFiles int, opts WeightOptions) float64 {
	weight := 1.0
	isPrivate := isPrivateName(symbol)

	if contains(opts.MentionedIdents, symbol) {
		weight *= MentionedIdentScale
	}

	if !isPrivate {
		if factor := structuredNameFactor(symbol); factor > 1.0 {
			weight *= factor
		}
	}

	if isPrivate {
		weight *= PrivateNameScale
	}

	if factor := commonNameFactor(globalDefCount, totalFiles); factor < 1.0 {
		weight *= factor
	}

	if contains(opts.ChatFiles, src) {
		weight *= ChatFileRefScale
	}

	if contains(opts.ChangedFiles, src) {
		weight *= ChangedFileRefScale
	}

	if weight <= 0 {
		return minPositiveWeight
	}

	return weight
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}

func structuredNameFactor(symbol string) float64 {
	runes := []rune(symbol)
	if len(runes) == 0 {
		return 1.0
	}

	structureScore := 0
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		if r == '_' || r == '-' {
			structureScore++
			continue
		}

		if i == 0 {
			continue
		}

		prev := runes[i-1]
		if unicode.IsLower(prev) && (unicode.IsUpper(r) || unicode.IsDigit(r)) {
			structureScore++
		}
	}

	if structureScore == 0 {
		return 1.0
	}

	maxScore := len(runes)
	if maxScore <= 0 {
		return 1.0
	}

	progress := float64(structureScore) / float64(maxScore)
	if progress > 1.0 {
		progress = 1.0
	}

	boost := 1.0 + progress*(StructuredNameMax-1.0)
	if boost > StructuredNameMax {
		return StructuredNameMax
	}

	return boost
}

func isPrivateName(symbol string) bool {
	runes := []rune(symbol)
	return len(runes) > 0 && runes[0] == '_'
}

func commonNameFactor(globalDefCount, totalFiles int) float64 {
	if totalFiles <= 0 || globalDefCount <= 0 {
		return 1.0
	}

	freq := float64(globalDefCount) / float64(totalFiles)
	if freq < CommonNameThreshold {
		return 1.0
	}

	return CommonNameFloor
}
