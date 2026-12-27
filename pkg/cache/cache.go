package cache

import (
	"crypto/sha256"
	"encoding/gob"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/alecnm/struktura/pkg/parser"
)

// DefaultParserVersion is the canonical parser schema version used in cache
// keys. Bumping this value invalidates all existing cache entries globally.
const DefaultParserVersion = "v6"

// Key uniquely identifies one parsed file result.
//
// All six fields participate in exact identity comparison.
type Key struct {
	RelativePath  string
	ModTime       time.Time
	Size          int64
	ParserVersion string
	QueryHash     string
	ContentHash   string
}

// Entry is a stored cache envelope containing its key and parsed result.
type Entry struct {
	Key    Key
	Result parser.FileResult
}

// Store defines the transport-agnostic cache contract for parsed file results.
type Store interface {
	// Get retrieves a cached result for key k.
	//
	// Cold miss and stale entry cases return (zero, false, nil). Corrupt or
	// unreadable cache entries return (zero, false, err).
	Get(k Key) (parser.FileResult, bool, error)

	// GetEntry returns the stored envelope when RelativePath, ParserVersion,
	// and QueryHash match. Cold misses return (zero, false, nil).
	GetEntry(k Key) (Entry, bool, error)

	// Put stores result under key k, overwriting any existing entry.
	Put(k Key, result parser.FileResult) error
}

// DiskStore is a filesystem-backed cache implementation.
type DiskStore struct {
	dir string
}

// NewDiskStore creates a disk-backed store rooted at dir.
//
// It creates the full directory tree when missing.
func NewDiskStore(dir string) (*DiskStore, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create cache dir %q: %w", dir, err)
	}

	return &DiskStore{dir: dir}, nil
}

// ContentHash returns the lowercase hex SHA-256 of content.
func ContentHash(content []byte) string {
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// KeyFor builds a cache key from file metadata and versioning inputs.
//
// ModTime is normalized with Round(0) to strip monotonic clock readings so
// keys remain equal across process boundaries and gob round-trips.
func KeyFor(relativePath string, info os.FileInfo, parserVersion string, queryBytes []byte, contentHash string) Key {
	return Key{
		RelativePath:  relativePath,
		ModTime:       info.ModTime().Round(0),
		Size:          info.Size(),
		ParserVersion: parserVersion,
		QueryHash:     ContentHash(queryBytes),
		ContentHash:   contentHash,
	}
}

func (s *DiskStore) readEntry(k Key) (Entry, bool, error) {
	path := s.entryPath(k)
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return Entry{}, false, nil
		}
		return Entry{}, false, fmt.Errorf("open cache entry: %w", err)
	}
	defer f.Close()

	var e Entry
	if err := gob.NewDecoder(f).Decode(&e); err != nil {
		return Entry{}, false, fmt.Errorf("decode cache entry: %w", err)
	}

	normalizeSlices(&e.Result)
	return e, true, nil
}

// Get retrieves a cached parser.FileResult for key k.
func (s *DiskStore) Get(k Key) (parser.FileResult, bool, error) {
	e, ok, err := s.readEntry(k)
	if err != nil || !ok {
		return parser.FileResult{}, false, err
	}
	if !keysEqual(e.Key, k) {
		return parser.FileResult{}, false, nil
	}
	return e.Result, true, nil
}

// GetEntry retrieves the stored envelope for the slot identified by k's
// RelativePath and ParserVersion when its QueryHash matches k.QueryHash.
func (s *DiskStore) GetEntry(k Key) (Entry, bool, error) {
	e, ok, err := s.readEntry(k)
	if err != nil || !ok {
		return Entry{}, false, err
	}
	if e.Key.RelativePath != k.RelativePath ||
		e.Key.ParserVersion != k.ParserVersion ||
		e.Key.QueryHash != k.QueryHash {
		return Entry{}, false, nil
	}
	return e, true, nil
}

// Put writes result for key k via an atomic temp-file rename.
func (s *DiskStore) Put(k Key, result parser.FileResult) error {
	target := s.entryPath(k)
	tmp, err := os.CreateTemp(s.dir, "cache-*.gob.tmp")
	if err != nil {
		return fmt.Errorf("create temp cache file: %w", err)
	}

	tmpName := tmp.Name()
	cleanup := func() {
		_ = os.Remove(tmpName)
	}

	if err := gob.NewEncoder(tmp).Encode(Entry{Key: k, Result: result}); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("encode cache entry: %w", err)
	}

	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("close temp cache file: %w", err)
	}

	if err := os.Rename(tmpName, target); err != nil {
		cleanup()
		return fmt.Errorf("rename temp cache file: %w", err)
	}

	return nil
}

// entryPath computes the stable storage location for key k.
//
// The path is stable across ModTime/Size changes so Put overwrites in-place and
// stale detection remains an envelope key-comparison concern in Get.
func (s *DiskStore) entryPath(k Key) string {
	input := k.RelativePath + ":" + k.ParserVersion
	sum := sha256.Sum256([]byte(input))
	name := hex.EncodeToString(sum[:]) + ".gob"
	return filepath.Join(s.dir, name)
}

func keysEqual(a, b Key) bool {
	if a.RelativePath != b.RelativePath {
		return false
	}
	if !a.ModTime.Equal(b.ModTime) {
		return false
	}
	if a.Size != b.Size {
		return false
	}
	if a.ParserVersion != b.ParserVersion {
		return false
	}
	if a.QueryHash != b.QueryHash {
		return false
	}
	return a.ContentHash == b.ContentHash
}

func normalizeSlices(result *parser.FileResult) {
	v := reflect.ValueOf(result).Elem()
	tags := v.FieldByName("Tags")
	if tags.IsValid() && tags.Kind() == reflect.Slice && tags.IsNil() {
		tags.Set(reflect.MakeSlice(tags.Type(), 0, 0))
	}
}

var _ Store = (*DiskStore)(nil)
