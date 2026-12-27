package treecontext

import (
	"context"
	"fmt"
	"strings"
	"testing"

	tsgolang "github.com/alexaandru/go-sitter-forest/go"
	sitter "github.com/alexaandru/go-tree-sitter-bare"
)

func TestNewTreeContextNilRoot(t *testing.T) {
	tc, err := NewTreeContext([]byte("package p\n"), sitter.Node{}, Config{})
	if err == nil {
		t.Fatal("expected error")
	}
	if tc != nil {
		t.Fatal("expected nil tree context")
	}
}

func TestNewTreeContextValidInputs(t *testing.T) {
	src := []byte("package p\n\nfunc A() {}\n")
	tree, root := parseGoRoot(t, src)
	defer tree.Close()

	tc, err := NewTreeContext(src, root, Config{})
	if err != nil {
		t.Fatalf("NewTreeContext returned error: %v", err)
	}
	if tc == nil {
		t.Fatal("expected non-nil tree context")
	}
}

func TestAddLinesOfInterestOutOfRange(t *testing.T) {
	src := []byte("package p\n\nfunc A() {}\n")
	tree, root := parseGoRoot(t, src)
	defer tree.Close()

	tc, err := NewTreeContext(src, root, Config{})
	if err != nil {
		t.Fatalf("NewTreeContext returned error: %v", err)
	}
	tc.AddLinesOfInterest([]int{0, 999, 3})
	out := tc.Format()
	if !strings.Contains(out, "func A() {}") {
		t.Fatalf("expected valid line to appear, got:\n%s", out)
	}
}

func TestAddLinesOfInterestAccumulatesAcrossCalls(t *testing.T) {
	src := []byte("package p\n\nfunc A() {}\nfunc B() {}\n")
	tree, root := parseGoRoot(t, src)
	defer tree.Close()

	tc, err := NewTreeContext(src, root, Config{LOIPad: 0})
	if err != nil {
		t.Fatalf("NewTreeContext returned error: %v", err)
	}

	tc.AddLinesOfInterest([]int{3})
	tc.AddLinesOfInterest([]int{4})
	out := tc.Format()

	if !strings.Contains(out, "func A() {}") || !strings.Contains(out, "func B() {}") {
		t.Fatalf("expected LOIs from both AddLinesOfInterest calls:\n%s", out)
	}
}

func TestLOIPadding(t *testing.T) {
	src := []byte("package p\n\nvar A = 1\nvar B = 2\nvar C = 3\n")
	tree, root := parseGoRoot(t, src)
	defer tree.Close()

	tc, _ := NewTreeContext(src, root, Config{LOIPad: 1})
	tc.AddLinesOfInterest([]int{4})
	out := tc.Format()
	for _, want := range []string{"var A = 1", "var B = 2", "var C = 3"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in output:\n%s", want, out)
		}
	}
}

func TestLOIPaddingAtFileBoundary(t *testing.T) {
	src := []byte("package p\nvar A = 1\nvar B = 2\nvar C = 3\nvar D = 4\n")
	tree, root := parseGoRoot(t, src)
	defer tree.Close()

	tc, _ := NewTreeContext(src, root, Config{LOIPad: 2})
	tc.AddLinesOfInterest([]int{1})
	out := tc.Format()
	if !strings.Contains(out, "package p") {
		t.Fatalf("expected package line in output:\n%s", out)
	}
	if strings.Contains(out, "L00") {
		t.Fatalf("unexpected out-of-range content in output:\n%s", out)
	}
}

func TestAncestorExpansion(t *testing.T) {
	src := []byte(`package p

type Server struct {
	name string
}

func (s *Server) Handle() {
	_ = s.name
}
`)
	tree, root := parseGoRoot(t, src)
	defer tree.Close()

	loi := lineOf(src, "func (s *Server) Handle()")
	tc, _ := NewTreeContext(src, root, Config{})
	tc.AddLinesOfInterest([]int{loi})
	out := tc.Format()

	for _, want := range []string{"package p", "type Server struct {", "func (s *Server) Handle()"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in output:\n%s", want, out)
		}
	}
}

func TestSharedAncestorDeduplication(t *testing.T) {
	src := []byte(`package p

type Foo struct {
	value int
}

func (f *Foo) A() {
	_ = f.value
}

func (f *Foo) B() {
	_ = f.value
}
`)
	tree, root := parseGoRoot(t, src)
	defer tree.Close()

	tc, _ := NewTreeContext(src, root, Config{})
	tc.AddLinesOfInterest([]int{lineOf(src, "func (f *Foo) A() {"), lineOf(src, "func (f *Foo) B() {")})
	out := tc.Format()

	if strings.Count(out, "type Foo struct {") != 1 {
		t.Fatalf("expected exactly one shared ancestor header:\n%s", out)
	}
}

func TestTopLevelLOINoEnclosingScope(t *testing.T) {
	src := []byte("package p\n\nvar ErrFoo = 1\n")
	tree, root := parseGoRoot(t, src)
	defer tree.Close()

	tc, _ := NewTreeContext(src, root, Config{})
	tc.AddLinesOfInterest([]int{3})
	out := tc.Format()
	if !strings.Contains(out, "var ErrFoo = 1") {
		t.Fatalf("missing top-level LOI:\n%s", out)
	}
}

func TestBodyElisionSingleMarker(t *testing.T) {
	src := numberedSource(30)
	tree, root := parseGoRoot(t, []byte(src))
	defer tree.Close()

	tc, _ := NewTreeContext([]byte(src), root, Config{LOIPad: 0})
	tc.AddLinesOfInterest([]int{5, 20})
	out := tc.Format()
	if strings.Count(out, "⋮...\n") < 1 {
		t.Fatalf("expected at least one elision marker:\n%s", out)
	}
}

func TestNoElisionMarkerContiguousLines(t *testing.T) {
	src := numberedSource(12)
	tree, root := parseGoRoot(t, []byte(src))
	defer tree.Close()

	tc, _ := NewTreeContext([]byte(src), root, Config{LOIPad: 0})
	tc.AddLinesOfInterest([]int{8, 9, 10})
	out := tc.Format()
	if strings.Contains(out, "⋮...\n│ var L09") {
		t.Fatalf("unexpected elision between contiguous lines:\n%s", out)
	}
}

func TestElisionMarkerAtStart(t *testing.T) {
	src := numberedSource(20)
	tree, root := parseGoRoot(t, []byte(src))
	defer tree.Close()

	tc, _ := NewTreeContext([]byte(src), root, Config{LOIPad: 0})
	tc.AddLinesOfInterest([]int{15})
	out := tc.Format()
	if !strings.HasPrefix(out, "⋮...\n") {
		t.Fatalf("expected leading elision marker:\n%s", out)
	}
}

func TestSmallGapClosure(t *testing.T) {
	src := numberedSource(12)
	tree, root := parseGoRoot(t, []byte(src))
	defer tree.Close()

	tc, _ := NewTreeContext([]byte(src), root, Config{LOIPad: 0})
	tc.AddLinesOfInterest([]int{7, 9})
	out := tc.Format()
	if !strings.Contains(out, "var L06 = 6") || !strings.Contains(out, "var L08 = 8") {
		t.Fatalf("expected LOI boundary lines to appear:\n%s", out)
	}
	if !strings.Contains(out, "var L07 = 7") {
		t.Fatalf("expected gap closure for intermediate line:\n%s", out)
	}
	if strings.Contains(out, "var L06 = 6\n⋮...\n│ var L08 = 8") {
		t.Fatalf("unexpected elision marker between bridged lines:\n%s", out)
	}
}

func TestTrailingBlankAfterVisibleLine(t *testing.T) {
	src := []byte("package p\n\nfunc A() {}\n\nfunc B() {}\n")
	tree, root := parseGoRoot(t, src)
	defer tree.Close()

	tc, _ := NewTreeContext(src, root, Config{LOIPad: 0})
	tc.AddLinesOfInterest([]int{3})
	out := tc.Format()
	if !strings.Contains(out, "│ \n") {
		t.Fatalf("expected trailing blank line to be included:\n%s", out)
	}
}

func TestLinePrefixPipeCharacter(t *testing.T) {
	src := []byte("package p\n\nfunc A() {}\n")
	tree, root := parseGoRoot(t, src)
	defer tree.Close()

	tc, _ := NewTreeContext(src, root, Config{})
	tc.AddLinesOfInterest([]int{3})
	out := tc.Format()
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		if line == "⋮..." {
			continue
		}
		if !strings.HasPrefix(line, "│ ") {
			t.Fatalf("line missing pipe prefix: %q", line)
		}
	}
}

func TestLineLengthClamping(t *testing.T) {
	long := strings.Repeat("a", 150)
	src := []byte("package p\n\nvar X = \"" + long + "\"\n")
	tree, root := parseGoRoot(t, src)
	defer tree.Close()

	tc, _ := NewTreeContext(src, root, Config{MaxLineLen: 100})
	tc.AddLinesOfInterest([]int{3})
	out := tc.Format()
	for _, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		if strings.Contains(line, "var X =") {
			content := strings.TrimPrefix(line, "│ ")
			if len([]rune(content)) != 100 {
				t.Fatalf("expected clamped output of 100 runes, got %d", len([]rune(content)))
			}
		}
	}
}

func TestLineAtOrBelowMaxLenUnmodified(t *testing.T) {
	line := strings.Repeat("b", 80)
	src := []byte("package p\n\nvar X = \"" + line + "\"\n")
	tree, root := parseGoRoot(t, src)
	defer tree.Close()

	tc, _ := NewTreeContext(src, root, Config{MaxLineLen: 100})
	tc.AddLinesOfInterest([]int{3})
	out := tc.Format()
	if !strings.Contains(out, line) {
		t.Fatalf("expected unmodified short line in output:\n%s", out)
	}
}

func TestEmptyLOIsReturnsEmptyString(t *testing.T) {
	src := []byte("package p\n\nfunc A() {}\n")
	tree, root := parseGoRoot(t, src)
	defer tree.Close()

	tc, _ := NewTreeContext(src, root, Config{})
	if got := tc.Format(); got != "" {
		t.Fatalf("expected empty output, got %q", got)
	}
}

func TestReleaseLinesAndSetSource(t *testing.T) {
	src := []byte("package p\n\nfunc A() {}\n")
	tree, root := parseGoRoot(t, src)
	defer tree.Close()

	tc, err := NewTreeContext(src, root, Config{})
	if err != nil {
		t.Fatalf("NewTreeContext returned error: %v", err)
	}
	want := tc.FormatWithLOIs([]int{3})
	tc.ReleaseLines()
	if tc.HasLines() {
		t.Fatal("HasLines = true after ReleaseLines")
	}
	if got := tc.FormatWithLOIs([]int{3}); got != "" {
		t.Fatalf("FormatWithLOIs without lines = %q, want empty", got)
	}
	tc.SetSource(src)
	if !tc.HasLines() {
		t.Fatal("HasLines = false after SetSource")
	}
	if got := tc.FormatWithLOIs([]int{3}); got != want {
		t.Fatalf("output after SetSource differs\n got:\n%s\nwant:\n%s", got, want)
	}
}

func TestFormatWithLOIsDoesNotMutateBase(t *testing.T) {
	src := []byte("package p\n\nfunc A() {}\n\n\n\n\nfunc B() {}\n")
	tree, root := parseGoRoot(t, src)
	defer tree.Close()

	base, err := NewTreeContext(src, root, Config{})
	if err != nil {
		t.Fatalf("NewTreeContext returned error: %v", err)
	}
	first := base.FormatWithLOIs([]int{3})
	second := base.FormatWithLOIs([]int{8})
	if first == "" || second == "" {
		t.Fatalf("expected non-empty FormatWithLOIs outputs, got %q and %q", first, second)
	}
	if !strings.Contains(first, "func A() {}") || strings.Contains(first, "func B() {}") {
		t.Fatalf("unexpected first output:\n%s", first)
	}
	if !strings.Contains(second, "func B() {}") || strings.Contains(second, "func A() {}") {
		t.Fatalf("unexpected second output:\n%s", second)
	}
	if out := base.Format(); out != "" {
		t.Fatalf("FormatWithLOIs mutated base LOIs: %q", out)
	}

	fresh, _ := NewTreeContext(src, root, Config{})
	fresh.AddLinesOfInterest([]int{3})
	if fresh.Format() != first {
		t.Fatalf("FormatWithLOIs output differs from fresh context")
	}
}

func TestDeterminism(t *testing.T) {
	src := []byte("package p\n\nfunc A() {}\nfunc B() {}\nfunc C() {}\n")
	tree, root := parseGoRoot(t, src)
	defer tree.Close()

	tc, _ := NewTreeContext(src, root, Config{})
	tc.AddLinesOfInterest([]int{5, 3, 4})
	a := tc.Format()
	b := tc.Format()
	if a != b {
		t.Fatalf("non-deterministic output\nA:\n%s\nB:\n%s", a, b)
	}
}

func TestMultiLOIAscendingOrder(t *testing.T) {
	src := numberedSource(35)
	tree, root := parseGoRoot(t, []byte(src))
	defer tree.Close()

	tc, _ := NewTreeContext([]byte(src), root, Config{LOIPad: 0})
	tc.AddLinesOfInterest([]int{30, 5, 15})
	out := tc.Format()
	i5 := strings.Index(out, "var L04 = 4")
	i15 := strings.Index(out, "var L14 = 14")
	i30 := strings.Index(out, "var L29 = 29")
	if !(i5 >= 0 && i15 > i5 && i30 > i15) {
		t.Fatalf("unexpected line ordering:\n%s", out)
	}
}

func parseGoRoot(t *testing.T, src []byte) (*sitter.Tree, sitter.Node) {
	t.Helper()
	p := sitter.NewParser()
	if !p.SetLanguage(sitter.NewLanguage(tsgolang.GetLanguage())) {
		t.Fatal("SetLanguage returned false")
	}
	tree, err := p.ParseString(context.Background(), nil, src)
	if err != nil || tree == nil {
		t.Fatalf("parse failed: %v", err)
	}
	root := tree.RootNode()
	if root.IsNull() {
		tree.Close()
		t.Fatal("parse returned null root")
	}
	return tree, root
}

func numberedSource(n int) string {
	lines := make([]string, 0, n+1)
	lines = append(lines, "package p")
	for i := 1; i <= n; i++ {
		lines = append(lines, fmt.Sprintf("var L%02d = %d", i, i))
	}
	return strings.Join(lines, "\n") + "\n"
}

func lineOf(src []byte, needle string) int {
	lines := strings.Split(strings.TrimSuffix(string(src), "\n"), "\n")
	for i, line := range lines {
		if strings.Contains(line, needle) {
			return i + 1
		}
	}
	return 0
}
