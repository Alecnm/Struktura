package parser

import (
	"bytes"
	"path/filepath"
	"strings"

	"github.com/alecnm/struktura/pkg/languages"
	"github.com/alecnm/struktura/pkg/model"
)

type vueRange struct {
	start int
	end   int
}

// PrepareSource returns the source passed to the tree-sitter parser for lang.
// Vue single-file components are reduced to their <script> contents while
// preserving original byte offsets and line numbers outside the scripts.
func PrepareSource(lang languages.Language, content []byte) []byte {
	if lang != languages.LanguageVue {
		return content
	}
	source, _, _ := analyzeVue(content)
	return source
}

func prepareVue(path string, content []byte) ([]byte, []model.Tag) {
	source, scripts, templates := analyzeVue(content)
	return source, vueExtraTags(path, content, scripts, templates)
}

func analyzeVue(content []byte) (source []byte, scripts, templates []vueRange) {
	source = make([]byte, len(content))
	for i, b := range content {
		switch b {
		case '\n', '\r':
			source[i] = b
		default:
			source[i] = ' '
		}
	}

	lower := bytes.ToLower(content)
	for i := 0; i < len(content); {
		if content[i] != '<' {
			i++
			continue
		}

		switch {
		case vueTagAt(lower, i, "script"):
			openEnd, ok := vueOpenTagEnd(content, i+len("<script"))
			if !ok {
				return source, scripts, templates
			}
			closeStart, ok := vueClosingTagStart(lower, openEnd+1, "script")
			if !ok {
				i = openEnd + 1
				continue
			}
			copy(source[openEnd+1:closeStart], content[openEnd+1:closeStart])
			scripts = append(scripts, vueRange{start: openEnd + 1, end: closeStart})
			i = vueRangeEnd(content, closeStart+len("</script"))
		case vueTagAt(lower, i, "style"):
			openEnd, ok := vueOpenTagEnd(content, i+len("<style"))
			if !ok {
				return source, scripts, templates
			}
			closeStart, ok := vueClosingTagStart(lower, openEnd+1, "style")
			if !ok {
				i = openEnd + 1
				continue
			}
			i = vueRangeEnd(content, closeStart+len("</style"))
		case vueTagAt(lower, i, "template"):
			openEnd, ok := vueOpenTagEnd(content, i+len("<template"))
			if !ok {
				return source, scripts, templates
			}
			closeStart, ok := vueTemplateCloseStart(lower, openEnd+1)
			if !ok {
				i = openEnd + 1
				continue
			}
			templates = append(templates, vueRange{start: openEnd + 1, end: closeStart})
			i = vueRangeEnd(content, closeStart+len("</template"))
		default:
			i++
		}
	}
	return source, scripts, templates
}

func vueTagAt(lower []byte, offset int, name string) bool {
	if offset < 0 || offset+1+len(name) > len(lower) || lower[offset] != '<' {
		return false
	}
	if string(lower[offset+1:offset+1+len(name)]) != name {
		return false
	}
	next := offset + 1 + len(name)
	if next >= len(lower) {
		return true
	}
	switch lower[next] {
	case ' ', '\t', '\r', '\n', '>', '/':
		return true
	default:
		return false
	}
}

func vueOpenTagEnd(content []byte, from int) (int, bool) {
	rel := bytes.IndexByte(content[from:], '>')
	if rel < 0 {
		return 0, false
	}
	return from + rel, true
}

func vueRangeEnd(content []byte, from int) int {
	if from >= len(content) {
		return len(content)
	}
	if rel := bytes.IndexByte(content[from:], '>'); rel >= 0 {
		return from + rel + 1
	}
	return len(content)
}

func vueClosingTagStart(lower []byte, from int, name string) (int, bool) {
	needle := []byte("</" + name)
	for from < len(lower) {
		rel := bytes.Index(lower[from:], needle)
		if rel < 0 {
			return 0, false
		}
		start := from + rel
		next := start + len(needle)
		if next >= len(lower) || lower[next] == ' ' || lower[next] == '\t' || lower[next] == '\r' || lower[next] == '\n' || lower[next] == '>' {
			return start, true
		}
		from = start + len(needle)
	}
	return 0, false
}

func vueTemplateCloseStart(lower []byte, from int) (int, bool) {
	depth := 1
	for i := from; i < len(lower); {
		if lower[i] != '<' {
			i++
			continue
		}
		if closeStart, ok := vueClosingTagStart(lower, i, "template"); ok && closeStart == i {
			depth--
			if depth == 0 {
				return i, true
			}
			next := i + len("</template")
			i = vueRangeEnd(lower, next)
			continue
		}
		if vueTagAt(lower, i, "template") {
			openEnd, ok := vueOpenTagEnd(lower, i+len("<template"))
			if !ok {
				return 0, false
			}
			if openEnd == i+len("<template") || lower[openEnd-1] != '/' {
				depth++
			}
			i = openEnd + 1
			continue
		}
		i++
	}
	return 0, false
}

func vueExtraTags(path string, content []byte, scripts, templates []vueRange) []model.Tag {
	tags := make([]model.Tag, 0, 16)

	component := vueComponentName(path)
	if component != "" {
		startLine, startCol, endLine := 1, 1, 1
		if len(scripts) > 0 {
			block := scripts[0]
			start := block.start
			for start < block.end {
				c := content[start]
				if c != '\n' && c != '\r' && c != ' ' && c != '\t' {
					break
				}
				start++
			}
			if start >= block.end {
				start = block.start
			}
			startLine, startCol = vueLineColumn(content, start)
			end := block.end
			for end > block.start && (content[end-1] == '\n' || content[end-1] == '\r') {
				end--
			}
			if end > block.start {
				endLine, _ = vueLineColumn(content, end-1)
			} else {
				endLine = startLine
			}
			if endLine < startLine {
				endLine = startLine
			}
		}
		tags = append(tags, model.Tag{
			Kind:    model.KindDef,
			Symbol:  component,
			Line:    startLine,
			Column:  startCol,
			EndLine: endLine,
		})
	}

	for _, block := range templates {
		for i := block.start; i < block.end; {
			if content[i] != '<' {
				i++
				continue
			}
			if i+3 < block.end && bytes.HasPrefix(content[i:block.end], []byte("<!--")) {
				closeRel := bytes.Index(content[i+4:block.end], []byte("-->"))
				if closeRel < 0 {
					break
				}
				i = i + 4 + closeRel + 3
				continue
			}
			j := i + 1
			if j < block.end && content[j] == '/' {
				for j < block.end && content[j] != '>' {
					j++
				}
				if j < block.end {
					j++
				}
				i = j
				continue
			}
			if j < block.end && content[j] >= 'A' && content[j] <= 'Z' {
				start := j
				for j < block.end && isVueTagNameChar(content[j]) {
					j++
				}
				symbol := string(content[start:j])
				if symbol != "" {
					line, column := vueLineColumn(content, start)
					tags = append(tags, model.Tag{
						Kind:    model.KindRef,
						Symbol:  symbol,
						Line:    line,
						Column:  column,
						EndLine: line,
					})
				}
				i = j
				continue
			}
			i++
		}
	}
	tags = append(tags, vueScriptMacroTags(content, scripts)...)
	tags = append(tags, vueTemplateTags(content, templates)...)
	return tags
}

func vueComponentName(path string) string {
	base := filepath.Base(filepath.ToSlash(path))
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	if strings.EqualFold(stem, "index") {
		parent := filepath.Base(filepath.Dir(filepath.ToSlash(path)))
		if parent != "." && parent != "/" && parent != "" {
			return parent
		}
	}
	return stem
}

func isVueTagNameChar(b byte) bool {
	return b == '-' || b == '_' || b == '.' || (b >= 'A' && b <= 'Z') || (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9')
}

func vueLineColumn(content []byte, offset int) (int, int) {
	if offset < 0 {
		return 1, 1
	}
	if offset > len(content) {
		offset = len(content)
	}
	line := 1 + bytes.Count(content[:offset], []byte{'\n'})
	lastNewline := bytes.LastIndexByte(content[:offset], '\n')
	column := offset - lastNewline
	if lastNewline < 0 {
		column = offset + 1
	}
	return line, column
}

func vueScriptMacroTags(content []byte, scripts []vueRange) []model.Tag {
	tags := make([]model.Tag, 0)
	macroNames := []struct {
		name string
		prop bool
	}{{"defineProps", true}, {"defineEmits", false}}
	for _, block := range scripts {
		masked := maskJSScript(content[block.start:block.end])
		for _, macro := range macroNames {
			searchFrom := 0
			for searchFrom < len(masked) {
				rel := indexIdentifier(masked[searchFrom:], macro.name)
				if rel < 0 {
					break
				}
				idx := searchFrom + rel
				searchFrom = idx + len(macro.name)
				pos := block.start + searchFrom
				for pos < block.end {
					mc := masked[pos-block.start]
					if mc == ' ' || mc == '\t' || mc == '\n' || mc == '\r' {
						pos++
						continue
					}
					break
				}
				if pos >= block.end {
					continue
				}
				generic := false
				var argStart, argEnd int
				if masked[pos-block.start] == '<' {
					closeIdx := matchAngle(masked, pos-block.start)
					if closeIdx < 0 {
						continue
					}
					generic = true
					argStart = pos + 1
					argEnd = block.start + closeIdx
				} else if masked[pos-block.start] == '(' {
					closeIdx := matchParen(masked, pos-block.start)
					if closeIdx < 0 {
						continue
					}
					argStart = pos + 1
					argEnd = block.start + closeIdx
				} else {
					continue
				}
				var names []vueNameOffset
				if macro.prop {
					if generic {
						names = vueTypeLiteralPropNames(content, argStart, argEnd, scripts)
					} else {
						names = vueRuntimeCallProps(content, argStart, argEnd, scripts)
					}
				} else {
					names = vueEmitNames(content, argStart, argEnd, generic)
				}
				for _, item := range names {
					if item.name == "" {
						continue
					}
					line, column := vueLineColumn(content, item.offset)
					tags = append(tags, model.Tag{
						Kind:    model.KindDef,
						Symbol:  item.name,
						Line:    line,
						Column:  column,
						EndLine: line,
					})
				}
			}
		}
	}
	return tags
}

type vueNameOffset struct {
	name   string
	offset int
}

func indexIdentifier(src []byte, ident string) int {
	for from := 0; from < len(src); {
		rel := bytes.Index(src[from:], []byte(ident))
		if rel < 0 {
			return -1
		}
		idx := from + rel
		beforeOK := idx == 0 || !isVueIdentByte(src[idx-1])
		end := idx + len(ident)
		afterOK := end >= len(src) || !isVueIdentByte(src[end])
		if beforeOK && afterOK {
			return idx
		}
		from = idx + 1
	}
	return -1
}

func isVueIdentByte(b byte) bool {
	return b == '_' || b == '$' || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func maskJSScript(src []byte) []byte {
	out := make([]byte, len(src))
	copy(out, src)
	const (
		stateCode = iota
		stateLineComment
		stateBlockComment
		stateSingle
		stateDouble
		stateTemplate
	)
	state := stateCode
	for i := 0; i < len(src); i++ {
		c := src[i]
		switch state {
		case stateCode:
			if c == '/' && i+1 < len(src) && src[i+1] == '/' {
				state = stateLineComment
				out[i], out[i+1] = ' ', ' '
				i++
			} else if c == '/' && i+1 < len(src) && src[i+1] == '*' {
				state = stateBlockComment
				out[i], out[i+1] = ' ', ' '
				i++
			} else if c == '\'' {
				state = stateSingle
				out[i] = ' '
			} else if c == '"' {
				state = stateDouble
				out[i] = ' '
			} else if c == '`' {
				state = stateTemplate
				out[i] = ' '
			}
		case stateLineComment:
			if c == '\n' || c == '\r' {
				state = stateCode
			} else {
				out[i] = ' '
			}
		case stateBlockComment:
			if c == '*' && i+1 < len(src) && src[i+1] == '/' {
				out[i], out[i+1] = ' ', ' '
				i++
				state = stateCode
			} else if c != '\n' && c != '\r' {
				out[i] = ' '
			}
		case stateSingle, stateDouble, stateTemplate:
			if c == '\\' && i+1 < len(src) {
				if src[i] != '\n' && src[i] != '\r' {
					out[i] = ' '
				}
				i++
				if src[i] != '\n' && src[i] != '\r' {
					out[i] = ' '
				}
				continue
			}
			close := byte('\'')
			if state == stateDouble {
				close = '"'
			} else if state == stateTemplate {
				close = '`'
			}
			if c == close {
				state = stateCode
			}
			if c != '\n' && c != '\r' {
				out[i] = ' '
			}
		}
	}
	return out
}

func matchAngle(masked []byte, open int) int {
	if open < 0 || open >= len(masked) || masked[open] != '<' {
		return -1
	}
	depth := 0
	for i := open; i < len(masked); i++ {
		switch masked[i] {
		case '<':
			depth++
		case '>':
			if i > open && masked[i-1] == '=' {
				continue
			}
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func matchParen(masked []byte, open int) int {
	if open < 0 || open >= len(masked) || masked[open] != '(' {
		return -1
	}
	depth := 0
	for i := open; i < len(masked); i++ {
		switch masked[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func vueTypeLiteralPropNames(content []byte, start, end int, scripts []vueRange) []vueNameOffset {
	if start >= end {
		return nil
	}
	trimmedStart := start
	for trimmedStart < end && (content[trimmedStart] == ' ' || content[trimmedStart] == '\t' || content[trimmedStart] == '\n' || content[trimmedStart] == '\r') {
		trimmedStart++
	}
	if trimmedStart >= end {
		return nil
	}
	if content[trimmedStart] == '{' {
		close := vueMatchingBrace(content, trimmedStart, end)
		if close < 0 {
			close = end
		}
		return vueMemberNames(content, trimmedStart+1, close)
	}
	// Type reference: look for interface/type body in scripts.
	nameStart := trimmedStart
	nameEnd := nameStart
	for nameEnd < end && isVueIdentByte(content[nameEnd]) {
		nameEnd++
	}
	typeName := string(content[nameStart:nameEnd])
	if typeName == "" {
		return nil
	}
	for _, block := range scripts {
		masked := maskJSScript(content[block.start:block.end])
		for _, pattern := range []string{"interface " + typeName, "type " + typeName + " =", "type " + typeName + "="} {
			rel := bytes.Index(masked, []byte(pattern))
			if rel < 0 {
				continue
			}
			pos := block.start + rel + len(pattern)
			for pos < block.end && content[pos] != '{' && content[pos] != ';' && content[pos] != '\n' {
				pos++
			}
			if pos >= block.end || content[pos] != '{' {
				continue
			}
			close := vueMatchingBrace(content, pos, block.end)
			if close < 0 {
				continue
			}
			return vueMemberNames(content, pos+1, close)
		}
	}
	return nil
}

func vueRuntimeCallProps(content []byte, start, end int, scripts []vueRange) []vueNameOffset {
	for start < end && (content[start] == ' ' || content[start] == '\t' || content[start] == '\n' || content[start] == '\r') {
		start++
	}
	if start >= end {
		return nil
	}
	switch content[start] {
	case '{':
		close := vueMatchingBrace(content, start, end)
		if close < 0 {
			close = end
		}
		return vueMemberNames(content, start+1, close)
	case '[':
		return vueStringLiterals(content, start+1, end)
	default:
		return nil
	}
}

func vueEmitNames(content []byte, start, end int, generic bool) []vueNameOffset {
	for start < end && (content[start] == ' ' || content[start] == '\t' || content[start] == '\n' || content[start] == '\r') {
		start++
	}
	if start >= end {
		return nil
	}
	if content[start] == '[' {
		return vueStringLiterals(content, start+1, end)
	}
	if generic {
		// Typed emits encode event names as string literals in call signatures.
		if names := vueStringLiterals(content, start, end); len(names) > 0 {
			return names
		}
		if content[start] == '{' {
			close := vueMatchingBrace(content, start, end)
			if close < 0 {
				close = end
			}
			return vueMemberNames(content, start+1, close)
		}
		return nil
	}
	if content[start] == '{' {
		close := vueMatchingBrace(content, start, end)
		if close < 0 {
			close = end
		}
		// Runtime object emits: top-level keys are event names.
		return vueMemberNames(content, start+1, close)
	}
	return nil
}

func vueMatchingBrace(content []byte, open, limit int) int {
	if open < 0 || open >= len(content) || content[open] != '{' {
		return -1
	}
	if limit > len(content) {
		limit = len(content)
	}
	depth := 0
	for i := open; i < limit; i++ {
		c := content[i]
		if c == '\'' || c == '"' || c == '`' {
			quote := c
			i++
			for i < limit {
				if content[i] == '\\' {
					i++
				} else if content[i] == quote {
					break
				}
				i++
			}
			continue
		}
		if c == '/' && i+1 < limit && content[i+1] == '/' {
			for i < limit && content[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < limit && content[i+1] == '*' {
			i += 2
			for i+1 < limit && !(content[i] == '*' && content[i+1] == '/') {
				i++
			}
			i++
			continue
		}
		switch c {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func vueMemberNames(content []byte, start, end int) []vueNameOffset {
	names := make([]vueNameOffset, 0)
	if start < 0 {
		start = 0
	}
	if end > len(content) {
		end = len(content)
	}
	depthBrace, depthParen, depthBracket, depthAngle := 0, 0, 0, 0
	expectKey := true
	afterColon := false
	valueSeen := false
	atTop := func() bool {
		return depthBrace == 0 && depthParen == 0 && depthBracket == 0 && depthAngle == 0
	}
	finishValue := func() {
		if atTop() && !expectKey && afterColon {
			valueSeen = true
			afterColon = false
		}
	}
	for i := start; i < end; {
		c := content[i]
		if c == ' ' || c == '\t' || c == '\r' {
			i++
			continue
		}
		if c == '\n' {
			if atTop() && !expectKey && (!afterColon || valueSeen) {
				expectKey = true
				afterColon = false
				valueSeen = false
			}
			i++
			continue
		}
		if c == '/' && i+1 < end && content[i+1] == '/' {
			for i < end && content[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < end && content[i+1] == '*' {
			i += 2
			for i+1 < end && !(content[i] == '*' && content[i+1] == '/') {
				i++
			}
			i += 2
			continue
		}
		if c == '.' && i+2 < end && content[i+1] == '.' && content[i+2] == '.' {
			// Spread properties do not define a member name.
			i += 3
			if atTop() {
				expectKey = false
				afterColon = false
				valueSeen = true
			}
			continue
		}
		if c == '\'' || c == '"' || c == '`' {
			quote := c
			litStart := i + 1
			j := litStart
			for j < end {
				if content[j] == '\\' {
					j += 2
					continue
				}
				if content[j] == quote {
					break
				}
				j++
			}
			literal := strings.TrimSpace(string(content[litStart:min(j, end)]))
			if atTop() && expectKey && literal != "" {
				names = append(names, vueNameOffset{name: literal, offset: i})
				expectKey = false
				afterColon = false
			} else if atTop() && !expectKey {
				finishValue()
			}
			i = j
			if i < end {
				i++
			}
			continue
		}
		if expectKey && atTop() && isVueIdentStart(c) {
			startIdx := i
			for i < end && isVueIdentByte(content[i]) {
				i++
			}
			name := string(content[startIdx:i])
			if name == "readonly" {
				continue
			}
			if name != "" && name != "extends" && name != "keyof" {
				names = append(names, vueNameOffset{name: name, offset: startIdx})
			}
			expectKey = false
			afterColon = false
			continue
		}
		if atTop() {
			switch c {
			case ':':
				if !expectKey {
					afterColon = true
					valueSeen = false
				}
			case '?':
				// Optional member marker; keep the current key/value state.
			case ',', ';':
				expectKey = true
				afterColon = false
				valueSeen = false
			case '[', '(', '{':
				if expectKey {
					expectKey = false
					afterColon = false
					valueSeen = true
				} else {
					finishValue()
				}
			case '<':
				if !expectKey {
					finishValue()
					depthAngle++
				}
			default:
				finishValue()
			}
		}
		switch c {
		case '{':
			depthBrace++
		case '}':
			if depthBrace > 0 {
				depthBrace--
			}
		case '(':
			depthParen++
		case ')':
			if depthParen > 0 {
				depthParen--
			}
		case '[':
			depthBracket++
		case ']':
			if depthBracket > 0 {
				depthBracket--
			}
		case '>':
			if depthAngle > 0 {
				depthAngle--
			}
		}
		i++
	}
	return names
}

func vueStringLiterals(content []byte, start, end int) []vueNameOffset {
	names := make([]vueNameOffset, 0)
	if start < 0 {
		start = 0
	}
	if end > len(content) {
		end = len(content)
	}
	for i := start; i < end; {
		c := content[i]
		if c == '/' && i+1 < end && content[i+1] == '/' {
			for i < end && content[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < end && content[i+1] == '*' {
			i += 2
			for i+1 < end && !(content[i] == '*' && content[i+1] == '/') {
				i++
			}
			i += 2
			continue
		}
		if c == '\'' || c == '"' || c == '`' {
			quote := c
			litStart := i + 1
			j := litStart
			for j < end {
				if content[j] == '\\' {
					j += 2
					continue
				}
				if content[j] == quote {
					break
				}
				j++
			}
			if value := strings.TrimSpace(string(content[litStart:min(j, end)])); value != "" {
				names = append(names, vueNameOffset{name: value, offset: i})
			}
			i = j
			if i < end {
				i++
			}
			continue
		}
		i++
	}
	return names
}

func isVueIdentStart(b byte) bool {
	return b == '_' || b == '$' || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func vueTemplateTags(content []byte, templates []vueRange) []model.Tag {
	tags := make([]model.Tag, 0)
	type refKey struct {
		name   string
		offset int
	}
	seen := make(map[refKey]struct{})
	addRef := func(start, end int) {
		for _, ident := range vueExpressionIdentifiers(content, start, end) {
			key := refKey{name: ident.name, offset: ident.offset}
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			line, column := vueLineColumn(content, ident.offset)
			tags = append(tags, model.Tag{Kind: model.KindRef, Symbol: ident.name, Line: line, Column: column, EndLine: line})
		}
	}
	for _, block := range templates {
		for i := block.start; i < block.end; {
			if i+1 < block.end && content[i] == '{' && content[i+1] == '{' {
				exprStart := i + 2
				closeRel := bytes.Index(content[exprStart:block.end], []byte("}}"))
				if closeRel < 0 {
					break
				}
				exprEnd := exprStart + closeRel
				addRef(exprStart, exprEnd)
				i = exprEnd + 2
				continue
			}
			if content[i] != '<' {
				i++
				continue
			}
			if i+3 < block.end && bytes.HasPrefix(content[i:], []byte("<!--")) {
				closeRel := bytes.Index(content[i+4:block.end], []byte("-->"))
				if closeRel < 0 {
					break
				}
				i = i + 4 + closeRel + 3
				continue
			}
			if i+1 < block.end && content[i+1] == '/' {
				closeRel := bytes.IndexByte(content[i+1:block.end], '>')
				if closeRel < 0 {
					break
				}
				i = i + 1 + closeRel + 1
				continue
			}
			j := i + 1
			for j < block.end && (content[j] == ' ' || content[j] == '\t' || content[j] == '\n' || content[j] == '\r') {
				j++
			}
			if j >= block.end || !isVueTagNameChar(content[j]) {
				i++
				continue
			}
			for j < block.end && isVueTagNameChar(content[j]) {
				j++
			}
			// Attributes
			for j < block.end {
				for j < block.end && (content[j] == ' ' || content[j] == '\t' || content[j] == '\n' || content[j] == '\r') {
					j++
				}
				if j >= block.end {
					break
				}
				if content[j] == '>' {
					j++
					break
				}
				if content[j] == '/' {
					j++
					continue
				}
				attrStart := j
				for j < block.end && isVueAttrNameChar(content[j]) {
					j++
				}
				attrName := string(content[attrStart:j])
				for j < block.end && (content[j] == ' ' || content[j] == '\t' || content[j] == '\n' || content[j] == '\r') {
					j++
				}
				if j < block.end && content[j] == '=' {
					j++
					for j < block.end && (content[j] == ' ' || content[j] == '\t' || content[j] == '\n' || content[j] == '\r') {
						j++
					}
					if j >= block.end {
						break
					}
					valStart, valEnd := j, j
					if content[j] == '"' || content[j] == '\'' {
						quote := content[j]
						j++
						valStart = j
						for j < block.end && content[j] != quote {
							j++
						}
						valEnd = j
						if j < block.end {
							j++
						}
					} else {
						for j < block.end && content[j] != ' ' && content[j] != '\t' && content[j] != '\n' && content[j] != '\r' && content[j] != '>' {
							j++
						}
						valEnd = j
					}
					processVueTemplateAttr(content, attrName, valStart, valEnd, addRef)
				}
			}
			i = j
		}
	}
	return tags
}

func isVueAttrNameChar(b byte) bool {
	return b == '-' || b == '_' || b == ':' || b == '@' || b == '#' || b == '.' || b == '[' || b == ']' || b == '(' || b == ')' || (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

func vueVForExpressionStart(content []byte, start, end int) int {
	depthParen, depthBracket, depthBrace := 0, 0, 0
	isSpace := func(b byte) bool {
		return b == ' ' || b == '\t' || b == '\n' || b == '\r'
	}
	for i := start; i < end; {
		c := content[i]
		switch c {
		case '(', '[':
			if c == '(' {
				depthParen++
			} else {
				depthBracket++
			}
			i++
			continue
		case '{':
			depthBrace++
			i++
			continue
		case ')':
			if depthParen > 0 {
				depthParen--
			}
			i++
			continue
		case ']':
			if depthBracket > 0 {
				depthBracket--
			}
			i++
			continue
		case '}':
			if depthBrace > 0 {
				depthBrace--
			}
			i++
			continue
		}
		if !isSpace(c) || depthParen+depthBracket+depthBrace > 0 {
			i++
			continue
		}
		j := i
		for j < end && isSpace(content[j]) {
			j++
		}
		if j+2 < end && (string(content[j:j+2]) == "in" || string(content[j:j+2]) == "of") && isSpace(content[j+2]) {
			k := j + 2
			for k < end && isSpace(content[k]) {
				k++
			}
			return k
		}
		i = j
	}
	return -1
}

func processVueTemplateAttr(content []byte, name string, start, end int, addRef func(int, int)) {
	if start >= end {
		return
	}
	lower := strings.ToLower(name)
	if lower == "v-for" {
		if exprStart := vueVForExpressionStart(content, start, end); exprStart >= 0 {
			addRef(exprStart, end)
		}
		return
	}
	if strings.HasPrefix(lower, "v-slot") || strings.HasPrefix(lower, "#") {
		return
	}
	exprAttr := strings.HasPrefix(name, ":") ||
		strings.HasPrefix(name, "@") ||
		strings.HasPrefix(lower, "v-bind") ||
		strings.HasPrefix(lower, "v-on") ||
		lower == "v-if" || lower == "v-else-if" || lower == "v-show" ||
		strings.HasPrefix(lower, "v-model") || lower == "v-text" || lower == "v-html"
	if exprAttr {
		addRef(start, end)
	}
}

func vueExpressionIdentifiers(content []byte, start, end int) []vueNameOffset {
	out := make([]vueNameOffset, 0)
	keywords := map[string]struct{}{
		"true": {}, "false": {}, "null": {}, "undefined": {}, "this": {}, "new": {}, "typeof": {},
		"instanceof": {}, "in": {}, "of": {}, "function": {}, "return": {}, "const": {}, "let": {},
		"var": {}, "if": {}, "else": {}, "for": {}, "while": {}, "do": {}, "switch": {}, "case": {},
		"default": {}, "break": {}, "continue": {}, "void": {}, "delete": {}, "await": {}, "async": {},
		"yield": {}, "class": {}, "extends": {}, "super": {}, "import": {}, "export": {}, "from": {},
		"as": {}, "static": {}, "get": {}, "set": {}, "try": {}, "catch": {}, "finally": {}, "throw": {},
	}
	if start < 0 {
		start = 0
	}
	if end > len(content) {
		end = len(content)
	}
	for i := start; i < end; {
		c := content[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			i++
			continue
		}
		if c == '\'' || c == '"' || c == '`' {
			quote := c
			i++
			for i < end {
				if content[i] == '\\' {
					i += 2
					continue
				}
				if content[i] == quote {
					i++
					break
				}
				i++
			}
			continue
		}
		if c == '/' && i+1 < end && content[i+1] == '/' {
			for i < end && content[i] != '\n' {
				i++
			}
			continue
		}
		if c == '/' && i+1 < end && content[i+1] == '*' {
			i += 2
			for i+1 < end && !(content[i] == '*' && content[i+1] == '/') {
				i++
			}
			i += 2
			continue
		}
		if isVueIdentStart(c) {
			idStart := i
			for i < end && isVueIdentByte(content[i]) {
				i++
			}
			name := string(content[idStart:i])
			// Skip member property access: foo.bar / foo?.bar.
			prev := idStart - 1
			for prev >= start && (content[prev] == ' ' || content[prev] == '\t' || content[prev] == '\n' || content[prev] == '\r') {
				prev--
			}
			if prev >= start && content[prev] == '.' {
				continue
			}
			if _, keyword := keywords[name]; keyword {
				continue
			}
			// Skip object literal keys of the form { key: value } or , key: value.
			next := i
			for next < end && (content[next] == ' ' || content[next] == '\t' || content[next] == '\n' || content[next] == '\r') {
				next++
			}
			if next < end && content[next] == ':' {
				if prev < start || content[prev] == '{' || content[prev] == ',' {
					continue
				}
			}
			out = append(out, vueNameOffset{name: name, offset: idStart})
			continue
		}
		if c >= '0' && c <= '9' {
			for i < end && ((content[i] >= '0' && content[i] <= '9') || content[i] == '.' || content[i] == '_' || (content[i] >= 'a' && content[i] <= 'z') || (content[i] >= 'A' && content[i] <= 'Z')) {
				i++
			}
			continue
		}
		i++
	}
	return out
}
