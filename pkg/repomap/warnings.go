package repomap

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/alecnm/struktura/pkg/languages"
	"github.com/alecnm/struktura/pkg/parser"
)

type warningCollector struct {
	warnings    []string
	unsupported map[string]int
	detailed    bool
}

func newWarningCollector(detailed bool) *warningCollector {
	return &warningCollector{
		warnings:    make([]string, 0),
		unsupported: make(map[string]int),
		detailed:    detailed,
	}
}

func (c *warningCollector) add(warning string) {
	c.warnings = append(c.warnings, warning)
}

func (c *warningCollector) addError(relPath string, err error) {
	if err == nil {
		return
	}
	if !c.detailed && isUnsupportedLanguageError(err) {
		ext := strings.ToLower(filepath.Ext(relPath))
		c.unsupported[ext]++
		return
	}
	c.warnings = append(c.warnings, err.Error())
}

func (c *warningCollector) list() []string {
	if len(c.unsupported) == 0 {
		return c.warnings
	}
	extensions := make([]string, 0, len(c.unsupported))
	for ext := range c.unsupported {
		extensions = append(extensions, ext)
	}
	slices.Sort(extensions)

	out := make([]string, 0, len(c.warnings)+len(extensions))
	out = append(out, c.warnings...)
	for _, ext := range extensions {
		out = append(out, formatUnsupportedSummary(ext, c.unsupported[ext]))
	}
	return out
}

func formatUnsupportedSummary(ext string, count int) string {
	noun := "files"
	if count == 1 {
		noun = "file"
	}
	if ext == "" {
		return fmt.Sprintf("unsupported language: skipped %d %s with no extension", count, noun)
	}
	return fmt.Sprintf("unsupported language: skipped %d %s with extension %q", count, noun, ext)
}

func isUnsupportedLanguageError(err error) bool {
	var unsupported *languages.UnsupportedLanguageError
	if errors.As(err, &unsupported) {
		return true
	}
	var unsupportedParser *parser.UnsupportedParserLanguageError
	return errors.As(err, &unsupportedParser)
}
