package cache

import (
	"crypto/sha256"
	"encoding/gob"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"sync"
	"time"

	"github.com/alecnm/struktura/pkg/parser"
)

// DefaultParserVersion is the canonical parser schema version used in cache
// keys. Bumping this value invalidates all existing cache entries globally.
const DefaultParserVersion = "v6"

// DefaultMaxBytes is the default disk cache cap used by NewDiskStoreLimited
// callers that do not choose an explicit limit (512 MiB).
const DefaultMaxBytes int64 = 512 << 20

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
	dir        string
	maxBytes   int64
	totalBytes int64
	mu         sync.Mutex
}

// NewDiskStore creates a disk-backed store rooted at dir with no byte cap.
//
// It creates the full directory tree when missing.
func NewDiskStore(dir string) (*DiskStore, error) {
	return NewDiskStoreLimited(dir, 0)
}

// NewDiskStoreLimited creates a disk-backed store with an approximate total
// size cap in bytes. Oldest entries (by modification time) are evicted after
// each Put when the cap is exceeded. A non-positive limit disables pruning.
func NewDiskStoreLimited(dir string, maxBytes int64) (*DiskStore, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create cache dir %q: %w", dir, err)
	}
	if maxBytes < 0 {
		maxBytes = 0
	}
	store := &DiskStore{dir: dir, maxBytes: maxBytes}
	if maxBytes > 0 {
		store.totalBytes = directoryGobBytes(dir)
	}
	return store, nil
}

func directoryGobBytes(dir string) int64 {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0
	}
	var total int64
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".gob" {
			continue
		}
		if info, infoErr := entry.Info(); infoErr == nil {
			total += info.Size()
		}
	}
	return total
}

// MaxBytes returns the configured byte cap (0 means unlimited).
func (s *DiskStore) MaxBytes() int64 {
	if s == nil {
		return 0
	}
	return s.maxBytes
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
	s.mu.Lock()
	defer s.mu.Unlock()

	target := s.entryPath(k)
	oldSize := int64(0)
	if info, statErr := os.Stat(target); statErr == nil {
		oldSize = info.Size()
	}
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
	if info, statErr := os.Stat(target); statErr == nil {
		s.totalBytes += info.Size() - oldSize
		if s.totalBytes < 0 {
			s.totalBytes = 0
		}
	}
	if s.maxBytes > 0 && s.totalBytes > s.maxBytes {
		s.pruneLocked()
	}
	return nil
}

func (s *DiskStore) pruneLocked() {
	if s == nil || s.maxBytes <= 0 {
		return
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	type candidate struct {
		name    string
		size    int64
		modTime time.Time
	}
	files := make([]candidate, 0, len(entries))
	total := int64(0)
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".gob" {
			continue
		}
		info, infoErr := entry.Info()
		if infoErr != nil {
			continue
		}
		files = append(files, candidate{name: entry.Name(), size: info.Size(), modTime: info.ModTime()})
		total += info.Size()
	}
	if total <= s.maxBytes {
		s.totalBytes = total
		return
	}
	sort.Slice(files, func(i, j int) bool {
		if !files[i].modTime.Equal(files[j].modTime) {
			return files[i].modTime.Before(files[j].modTime)
		}
		return files[i].name < files[j].name
	})
	for _, file := range files {
		if total <= s.maxBytes {
			break
		}
		if removeErr := os.Remove(filepath.Join(s.dir, file.name)); removeErr == nil {
			total -= file.size
		}
	}
	s.totalBytes = total
}

// GetEntries reads many cache entries concurrently and returns hits keyed by
// RelativePath plus per-path errors. Cold misses are omitted from both maps.
func (s *DiskStore) GetEntries(keys []Key) (map[string]Entry, map[string]error) {
	hits := make(map[string]Entry)
	errs := make(map[string]error)
	if s == nil || len(keys) == 0 {
		return hits, errs
	}
	workers := runtime.GOMAXPROCS(0)
	if workers > len(keys) {
		workers = len(keys)
	}
	if workers < 1 {
		workers = 1
	}
	type result struct {
		path  string
		entry Entry
		hit   bool
		err   error
	}
	jobs := make(chan Key)
	results := make(chan result, len(keys))
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for key := range jobs {
				entry, hit, err := s.GetEntry(key)
				results <- result{path: key.RelativePath, entry: entry, hit: hit, err: err}
			}
		}()
	}
	for _, key := range keys {
		jobs <- key
	}
	close(jobs)
	wg.Wait()
	close(results)
	for res := range results {
		if res.err != nil {
			errs[res.path] = res.err
			continue
		}
		if res.hit {
			hits[res.path] = res.entry
		}
	}
	return hits, errs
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
