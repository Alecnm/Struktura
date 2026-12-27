package token

import (
	"fmt"
	"math"
	"sync"

	"github.com/pkoukk/tiktoken-go"
)

// Tokenizer counts tokens for the given text.
// Implementations must be safe to call concurrently.
type Tokenizer interface {
	CountTokens(text string) (int, error)
}

// InitError reports tokenizer encoder initialization failures.
type InitError struct {
	Cause error
}

// Error returns a human-readable initialization failure.
func (e *InitError) Error() string {
	return fmt.Sprintf("token: encoder initialization failed: %v", e.Cause)
}

// Unwrap returns the underlying initialization cause.
func (e *InitError) Unwrap() error {
	return e.Cause
}

// compile-time interface checks
var (
	_ error     = (*InitError)(nil)
	_ Tokenizer = TikTokenizer{}
	_ Tokenizer = SamplingTokenizer{}
)

var (
	encoderOnce sync.Once
	encoder     *tiktoken.Tiktoken
	encoderErr  error

	// testHookEncoderErr allows tests to force init failures.
	testHookEncoderErr error
)

// TikTokenizer counts tokens using tiktoken's cl100k_base encoding.
//
// Note: pkoukk/tiktoken-go loads BPE files from OpenAI URLs and caches them under
// TIKTOKEN_CACHE_DIR (or DATA_GYM_CACHE_DIR, else os.TempDir()/data-gym-cache).
// This implementation relies on that behavior and wraps initialization failures
// in *InitError.
type TikTokenizer struct{}

// CountTokens returns exact cl100k_base token counts for text.
func (t TikTokenizer) CountTokens(text string) (int, error) {
	encoderOnce.Do(func() {
		if testHookEncoderErr != nil {
			encoderErr = testHookEncoderErr
			return
		}

		enc, err := tiktoken.GetEncoding("cl100k_base")
		if err != nil {
			encoderErr = err
			return
		}
		encoder = enc
	})

	if encoderErr != nil {
		return 0, &InitError{Cause: encoderErr}
	}
	if text == "" {
		return 0, nil
	}

	tokens := encoder.Encode(text, nil, nil)
	return len(tokens), nil
}

const minSegmentBytes = 64

// SamplingTokenizer estimates token counts for large inputs by sampling.
type SamplingTokenizer struct {
	base      Tokenizer
	threshold int
}

// NewSamplingTokenizer returns a threshold-based sampling tokenizer.
func NewSamplingTokenizer(base Tokenizer, threshold int) Tokenizer {
	if base == nil {
		panic("token: NewSamplingTokenizer: base must not be nil")
	}
	if threshold < 0 {
		threshold = 0
	}

	return SamplingTokenizer{base: base, threshold: threshold}
}

// CountTokens delegates small inputs and estimates large inputs.
func (s SamplingTokenizer) CountTokens(text string) (int, error) {
	if s.threshold == 0 {
		return s.base.CountTokens(text)
	}

	if len(text) <= s.threshold {
		return s.base.CountTokens(text)
	}

	segLen := s.threshold / 4
	if segLen < minSegmentBytes {
		segLen = minSegmentBytes
	}
	if maxSeg := len(text) / 3; segLen > maxSeg {
		segLen = maxSeg
	}

	head := text[:segLen]
	midOff := (len(text) - segLen) / 2
	mid := text[midOff : midOff+segLen]
	tail := text[len(text)-segLen:]

	hCount, err := s.base.CountTokens(head)
	if err != nil {
		return 0, err
	}
	mCount, err := s.base.CountTokens(mid)
	if err != nil {
		return 0, err
	}
	tCount, err := s.base.CountTokens(tail)
	if err != nil {
		return 0, err
	}

	totalSampled := 3 * segLen
	sampleTokens := hCount + mCount + tCount
	estimate := int(math.Round(float64(sampleTokens) / float64(totalSampled) * float64(len(text))))
	return estimate, nil
}
