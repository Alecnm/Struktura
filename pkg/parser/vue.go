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
	tags := make([]model.Tag, 0, 8)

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
			j := i + 1
			if j < block.end && content[j] == '/' {
				i = j + 1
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
