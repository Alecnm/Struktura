package parser

import (
	"bytes"
	"path/filepath"
	"strings"

	"github.com/alecnm/struktura/pkg/model"
)

func isBladePath(path string) bool {
	return strings.HasSuffix(strings.ToLower(filepath.ToSlash(path)), ".blade.php")
}

// prepareBlade masks HTML outside PHP regions while preserving byte offsets and
// line numbers, then extracts Blade component, directive, and expression tags.
func prepareBlade(path string, content []byte) ([]byte, []model.Tag) {
	return maskBladeSource(content), bladeExtraTags(path, content)
}

func maskBladeSource(content []byte) []byte {
	source := make([]byte, len(content))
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
		if content[i] == '<' && i+1 < len(content) && content[i+1] == '?' {
			openEnd, ok := bladeOpenTagEnd(content, i)
			if !ok {
				break
			}
			closeRel := bytes.Index(content[openEnd:], []byte("?>"))
			end := len(content)
			if closeRel >= 0 {
				end = openEnd + closeRel + 2
			}
			copy(source[i:end], content[i:end])
			i = end
			continue
		}
		if content[i] != '@' || i+4 > len(content) || !bytes.HasPrefix(lower[i:], []byte("@php")) {
			i++
			continue
		}
		after := i + len("@php")
		if after < len(content) && isVueIdentByte(lower[after]) {
			i++
			continue
		}
		if after < len(content) && lower[after] == '(' {
			// Inline @php(...) is handled by the tag scanner.
			i = after + 1
			continue
		}
		closeStart, ok := bladeDirectiveStart(lower, after, "endphp")
		if !ok {
			i = after
			continue
		}
		rangeEnd := closeStart + len("@endphp")
		if after < closeStart && (lower[after] == ' ' || lower[after] == '\t') {
			// Consume one separator so the body keeps its exact byte offsets.
			copy(source[i:i+5], []byte("<?php"))
			interiorLen := closeStart - after - 1
			copy(source[i+5:i+5+interiorLen], content[after+1:closeStart])
			closePos := i + 5 + interiorLen
			copy(source[closePos:closePos+2], []byte("?>"))
			for k := closePos + 2; k < rangeEnd; k++ {
				source[k] = ' '
			}
		} else {
			// Expand @php to <?php and shift the block body by one byte.
			// Newlines inside the body shift with it, so line numbers stay
			// exact; extra bytes become padding after ?> in the original span.
			interiorLen := closeStart - after
			copy(source[i:i+5], []byte("<?php"))
			copy(source[i+5:i+5+interiorLen], content[after:closeStart])
			closePos := i + 5 + interiorLen
			copy(source[closePos:closePos+2], []byte("?>"))
			for k := closePos + 2; k < rangeEnd; k++ {
				source[k] = ' '
			}
		}
		i = rangeEnd
	}
	return source
}

func bladeOpenTagEnd(content []byte, from int) (int, bool) {
	rel := bytes.IndexByte(content[from:], '>')
	if rel < 0 {
		return 0, false
	}
	return from + rel + 1, true
}

func bladeDirectiveStart(lower []byte, from int, name string) (int, bool) {
	needle := []byte("@" + name)
	for from < len(lower) {
		rel := bytes.Index(lower[from:], needle)
		if rel < 0 {
			return 0, false
		}
		start := from + rel
		next := start + len(needle)
		if next >= len(lower) || !isVueIdentByte(lower[next]) {
			return start, true
		}
		from = next
	}
	return 0, false
}

func bladeExtraTags(path string, content []byte) []model.Tag {
	tags := make([]model.Tag, 0, 16)
	if component := bladeComponentName(path); component != "" {
		startLine, startCol, endLine := bladeContentBounds(content)
		tags = append(tags, model.Tag{
			Kind:    model.KindDef,
			Symbol:  component,
			Line:    startLine,
			Column:  startCol,
			EndLine: endLine,
		})
	}
	seen := make(map[bladeRefKey]struct{})
	addRef := func(start, end int, qualifier string) {
		for _, ident := range bladeExpressionRefs(content, start, end) {
			key := bladeRefKey{name: ident.name, offset: ident.offset}
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			line, column := vueLineColumn(content, ident.offset)
			tags = append(tags, model.Tag{
				Kind:      model.KindRef,
				Symbol:    ident.name,
				Line:      line,
				Column:    column,
				EndLine:   line,
				Qualifier: qualifier,
			})
		}
	}
	addLiteralRef := func(offset int, value string) {
		value = strings.TrimSpace(value)
		if value == "" {
			return
		}
		key := bladeRefKey{name: value, offset: offset}
		if _, ok := seen[key]; ok {
			return
		}
		seen[key] = struct{}{}
		line, column := vueLineColumn(content, offset)
		tags = append(tags, model.Tag{Kind: model.KindRef, Symbol: value, Line: line, Column: column, EndLine: line})
	}

	lower := bytes.ToLower(content)
	for i := 0; i < len(content); {
		if content[i] == '<' {
			if i+1 < len(content) && content[i+1] == '?' {
				openEnd, ok := bladeOpenTagEnd(content, i)
				if !ok {
					break
				}
				rel := bytes.Index(content[openEnd:], []byte("?>"))
				if rel < 0 {
					break
				}
				i = openEnd + rel + 2
				continue
			}
			if i+3 < len(content) && bytes.HasPrefix(content[i:], []byte("<!--")) {
				rel := bytes.Index(content[i+4:], []byte("-->"))
				if rel < 0 {
					break
				}
				i = i + 4 + rel + 3
				continue
			}
			next := i + 1
			if next < len(content) && content[next] == '/' {
				for next < len(content) && content[next] != '>' {
					next++
				}
				if next < len(content) {
					next++
				}
				i = next
				continue
			}
			tagStart := next
			for next < len(content) && (isVueTagNameChar(content[next]) || content[next] == ':') {
				next++
			}
			name := string(content[tagStart:next])
			if strings.HasPrefix(name, "x-") || strings.HasPrefix(name, "livewire:") {
				addLiteralRef(tagStart, name)
			}
			i = next
			continue
		}
		if content[i] == '{' && i+1 < len(content) && (content[i+1] == '{' || content[i+1] == '!') {
			openLen := 2
			closeToken := "}}"
			if content[i+1] == '!' {
				if i+2 >= len(content) || content[i+2] != '!' {
					i++
					continue
				}
				openLen = 3
				closeToken = "!!}"
			}
			exprStart := i + openLen
			rel := bytes.Index(content[exprStart:], []byte(closeToken))
			if rel < 0 {
				break
			}
			exprEnd := exprStart + rel
			addRef(exprStart, exprEnd, "")
			i = exprEnd + len(closeToken)
			continue
		}
		if content[i] != '@' {
			i++
			continue
		}
		nameStart := i + 1
		nameEnd := nameStart
		for nameEnd < len(content) && (isVueIdentByte(content[nameEnd]) || content[nameEnd] == '_') {
			nameEnd++
		}
		if nameEnd == nameStart {
			i++
			continue
		}
		directive := strings.ToLower(string(content[nameStart:nameEnd]))
		if directive == "verbatim" {
			closeStart, ok := bladeDirectiveStart(lower, nameEnd, "endverbatim")
			if !ok {
				break
			}
			i = closeStart + len("@endverbatim")
			continue
		}
		if directive == "php" {
			if nameEnd < len(content) && content[nameEnd] == '(' {
				close := matchParen(content, nameEnd)
				if close >= 0 {
					addRef(nameEnd+1, close, "")
					i = close + 1
					continue
				}
			} else {
				closeStart, ok := bladeDirectiveStart(lower, nameEnd, "endphp")
				if ok {
					i = closeStart + len("@endphp")
					continue
				}
			}
			i = nameEnd
			continue
		}
		if directive == "inertia" || directive == "inertiahead" || directive == "vite" {
			i = nameEnd
			continue
		}
		argStart := nameEnd
		for argStart < len(content) && (content[argStart] == ' ' || content[argStart] == '\t') {
			argStart++
		}
		if argStart < len(content) && content[argStart] == '(' {
			close := matchParen(content, argStart)
			if close >= 0 {
				if directive == "include" || directive == "extends" || directive == "component" || directive == "livewire" || directive == "each" {
					if litOffset, literal, ok := bladeFirstStringLiteral(content, argStart+1, close); ok {
						addLiteralRef(litOffset, literal)
					}
				}
				addRef(argStart+1, close, "")
				i = close + 1
				continue
			}
		}
		i = nameEnd
	}
	return tags
}

type bladeRefKey struct {
	name   string
	offset int
}

func bladeFirstStringLiteral(content []byte, start, end int) (int, string, bool) {
	for i := start; i < end; i++ {
		c := content[i]
		if c != '\'' && c != '"' {
			continue
		}
		quote := c
		litStart := i + 1
		j := litStart
		for j < end {
			if content[j] == '\\' {
				j += 2
				continue
			}
			if content[j] == quote {
				return i, string(content[litStart:j]), true
			}
			j++
		}
		return 0, "", false
	}
	return 0, "", false
}

func bladeComponentName(path string) string {
	clean := filepath.ToSlash(path)
	clean = strings.TrimSuffix(clean, filepath.Ext(clean))
	clean = strings.TrimSuffix(clean, ".blade")
	marker := "components/"
	idx := strings.LastIndex(clean, marker)
	if idx < 0 {
		return ""
	}
	rest := clean[idx+len(marker):]
	if rest == "" {
		return ""
	}
	if strings.HasSuffix(rest, "/index") {
		rest = strings.TrimSuffix(rest, "/index")
	}
	rest = strings.ReplaceAll(rest, "/", ".")
	return "x-" + rest
}

func bladeContentBounds(content []byte) (int, int, int) {
	start := 0
	for start < len(content) && (content[start] == ' ' || content[start] == '\t' || content[start] == '\n' || content[start] == '\r') {
		start++
	}
	if start >= len(content) {
		return 1, 1, 1
	}
	line, column := vueLineColumn(content, start)
	end := len(content)
	for end > start && (content[end-1] == ' ' || content[end-1] == '\t' || content[end-1] == '\n' || content[end-1] == '\r') {
		end--
	}
	endLine, _ := vueLineColumn(content, end-1)
	if endLine < line {
		endLine = line
	}
	return line, column, endLine
}

func bladeExpressionRefs(content []byte, start, end int) []vueNameOffset {
	if start < 0 {
		start = 0
	}
	if end > len(content) {
		end = len(content)
	}
	keywords := map[string]struct{}{
		"array": {}, "as": {}, "break": {}, "callable": {}, "case": {}, "catch": {}, "class": {},
		"clone": {}, "const": {}, "continue": {}, "declare": {}, "default": {}, "do": {}, "echo": {},
		"else": {}, "elseif": {}, "empty": {}, "enddeclare": {}, "endfor": {}, "endforeach": {},
		"endif": {}, "endswitch": {}, "endwhile": {}, "eval": {}, "exit": {}, "extends": {}, "final": {},
		"finally": {}, "fn": {}, "for": {}, "foreach": {}, "function": {}, "global": {}, "goto": {},
		"if": {}, "implements": {}, "include": {}, "include_once": {}, "instanceof": {}, "insteadof": {},
		"interface": {}, "isset": {}, "list": {}, "match": {}, "namespace": {}, "new": {}, "or": {},
		"print": {}, "private": {}, "protected": {}, "public": {}, "readonly": {}, "require": {},
		"require_once": {}, "return": {}, "static": {}, "switch": {}, "throw": {}, "trait": {}, "try": {},
		"unset": {}, "use": {}, "var": {}, "while": {}, "xor": {}, "yield": {}, "true": {}, "false": {},
		"null": {}, "and": {}, "not": {},
	}
	refs := make([]vueNameOffset, 0)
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
		if c == '$' && i+1 < end && isVueIdentStart(content[i+1]) {
			nameStart := i + 1
			j := nameStart
			for j < end && isVueIdentByte(content[j]) {
				j++
			}
			if string(content[nameStart:j]) != "this" {
				refs = append(refs, vueNameOffset{name: string(content[nameStart:j]), offset: i})
			}
			i = j
			continue
		}
		if isVueIdentStart(c) {
			nameStart := i
			j := nameStart
			for j < end && isVueIdentByte(content[j]) {
				j++
			}
			name := string(content[nameStart:j])
			if _, keyword := keywords[strings.ToLower(name)]; keyword {
				i = j
				continue
			}
			k := j
			for k < end && (content[k] == ' ' || content[k] == '\t' || content[k] == '\n' || content[k] == '\r') {
				k++
			}
			if k+1 < end && content[k] == ':' && content[k+1] == ':' {
				refs = append(refs, vueNameOffset{name: name, offset: nameStart})
				i = j
				continue
			}
			if k < end && content[k] == '(' {
				refs = append(refs, vueNameOffset{name: name, offset: nameStart})
			}
			i = j
			continue
		}
		i++
	}
	return refs
}
