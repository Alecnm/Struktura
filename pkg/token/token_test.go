package token

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"
)

type mockTokenizer struct {
	mu       sync.Mutex
	retCount int
	retErr   error
	calls    []string
}

func (m *mockTokenizer) CountTokens(text string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, text)
	if m.retErr != nil {
		return 0, m.retErr
	}
	if m.retCount > 0 {
		return m.retCount, nil
	}
	return len(text)/8 + 1, nil
}

func (m *mockTokenizer) callCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.calls)
}

func (m *mockTokenizer) calledWith(text string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range m.calls {
		if c == text {
			return true
		}
	}
	return false
}

type tokenizerFunc func(string) (int, error)

func (f tokenizerFunc) CountTokens(text string) (int, error) {
	return f(text)
}

var _ Tokenizer = (*mockTokenizer)(nil)

func resetEncoderState() {
	encoderOnce = sync.Once{}
	encoder = nil
	encoderErr = nil
	testHookEncoderErr = nil
}

func largeGoFixture(targetBytes int) string {
	line := "func alphaBetaGamma(i int) int { return i*i + i + 7 }\n"
	var b strings.Builder
	for b.Len() < targetBytes {
		b.WriteString(line)
	}
	return b.String()
}

func TestTokenizerInterfaceWithMockAndFunctionAdapter(t *testing.T) {
	var tok Tokenizer = &mockTokenizer{retCount: 42}
	got, err := tok.CountTokens("hello")
	if err != nil {
		t.Fatalf("CountTokens returned error: %v", err)
	}
	if got != 42 {
		t.Fatalf("CountTokens = %d, want 42", got)
	}

	var fnTok Tokenizer = tokenizerFunc(func(text string) (int, error) {
		return len(text), nil
	})
	got, err = fnTok.CountTokens("hello")
	if err != nil {
		t.Fatalf("function adapter CountTokens returned error: %v", err)
	}
	if got != 5 {
		t.Fatalf("function adapter CountTokens = %d, want 5", got)
	}
}

func TestTikTokenizerEmptyStringReturnsZero(t *testing.T) {
	resetEncoderState()

	got, err := (TikTokenizer{}).CountTokens("")
	if err != nil {
		t.Fatalf("CountTokens returned error: %v", err)
	}
	if got != 0 {
		t.Fatalf("CountTokens(\"\") = %d, want 0", got)
	}
}

func TestTikTokenizerHelloWorldDeterministicKnownCount(t *testing.T) {
	resetEncoderState()

	const text = "Hello, world!"
	first, err := (TikTokenizer{}).CountTokens(text)
	if err != nil {
		t.Fatalf("first CountTokens returned error: %v", err)
	}
	second, err := (TikTokenizer{}).CountTokens(text)
	if err != nil {
		t.Fatalf("second CountTokens returned error: %v", err)
	}

	if first != second {
		t.Fatalf("determinism failed: first=%d second=%d", first, second)
	}
	if first != 4 {
		t.Fatalf("CountTokens(%q) = %d, want known cl100k_base count 4", text, first)
	}
}

func TestTikTokenizerDeterminismTenIterations(t *testing.T) {
	resetEncoderState()

	const text = "package main\n\nfunc main() { println(\"hello\") }\n"
	var want int
	for i := 0; i < 10; i++ {
		got, err := (TikTokenizer{}).CountTokens(text)
		if err != nil {
			t.Fatalf("iteration %d returned error: %v", i, err)
		}
		if i == 0 {
			want = got
			continue
		}
		if got != want {
			t.Fatalf("iteration %d count = %d, want %d", i, got, want)
		}
	}
}

func TestTikTokenizerMultilineSnippetPositiveAndDeterministic(t *testing.T) {
	resetEncoderState()

	snippet := strings.Repeat("func add(a, b int) int { return a + b }\n", 5)
	first, err := (TikTokenizer{}).CountTokens(snippet)
	if err != nil {
		t.Fatalf("first CountTokens returned error: %v", err)
	}
	second, err := (TikTokenizer{}).CountTokens(snippet)
	if err != nil {
		t.Fatalf("second CountTokens returned error: %v", err)
	}

	if first <= 0 {
		t.Fatalf("CountTokens(multiline snippet) = %d, want > 0", first)
	}
	if first != second {
		t.Fatalf("determinism failed: first=%d second=%d", first, second)
	}
}

func TestTikTokenizerInitErrorTypedAndUnwrap(t *testing.T) {
	resetEncoderState()

	sentinel := errors.New("boom init")
	testHookEncoderErr = sentinel
	t.Cleanup(resetEncoderState)

	_, err := (TikTokenizer{}).CountTokens("any text")
	if err == nil {
		t.Fatal("CountTokens error = nil, want non-nil")
	}

	var initErr *InitError
	if !errors.As(err, &initErr) {
		t.Fatalf("errors.As(..., *InitError) = false; err=%T %v", err, err)
	}
	if !errors.Is(err, sentinel) {
		t.Fatalf("errors.Is(err, sentinel) = false; err=%v sentinel=%v", err, sentinel)
	}
	if got := initErr.Unwrap(); got != sentinel {
		t.Fatalf("Unwrap() = %v, want %v", got, sentinel)
	}
}

func TestTikTokenizerInitErrorStickyAcrossCalls(t *testing.T) {
	resetEncoderState()

	sentinel := errors.New("boom init")
	testHookEncoderErr = sentinel
	t.Cleanup(resetEncoderState)

	for i := 0; i < 3; i++ {
		_, err := (TikTokenizer{}).CountTokens("any text")
		if err == nil {
			t.Fatalf("call %d: CountTokens error = nil, want non-nil", i)
		}

		var initErr *InitError
		if !errors.As(err, &initErr) {
			t.Fatalf("call %d: errors.As(..., *InitError) = false; err=%T %v", i, err, err)
		}
		if !errors.Is(err, sentinel) {
			t.Fatalf("call %d: errors.Is(err, sentinel) = false; err=%v sentinel=%v", i, err, sentinel)
		}
	}
}

func TestNonInitErrorsDoNotMatchInitError(t *testing.T) {
	baseErr := errors.New("counting failure")
	base := &mockTokenizer{retErr: baseErr}
	tok := NewSamplingTokenizer(base, 0)

	_, err := tok.CountTokens("hello")
	if err == nil {
		t.Fatal("CountTokens error = nil, want non-nil")
	}
	if !errors.Is(err, baseErr) {
		t.Fatalf("errors.Is(err, baseErr) = false; err=%v baseErr=%v", err, baseErr)
	}

	var initErr *InitError
	if errors.As(err, &initErr) {
		t.Fatalf("errors.As(err, *InitError) = true, want false; matched=%v", initErr)
	}
}

func TestTikTokenizerSmallInputAllocsDoNotAccumulate(t *testing.T) {
	resetEncoderState()
	t.Cleanup(resetEncoderState)

	tok := TikTokenizer{}
	if _, err := tok.CountTokens("warmup initialization call"); err != nil {
		t.Fatalf("warmup CountTokens returned error: %v", err)
	}

	const smallInput = "abcdefghijklmnopqrst"
	measureAllocs := func() float64 {
		var callErr error
		allocs := testing.AllocsPerRun(1000, func() {
			if _, err := tok.CountTokens(smallInput); err != nil {
				callErr = err
			}
		})
		if callErr != nil {
			t.Fatalf("CountTokens in AllocsPerRun returned error: %v", callErr)
		}
		return allocs
	}

	first := measureAllocs()
	second := measureAllocs()
	t.Logf("small-input allocs per run: first=%.2f second=%.2f", first, second)

	if second > first+0.10 {
		t.Fatalf("allocations increased across repeated runs: first=%.2f second=%.2f", first, second)
	}
}

func TestSamplingTokenizerDelegatesAtThreshold(t *testing.T) {
	base := &mockTokenizer{retCount: 42}
	tok := NewSamplingTokenizer(base, 1000)
	text := strings.Repeat("a", 1000)

	got, err := tok.CountTokens(text)
	if err != nil {
		t.Fatalf("CountTokens returned error: %v", err)
	}
	if got != 42 {
		t.Fatalf("CountTokens = %d, want 42", got)
	}
	if base.callCount() != 1 {
		t.Fatalf("base call count = %d, want 1", base.callCount())
	}
	if !base.calledWith(text) {
		t.Fatal("base was not called with original input")
	}
}

func TestSamplingTokenizerDelegatesBelowThreshold(t *testing.T) {
	base := &mockTokenizer{retCount: 77}
	tok := NewSamplingTokenizer(base, 1000)
	text := strings.Repeat("b", 500)

	got, err := tok.CountTokens(text)
	if err != nil {
		t.Fatalf("CountTokens returned error: %v", err)
	}
	if got != 77 {
		t.Fatalf("CountTokens = %d, want 77", got)
	}
	if base.callCount() != 1 {
		t.Fatalf("base call count = %d, want 1", base.callCount())
	}
	if !base.calledWith(text) {
		t.Fatal("base was not called with original input")
	}
}

func TestSamplingTokenizerAboveThresholdDoesNotUseFullText(t *testing.T) {
	base := &mockTokenizer{}
	tok := NewSamplingTokenizer(base, 1000)
	text := strings.Repeat("c", 5000)

	got, err := tok.CountTokens(text)
	if err != nil {
		t.Fatalf("CountTokens returned error: %v", err)
	}
	if got <= 0 {
		t.Fatalf("CountTokens estimate = %d, want > 0", got)
	}
	if base.calledWith(text) {
		t.Fatal("base.CountTokens called with full text; want sampling-only segments")
	}
	if base.callCount() != 3 {
		t.Fatalf("base call count = %d, want 3 (head/mid/tail)", base.callCount())
	}
}

func TestSamplingTokenizerAccuracyWithinTenPercent(t *testing.T) {
	resetEncoderState()

	text := largeGoFixture(8000)
	exact, err := (TikTokenizer{}).CountTokens(text)
	if err != nil {
		t.Fatalf("exact CountTokens returned error: %v", err)
	}
	tok := NewSamplingTokenizer(TikTokenizer{}, 4096)
	estimate, err := tok.CountTokens(text)
	if err != nil {
		t.Fatalf("sampling CountTokens returned error: %v", err)
	}

	if exact == 0 {
		t.Fatal("exact token count is zero, want > 0")
	}
	errRatio := math.Abs(float64(estimate-exact)) / float64(exact)
	if errRatio >= 0.10 {
		t.Fatalf("estimate=%d exact=%d relerr=%.4f, want < 0.10", estimate, exact, errRatio)
	}
}

func TestSamplingTokenizerDeterminism(t *testing.T) {
	resetEncoderState()

	text := largeGoFixture(9000)
	tok := NewSamplingTokenizer(TikTokenizer{}, 4096)
	first, err := tok.CountTokens(text)
	if err != nil {
		t.Fatalf("first CountTokens returned error: %v", err)
	}
	second, err := tok.CountTokens(text)
	if err != nil {
		t.Fatalf("second CountTokens returned error: %v", err)
	}
	if first != second {
		t.Fatalf("determinism failed: first=%d second=%d", first, second)
	}
}

func TestNewSamplingTokenizerNilBasePanics(t *testing.T) {
	defer func() {
		recovered := recover()
		if recovered == nil {
			t.Fatal("panic = nil, want non-nil")
		}
		msg := fmt.Sprint(recovered)
		if !strings.Contains(msg, "base must not be nil") {
			t.Fatalf("panic message = %q, want to contain %q", msg, "base must not be nil")
		}
	}()

	_ = NewSamplingTokenizer(nil, 4096)
}

func TestNewSamplingTokenizerNegativeThresholdClampedToZero(t *testing.T) {
	base := &mockTokenizer{retCount: 31}
	tok := NewSamplingTokenizer(base, -100)

	got, err := tok.CountTokens("short text")
	if err != nil {
		t.Fatalf("CountTokens returned error: %v", err)
	}
	if got != 31 {
		t.Fatalf("CountTokens = %d, want 31", got)
	}
	if base.callCount() != 1 {
		t.Fatalf("base call count = %d, want 1", base.callCount())
	}
}

func TestNewSamplingTokenizerZeroThresholdDelegatesAll(t *testing.T) {
	base := &mockTokenizer{retCount: 9}
	tok := NewSamplingTokenizer(base, 0)

	inputs := []string{"x", strings.Repeat("z", 100), strings.Repeat("q", 5000)}
	for _, in := range inputs {
		got, err := tok.CountTokens(in)
		if err != nil {
			t.Fatalf("CountTokens(%q) returned error: %v", in, err)
		}
		if got != 9 {
			t.Fatalf("CountTokens(%q) = %d, want 9", in, got)
		}
	}
	if base.callCount() != len(inputs) {
		t.Fatalf("base call count = %d, want %d", base.callCount(), len(inputs))
	}
}

func TestTikTokenizerConcurrentCallsRaceSafe(t *testing.T) {
	resetEncoderState()

	inputs := []string{
		"alpha", "beta", "gamma", "delta",
		"epsilon", "zeta", "eta", "theta",
	}

	tok := TikTokenizer{}
	want := make([]int, len(inputs))
	for i, in := range inputs {
		count, err := tok.CountTokens(in)
		if err != nil {
			t.Fatalf("sequential warmup count failed: %v", err)
		}
		want[i] = count
	}

	got := make([]int, len(inputs))
	errCh := make(chan error, len(inputs))
	var wg sync.WaitGroup
	for i, in := range inputs {
		wg.Add(1)
		go func(i int, text string) {
			defer wg.Done()
			c, err := tok.CountTokens(text)
			if err != nil {
				errCh <- err
				return
			}
			got[i] = c
		}(i, in)
	}
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatalf("concurrent CountTokens returned error: %v", err)
	}
	for i := range inputs {
		if got[i] != want[i] {
			t.Fatalf("input %q concurrent count=%d, want %d", inputs[i], got[i], want[i])
		}
	}
}

func TestSamplingTokenizerConcurrentCallsRaceSafe(t *testing.T) {
	resetEncoderState()

	inputs := []string{
		strings.Repeat("a", 200),
		strings.Repeat("b", 4200),
		strings.Repeat("c", 300),
		strings.Repeat("d", 6100),
		strings.Repeat("e", 800),
		strings.Repeat("f", 9000),
		strings.Repeat("g", 100),
		strings.Repeat("h", 7000),
	}

	tok := NewSamplingTokenizer(TikTokenizer{}, 4096)
	want := make([]int, len(inputs))
	for i, in := range inputs {
		count, err := tok.CountTokens(in)
		if err != nil {
			t.Fatalf("sequential warmup count failed: %v", err)
		}
		want[i] = count
	}

	got := make([]int, len(inputs))
	errCh := make(chan error, len(inputs))
	var wg sync.WaitGroup
	for i, in := range inputs {
		wg.Add(1)
		go func(i int, text string) {
			defer wg.Done()
			c, err := tok.CountTokens(text)
			if err != nil {
				errCh <- err
				return
			}
			got[i] = c
		}(i, in)
	}
	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatalf("concurrent CountTokens returned error: %v", err)
	}
	for i := range inputs {
		if got[i] != want[i] {
			t.Fatalf("input[%d] concurrent count=%d, want %d", i, got[i], want[i])
		}
	}
}

func BenchmarkTikTokenizerCountTokensSmallInput(b *testing.B) {
	resetEncoderState()

	tok := TikTokenizer{}
	if _, err := tok.CountTokens("warmup initialization call"); err != nil {
		b.Fatalf("warmup CountTokens returned error: %v", err)
	}

	const smallInput = "abcdefghijklmnopqrst"
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := tok.CountTokens(smallInput); err != nil {
			b.Fatalf("CountTokens returned error: %v", err)
		}
	}
}
