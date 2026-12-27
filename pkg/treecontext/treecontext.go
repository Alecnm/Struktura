package treecontext

import (
	"errors"
	"strings"

	sitter "github.com/alexaandru/go-tree-sitter-bare"
)

const (
	defaultLOIPad     = 1
	defaultHeaderMax  = 10
	defaultMaxLineLen = 100
)

// Config controls TreeContext rendering parameters.
type Config struct {
	// LOIPad is the number of lines included before/after each LOI.
	// Zero defaults to 1.
	LOIPad int

	// HeaderMax is the max number of header lines per boundary node.
	// Zero defaults to 10.
	HeaderMax int

	// MaxLineLen is the max output line length in runes.
	// Zero defaults to 100.
	MaxLineLen int
}

// TreeContext renders a structural skeleton of one file around LOIs.
type TreeContext struct {
	cfg       Config
	src       []byte
	root      sitter.Node
	lines     []string
	numLines  int
	packageLn int
	lois      []int
	scopeOf   []uint32 // 1-based node index per line; 0 means none
	nodeStart []int    // indexed by node index
	headerEnd []int    // indexed by node index
	extraUp   []uint32 // 1-based parent node index per node; 0 means none
	typeLine  map[string]int
	methodOn  map[int]string
}

// NewTreeContext constructs a TreeContext from pre-parsed AST data.
func NewTreeContext(src []byte, root sitter.Node, cfg Config) (*TreeContext, error) {
	if root.IsNull() {
		return nil, errors.New("treecontext: nil root")
	}

	cfg = withDefaults(cfg)
	lines := splitLines(src)
	numLines := len(lines)

	tc := &TreeContext{
		cfg:      cfg,
		src:      src,
		root:     root,
		lines:    lines,
		numLines: numLines,
		scopeOf:  make([]uint32, numLines+1),
		typeLine: make(map[string]int),
		methodOn: make(map[int]string),
	}

	tc.prewalk()
	tc.root = sitter.Node{}
	tc.src = nil
	return tc, nil
}

// SetSource replaces the retained source lines from src. Use it to restore
// lines after ReleaseLines before calling Format or FormatWithLOIs.
func (tc *TreeContext) SetSource(src []byte) {
	if tc == nil {
		return
	}
	tc.lines = splitLines(src)
}

// ReleaseLines drops retained source line text to reduce memory while keeping
// prewalked structure usable after SetSource restores the same source.
func (tc *TreeContext) ReleaseLines() {
	if tc == nil {
		return
	}
	tc.lines = nil
}

// HasLines reports whether source line text is retained for formatting.
func (tc *TreeContext) HasLines() bool {
	return tc != nil && tc.lines != nil
}

// AddLinesOfInterest registers 1-indexed source line numbers.
func (tc *TreeContext) AddLinesOfInterest(lois []int) {
	for _, line := range lois {
		if line < 1 || line > tc.numLines {
			continue
		}
		tc.lois = append(tc.lois, line)
	}
}

// FormatWithLOIs returns structural output for lois without mutating tc.
// The prewalk state is read-only, so a cached TreeContext can serve multiple
// line-of-interest sets and concurrent callers.
func (tc *TreeContext) FormatWithLOIs(lois []int) string {
	if tc == nil {
		return ""
	}
	view := *tc
	view.lois = make([]int, 0, len(lois))
	view.AddLinesOfInterest(lois)
	return view.Format()
}

// Format returns the structural output for registered LOIs.
func (tc *TreeContext) Format() string {
	if len(tc.lois) == 0 || len(tc.lines) < tc.numLines {
		return ""
	}

	show := make([]bool, tc.numLines+1)
	worklist := make([]int, 0, len(tc.lois)*(2*tc.cfg.LOIPad+1))

	for _, loi := range tc.lois {
		start := max(1, loi-tc.cfg.LOIPad)
		end := min(tc.numLines, loi+tc.cfg.LOIPad)
		for line := start; line <= end; line++ {
			if show[line] {
				continue
			}
			show[line] = true
			worklist = append(worklist, line)
		}
	}

	anyVisible := false
	for i := 1; i <= tc.numLines; i++ {
		if show[i] {
			anyVisible = true
			break
		}
	}
	if !anyVisible {
		return ""
	}

	expanded := make(map[uint32]bool)
	for len(worklist) > 0 {
		line := worklist[len(worklist)-1]
		worklist = worklist[:len(worklist)-1]

		nodeID := tc.scopeOf[line]
		if nodeID == 0 || expanded[nodeID] {
			continue
		}
		expanded[nodeID] = true

		nodeIdx := int(nodeID - 1)
		if nodeIdx < 0 || nodeIdx >= len(tc.nodeStart) {
			continue
		}
		startLine := tc.nodeStart[nodeIdx]
		endLine := tc.headerEnd[nodeIdx]
		if endLine < startLine {
			continue
		}

		for l := startLine; l <= endLine; l++ {
			if l < 1 || l > tc.numLines || show[l] {
				continue
			}
			show[l] = true
			worklist = append(worklist, l)
		}

		if parentID := tc.extraUp[nodeIdx]; parentID != 0 && !expanded[parentID] {
			expanded[parentID] = true
			parentIdx := int(parentID - 1)
			if parentIdx >= 0 && parentIdx < len(tc.nodeStart) {
				parentStart := tc.nodeStart[parentIdx]
				parentEnd := tc.headerEnd[parentIdx]
				for l := parentStart; l <= parentEnd; l++ {
					if l < 1 || l > tc.numLines || show[l] {
						continue
					}
					show[l] = true
					worklist = append(worklist, l)
				}
			}
		}
	}
	if len(expanded) > 0 && tc.packageLn >= 1 && tc.packageLn <= tc.numLines {
		show[tc.packageLn] = true
	}
	for _, loi := range tc.lois {
		receiverType, ok := tc.methodOn[loi]
		if !ok {
			continue
		}
		if line, ok := tc.typeLine[receiverType]; ok && line >= 1 && line <= tc.numLines {
			show[line] = true
		}
	}

	for line := 1; line <= tc.numLines-2; line++ {
		if show[line] && show[line+2] && !show[line+1] {
			show[line+1] = true
		}
	}
	for line := 1; line <= tc.numLines-1; line++ {
		if show[line] && !isBlank(tc.lines[line-1]) && isBlank(tc.lines[line]) {
			show[line+1] = true
		}
	}

	var b strings.Builder
	firstShown := 0
	for i := 1; i <= tc.numLines; i++ {
		if show[i] {
			firstShown = i
			break
		}
	}
	if firstShown > 1 {
		b.WriteString("⋮...\n")
	}

	emittedAny := false
	elisionNeeded := false
	for line := 1; line <= tc.numLines; line++ {
		if !show[line] {
			if emittedAny {
				elisionNeeded = true
			}
			continue
		}

		if elisionNeeded {
			b.WriteString("⋮...\n")
			elisionNeeded = false
		}

		b.WriteString("│ ")
		b.WriteString(clampRunes(tc.lines[line-1], tc.cfg.MaxLineLen))
		b.WriteByte('\n')
		emittedAny = true
	}

	return b.String()
}

func (tc *TreeContext) prewalk() {
	type nodeRange struct {
		id    uint32
		start int
		end   int
		depth int
	}

	ranges := make([]nodeRange, 0, 64)
	startToID := make([]uint32, tc.numLines+1)

	var walk func(node sitter.Node, depth int, named bool)
	walk = func(node sitter.Node, depth int, named bool) {
		if node.IsNull() {
			return
		}

		startPoint := node.StartPoint()
		endPoint := node.EndPoint()
		startLine := int(startPoint.Row) + 1
		endLine := int(endPoint.Row) + 1
		if endPoint.Column == 0 && endLine > startLine {
			endLine--
		}
		if endLine < startLine {
			endLine = startLine
		}

		nodeType := node.Type()
		if nodeType == "package_clause" {
			tc.packageLn = startLine
		}

		record := named && startLine < endLine && nodeType != "source_file"
		var nodeID uint32
		if record {
			tc.nodeStart = append(tc.nodeStart, startLine)
			tc.headerEnd = append(tc.headerEnd, 0)
			nodeID = uint32(len(tc.nodeStart))
			startToID[startLine] = nodeID
			ranges = append(ranges, nodeRange{id: nodeID, start: startLine, end: endLine, depth: depth})
		}

		childCount := int(node.NamedChildCount())
		firstNamedChildStart := 0
		for i := 0; i < childCount; i++ {
			child := node.NamedChild(uint32(i))
			if child.IsNull() {
				continue
			}
			childStart := int(child.StartPoint().Row) + 1
			if childStart > startLine && (firstNamedChildStart == 0 || childStart < firstNamedChildStart) {
				firstNamedChildStart = childStart
			}
			walk(child, depth+1, true)
		}

		if record {
			tc.headerEnd[int(nodeID-1)] = computeHeaderEnd(startLine, endLine, firstNamedChildStart, tc.cfg.HeaderMax)
		}
	}

	root := tc.root
	walk(root, 0, root.IsNamed())

	tc.extraUp = make([]uint32, len(tc.nodeStart))

	for line := 1; line <= tc.numLines; line++ {
		bestDepth := -1
		bestID := uint32(0)
		for _, r := range ranges {
			if line < r.start || line > r.end {
				continue
			}
			if r.depth >= bestDepth {
				bestDepth = r.depth
				bestID = r.id
			}
		}
		tc.scopeOf[line] = bestID
	}

	tc.linkGoMethodAncestors(startToID)
}

func (tc *TreeContext) linkGoMethodAncestors(startToID []uint32) {
	typeByName := make(map[string]uint32)
	for line := 1; line <= tc.numLines; line++ {
		nodeID := startToID[line]
		if nodeID == 0 {
			continue
		}
		typeName := extractTypeName(tc.lines[line-1])
		if typeName == "" {
			continue
		}
		typeByName[typeName] = nodeID
		tc.typeLine[typeName] = line
	}

	for line := 1; line <= tc.numLines; line++ {
		receiverType := extractReceiverType(tc.lines[line-1])
		if receiverType == "" {
			continue
		}
		typeNodeID, ok := typeByName[receiverType]
		if !ok {
			continue
		}
		methodNodeID := tc.scopeOf[line]
		if methodNodeID == 0 || methodNodeID == typeNodeID {
			continue
		}
		tc.methodOn[line] = receiverType
		if idx := int(methodNodeID - 1); idx >= 0 && idx < len(tc.extraUp) {
			tc.extraUp[idx] = typeNodeID
		}
	}
}

func extractTypeName(line string) string {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "type ") {
		return ""
	}
	parts := strings.Fields(trimmed)
	if len(parts) < 2 {
		return ""
	}
	return parts[1]
}

func extractReceiverType(line string) string {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "func (") {
		return ""
	}
	open := strings.Index(trimmed, "(")
	close := strings.Index(trimmed, ")")
	if open < 0 || close < 0 || close <= open+1 {
		return ""
	}
	receiver := strings.TrimSpace(trimmed[open+1 : close])
	parts := strings.Fields(receiver)
	if len(parts) == 0 {
		return ""
	}
	typ := strings.TrimPrefix(parts[len(parts)-1], "*")
	if typ == "" {
		return ""
	}
	return typ
}

func computeHeaderEnd(startLine, endLine, firstNamedChildStart, headerMax int) int {
	maxEnd := min(endLine, startLine+headerMax-1)
	if maxEnd <= startLine {
		return maxEnd
	}

	if firstNamedChildStart > 0 {
		maxEnd = min(maxEnd, firstNamedChildStart-1)
		if maxEnd < startLine {
			maxEnd = startLine
		}
	}

	return maxEnd
}

func splitLines(src []byte) []string {
	text := strings.ReplaceAll(string(src), "\r\n", "\n")
	text = strings.TrimSuffix(text, "\n")
	if text == "" {
		return []string{}
	}
	return strings.Split(text, "\n")
}

func withDefaults(cfg Config) Config {
	if cfg.LOIPad <= 0 {
		cfg.LOIPad = defaultLOIPad
	}
	if cfg.HeaderMax <= 0 {
		cfg.HeaderMax = defaultHeaderMax
	}
	if cfg.MaxLineLen <= 0 {
		cfg.MaxLineLen = defaultMaxLineLen
	}
	return cfg
}

func clampRunes(s string, maxRunes int) string {
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes])
}

func isBlank(s string) bool {
	return strings.TrimSpace(s) == ""
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
