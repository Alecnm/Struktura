package cache_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"sync"
	"testing"
	"time"

	"github.com/alecnm/struktura/pkg/cache"
	"github.com/alecnm/struktura/pkg/languages"
	"github.com/alecnm/struktura/pkg/model"
	"github.com/alecnm/struktura/pkg/parser"
)

func TestDiskStoreBehavior(t *testing.T) {
	t.Parallel()

	t.Run("ColdMiss", func(t *testing.T) {
		store := mustStore(t)
		k := makeKey("pkg/a.go", time.Unix(1700000000, 0), 10, cache.DefaultParserVersion, "q1")

		got, ok, err := store.Get(k)
		if err != nil {
			t.Fatalf("Get returned error: %v", err)
		}
		if ok {
			t.Fatalf("Get hit = true, want false")
		}
		if !isZeroResult(got) {
			t.Fatalf("Get result got %#v, want zero value", got)
		}
	})

	t.Run("WarmHit", func(t *testing.T) {
		store := mustStore(t)
		k := makeKey("pkg/b.go", time.Unix(1700000001, 0), 20, cache.DefaultParserVersion, "q2")
		want := makeResult(
			"pkg/b.go",
			languages.LanguageGo,
			[]model.Tag{{Kind: model.KindDef, Symbol: "main", Line: 3, Column: 6}, {Kind: model.KindRef, Symbol: "helper", Line: 5, Column: 2}},
			nil,
		)

		if err := store.Put(k, want); err != nil {
			t.Fatalf("Put returned error: %v", err)
		}

		got, ok, err := store.Get(k)
		if err != nil {
			t.Fatalf("Get returned error: %v", err)
		}
		if !ok {
			t.Fatalf("Get hit = false, want true")
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Get result mismatch\n got: %#v\nwant: %#v", got, want)
		}
	})

	t.Run("StaleKeyMisses", func(t *testing.T) {
		store := mustStore(t)
		base := makeKey("pkg/c.go", time.Unix(1700000010, 0), 100, "v1", "qh-base")
		if err := store.Put(base, makeResult("pkg/c.go", languages.LanguageGo, nil, nil)); err != nil {
			t.Fatalf("Put returned error: %v", err)
		}

		tests := []struct {
			name string
			key  cache.Key
		}{
			{name: "ModTime", key: makeKey(base.RelativePath, base.ModTime.Add(time.Second), base.Size, base.ParserVersion, base.QueryHash)},
			{name: "Size", key: makeKey(base.RelativePath, base.ModTime, base.Size+1, base.ParserVersion, base.QueryHash)},
			{name: "ParserVersion", key: makeKey(base.RelativePath, base.ModTime, base.Size, "v2", base.QueryHash)},
			{name: "QueryHash", key: makeKey(base.RelativePath, base.ModTime, base.Size, base.ParserVersion, "qh-other")},
			{name: "ContentHash", key: func() cache.Key {
				k := makeKey(base.RelativePath, base.ModTime, base.Size, base.ParserVersion, base.QueryHash)
				k.ContentHash = "other-content-hash"
				return k
			}()},
		}

		for _, tc := range tests {
			tc := tc
			t.Run(tc.name, func(t *testing.T) {
				got, ok, err := store.Get(tc.key)
				if err != nil {
					t.Fatalf("Get returned error: %v", err)
				}
				if ok {
					t.Fatalf("Get hit = true, want false")
				}
				if !isZeroResult(got) {
					t.Fatalf("Get result got %#v, want zero value", got)
				}
			})
		}
	})

	t.Run("StaleEntryDoesNotCorruptSubsequentValidLookup", func(t *testing.T) {
		store := mustStore(t)
		k1 := makeKey("pkg/d.go", time.Unix(1700000020, 0), 200, "v1", "qh")
		k2 := makeKey("pkg/d.go", time.Unix(1700000030, 0), 210, "v1", "qh")
		r1 := makeResult("pkg/d.go", languages.LanguageGo, []model.Tag{{Kind: model.KindDef, Symbol: "old", Line: 1, Column: 1}}, nil)
		r2 := makeResult("pkg/d.go", languages.LanguageGo, []model.Tag{{Kind: model.KindDef, Symbol: "new", Line: 2, Column: 2}}, nil)

		if err := store.Put(k1, r1); err != nil {
			t.Fatalf("Put(k1) returned error: %v", err)
		}
		if err := store.Put(k2, r2); err != nil {
			t.Fatalf("Put(k2) returned error: %v", err)
		}

		got, ok, err := store.Get(k2)
		if err != nil {
			t.Fatalf("Get returned error: %v", err)
		}
		if !ok {
			t.Fatalf("Get hit = false, want true")
		}
		if !reflect.DeepEqual(got, r2) {
			t.Fatalf("Get result mismatch\n got: %#v\nwant: %#v", got, r2)
		}
	})

	t.Run("PutOverwritesExistingEntry", func(t *testing.T) {
		store := mustStore(t)
		k := makeKey("pkg/e.go", time.Unix(1700000040, 0), 300, "v1", "qh")
		r1 := makeResult("pkg/e.go", languages.LanguageGo, []model.Tag{{Kind: model.KindDef, Symbol: "v1", Line: 1, Column: 1}}, nil)
		r2 := makeResult("pkg/e.go", languages.LanguageGo, []model.Tag{{Kind: model.KindDef, Symbol: "v2", Line: 1, Column: 1}}, nil)

		if err := store.Put(k, r1); err != nil {
			t.Fatalf("Put(r1) returned error: %v", err)
		}
		if err := store.Put(k, r2); err != nil {
			t.Fatalf("Put(r2) returned error: %v", err)
		}

		got, ok, err := store.Get(k)
		if err != nil {
			t.Fatalf("Get returned error: %v", err)
		}
		if !ok {
			t.Fatalf("Get hit = false, want true")
		}
		if !reflect.DeepEqual(got, r2) {
			t.Fatalf("Get result mismatch\n got: %#v\nwant: %#v", got, r2)
		}
	})

	t.Run("SerializationRoundTrip", func(t *testing.T) {
		store := mustStore(t)
		k := makeKey("pkg/f.go", time.Unix(1700000050, 0), 400, "v1", "qh")
		want := makeResult(
			"pkg/f.go",
			languages.LanguageGo,
			[]model.Tag{
				{Kind: model.KindDef, Symbol: "alpha", Line: 10, Column: 2},
				{Kind: model.KindRef, Symbol: "beta", Line: 20, Column: 4},
			},
			[]string{"warn1"},
		)

		if err := store.Put(k, want); err != nil {
			t.Fatalf("Put returned error: %v", err)
		}

		got, ok, err := store.Get(k)
		if err != nil {
			t.Fatalf("Get returned error: %v", err)
		}
		if !ok {
			t.Fatalf("Get hit = false, want true")
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("Get result mismatch\n got: %#v\nwant: %#v", got, want)
		}
	})

	t.Run("EmptyTagsRoundTrip", func(t *testing.T) {
		store := mustStore(t)
		k := makeKey("pkg/g.go", time.Unix(1700000060, 0), 500, "v1", "qh")
		input := makeResult("pkg/g.go", languages.LanguageGo, []model.Tag{}, nil)

		if err := store.Put(k, input); err != nil {
			t.Fatalf("Put returned error: %v", err)
		}

		got, ok, err := store.Get(k)
		if err != nil {
			t.Fatalf("Get returned error: %v", err)
		}
		if !ok {
			t.Fatalf("Get hit = false, want true")
		}
		if len(got.Tags) != 0 {
			t.Fatalf("len(Tags) = %d, want 0", len(got.Tags))
		}
		if got.Tags == nil {
			t.Fatalf("Tags is nil, want non-nil empty slice")
		}
	})

	t.Run("ReportErrorsRoundTrip", func(t *testing.T) {
		store := mustStore(t)
		k := makeKey("pkg/h.go", time.Unix(1700000070, 0), 600, "v1", "qh")
		input := makeResult("pkg/h.go", languages.LanguageGo, nil, []string{"e1", "e2"})

		if err := store.Put(k, input); err != nil {
			t.Fatalf("Put returned error: %v", err)
		}

		got, ok, err := store.Get(k)
		if err != nil {
			t.Fatalf("Get returned error: %v", err)
		}
		if !ok {
			t.Fatalf("Get hit = false, want true")
		}
		if !reflect.DeepEqual(got.Report.Errors, []string{"e1", "e2"}) {
			t.Fatalf("Report.Errors mismatch\n got: %#v\nwant: %#v", got.Report.Errors, []string{"e1", "e2"})
		}
	})

	t.Run("TagOrderPreserved", func(t *testing.T) {
		store := mustStore(t)
		k := makeKey("pkg/i.go", time.Unix(1700000080, 0), 700, "v1", "qh")
		wantTags := []model.Tag{
			{Kind: model.KindDef, Symbol: "t1", Line: 3, Column: 1},
			{Kind: model.KindRef, Symbol: "t2", Line: 4, Column: 1},
			{Kind: model.KindDef, Symbol: "t3", Line: 5, Column: 1},
		}
		input := makeResult("pkg/i.go", languages.LanguageGo, wantTags, nil)

		if err := store.Put(k, input); err != nil {
			t.Fatalf("Put returned error: %v", err)
		}

		got, ok, err := store.Get(k)
		if err != nil {
			t.Fatalf("Get returned error: %v", err)
		}
		if !ok {
			t.Fatalf("Get hit = false, want true")
		}
		if !reflect.DeepEqual(got.Tags, wantTags) {
			t.Fatalf("Tags order mismatch\n got: %#v\nwant: %#v", got.Tags, wantTags)
		}
	})

	t.Run("CacheFilesLandInConfiguredDirectoryAndFilenameIsStable", func(t *testing.T) {
		dir := t.TempDir()
		store, err := cache.NewDiskStore(dir)
		if err != nil {
			t.Fatalf("NewDiskStore returned error: %v", err)
		}

		k := makeKey("pkg/j.go", time.Unix(1700000090, 0), 800, "v1", "qh")
		r1 := makeResult("pkg/j.go", languages.LanguageGo, []model.Tag{{Kind: model.KindDef, Symbol: "one", Line: 1, Column: 1}}, nil)
		r2 := makeResult("pkg/j.go", languages.LanguageGo, []model.Tag{{Kind: model.KindDef, Symbol: "two", Line: 2, Column: 1}}, nil)

		if err := store.Put(k, r1); err != nil {
			t.Fatalf("Put(r1) returned error: %v", err)
		}

		firstFiles := mustGobFiles(t, dir)
		if len(firstFiles) == 0 {
			t.Fatalf("expected at least one .gob file after first Put")
		}

		if err := store.Put(k, r2); err != nil {
			t.Fatalf("Put(r2) returned error: %v", err)
		}

		secondFiles := mustGobFiles(t, dir)
		if len(secondFiles) != len(firstFiles) {
			t.Fatalf(".gob file count changed after overwrite: first=%d second=%d", len(firstFiles), len(secondFiles))
		}

		if !reflect.DeepEqual(firstFiles, secondFiles) {
			t.Fatalf(".gob filename set changed across overwrite\n first: %#v\nsecond: %#v", firstFiles, secondFiles)
		}
	})

	t.Run("CorruptEntryReturnsError", func(t *testing.T) {
		dir := t.TempDir()
		store, err := cache.NewDiskStore(dir)
		if err != nil {
			t.Fatalf("NewDiskStore returned error: %v", err)
		}

		k := makeKey("pkg/k.go", time.Unix(1700000100, 0), 900, "v1", "qh")
		path := expectedEntryPath(dir, k)
		if err := os.WriteFile(path, []byte("not gob"), 0o644); err != nil {
			t.Fatalf("WriteFile returned error: %v", err)
		}

		got, ok, err := store.Get(k)
		if err == nil {
			t.Fatalf("Get error = nil, want non-nil")
		}
		if ok {
			t.Fatalf("Get hit = true, want false")
		}
		if !isZeroResult(got) {
			t.Fatalf("Get result got %#v, want zero value", got)
		}
	})

	t.Run("NewDiskStoreCreatesMissingDirectory", func(t *testing.T) {
		base := t.TempDir()
		dir := filepath.Join(base, "nested", "cache", "dir")

		store, err := cache.NewDiskStore(dir)
		if err != nil {
			t.Fatalf("NewDiskStore returned error: %v", err)
		}
		if store == nil {
			t.Fatalf("NewDiskStore returned nil store")
		}

		info, err := os.Stat(dir)
		if err != nil {
			t.Fatalf("Stat returned error: %v", err)
		}
		if !info.IsDir() {
			t.Fatalf("path %q is not a directory", dir)
		}
	})

	t.Run("NewDiskStorePermissionFailure", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("permission semantics differ on Windows")
		}
		if os.Geteuid() == 0 {
			t.Skip("cannot reliably assert permission failure as root")
		}

		parent := filepath.Join(t.TempDir(), "readonly")
		if err := os.Mkdir(parent, 0o555); err != nil {
			t.Fatalf("Mkdir readonly parent returned error: %v", err)
		}

		store, err := cache.NewDiskStore(filepath.Join(parent, "child"))
		if err == nil {
			t.Fatalf("NewDiskStore error = nil, want non-nil")
		}
		if store != nil {
			t.Fatalf("NewDiskStore returned non-nil store on permission failure")
		}
	})
}

func TestKeyFor(t *testing.T) {
	t.Parallel()

	t.Run("FieldCorrectness", func(t *testing.T) {
		dir := t.TempDir()
		path := filepath.Join(dir, "sample.go")
		contents := []byte("package main\nfunc main() {}\n")
		if err := os.WriteFile(path, contents, 0o644); err != nil {
			t.Fatalf("WriteFile returned error: %v", err)
		}

		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("Stat returned error: %v", err)
		}

		relativePath := "pkg/sample.go"
		parserVersion := "v9"
		queryBytes := []byte("(identifier) @name.definition")
		contentHash := "content-hash-abc"
		k := cache.KeyFor(relativePath, info, parserVersion, queryBytes, contentHash)

		sum := sha256.Sum256(queryBytes)
		wantHash := hex.EncodeToString(sum[:])

		if !k.ModTime.Equal(info.ModTime().Round(0)) {
			t.Fatalf("ModTime mismatch: got=%v want=%v", k.ModTime, info.ModTime().Round(0))
		}
		if k.Size != info.Size() {
			t.Fatalf("Size mismatch: got=%d want=%d", k.Size, info.Size())
		}
		if k.ParserVersion != parserVersion {
			t.Fatalf("ParserVersion mismatch: got=%q want=%q", k.ParserVersion, parserVersion)
		}
		if k.QueryHash != wantHash {
			t.Fatalf("QueryHash mismatch: got=%q want=%q", k.QueryHash, wantHash)
		}
		if k.ContentHash != contentHash {
			t.Fatalf("ContentHash mismatch: got=%q want=%q", k.ContentHash, contentHash)
		}
		if k.RelativePath != relativePath {
			t.Fatalf("RelativePath mismatch: got=%q want=%q", k.RelativePath, relativePath)
		}
	})

	t.Run("EmptyQueryBytesHasStableHash", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "empty.go")
		if err := os.WriteFile(path, []byte("package main\n"), 0o644); err != nil {
			t.Fatalf("WriteFile returned error: %v", err)
		}

		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("Stat returned error: %v", err)
		}

		k := cache.KeyFor("pkg/empty.go", info, "v1", []byte{}, "")
		const want = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
		if k.QueryHash != want {
			t.Fatalf("QueryHash mismatch: got=%q want=%q", k.QueryHash, want)
		}
	})

	t.Run("Deterministic", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "det.go")
		if err := os.WriteFile(path, []byte("package main\n"), 0o644); err != nil {
			t.Fatalf("WriteFile returned error: %v", err)
		}

		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("Stat returned error: %v", err)
		}

		k1 := cache.KeyFor("pkg/det.go", info, "v1", []byte("query"), "content")
		k2 := cache.KeyFor("pkg/det.go", info, "v1", []byte("query"), "content")
		if !reflect.DeepEqual(k1, k2) {
			t.Fatalf("KeyFor not deterministic\n k1: %#v\n k2: %#v", k1, k2)
		}
	})
}

func TestDefaultParserVersionAccessible(t *testing.T) {
	t.Parallel()
	if cache.DefaultParserVersion != "v6" {
		t.Fatalf("DefaultParserVersion = %q, want %q", cache.DefaultParserVersion, "v6")
	}
}

func TestContentHash(t *testing.T) {
	t.Parallel()

	const wantEmpty = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	if got := cache.ContentHash(nil); got != wantEmpty {
		t.Fatalf("ContentHash(nil) = %q, want %q", got, wantEmpty)
	}
	if got := cache.ContentHash([]byte("abc")); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("ContentHash(abc) = %q, want known SHA-256", got)
	}
}

func TestDiskStoreGetEntry(t *testing.T) {
	t.Parallel()

	store := mustStore(t)
	storedKey := makeKey("pkg/entry.go", time.Unix(1700005000, 0), 100, "v2", "qh-entry")
	storedResult := makeResult("pkg/entry.go", languages.LanguageGo, []model.Tag{{Kind: model.KindDef, Symbol: "Entry", Line: 1, Column: 1}}, nil)
	if err := store.Put(storedKey, storedResult); err != nil {
		t.Fatalf("Put returned error: %v", err)
	}

	t.Run("ReturnsStoredEnvelopeOnMetadataMismatch", func(t *testing.T) {
		probe := storedKey
		probe.ModTime = storedKey.ModTime.Add(time.Minute)
		probe.Size = storedKey.Size + 10
		probe.ContentHash = "new-content"

		got, ok, err := store.GetEntry(probe)
		if err != nil {
			t.Fatalf("GetEntry returned error: %v", err)
		}
		if !ok {
			t.Fatalf("GetEntry hit = false, want true")
		}
		if !reflect.DeepEqual(got.Key, storedKey) {
			t.Fatalf("stored key mismatch\n got: %#v\nwant: %#v", got.Key, storedKey)
		}
		if !reflect.DeepEqual(got.Result, storedResult) {
			t.Fatalf("stored result mismatch\n got: %#v\nwant: %#v", got.Result, storedResult)
		}
	})

	t.Run("MissesWhenQueryHashDiffers", func(t *testing.T) {
		probe := storedKey
		probe.QueryHash = "other-query"
		got, ok, err := store.GetEntry(probe)
		if err != nil {
			t.Fatalf("GetEntry returned error: %v", err)
		}
		if ok {
			t.Fatalf("GetEntry hit = true, want false")
		}
		if !reflect.DeepEqual(got, cache.Entry{}) {
			t.Fatalf("GetEntry result got %#v, want zero value", got)
		}
	})

	t.Run("ColdMiss", func(t *testing.T) {
		probe := makeKey("pkg/missing.go", time.Unix(1700006000, 0), 1, "v2", "qh-missing")
		got, ok, err := store.GetEntry(probe)
		if err != nil {
			t.Fatalf("GetEntry returned error: %v", err)
		}
		if ok {
			t.Fatalf("GetEntry hit = true, want false")
		}
		if !reflect.DeepEqual(got, cache.Entry{}) {
			t.Fatalf("GetEntry result got %#v, want zero value", got)
		}
	})
}

func TestConcurrentPutsDistinctKeys(t *testing.T) {
	t.Parallel()

	store := mustStore(t)
	const n = 20

	var wg sync.WaitGroup
	wg.Add(n)

	errCh := make(chan error, n)
	for i := range n {
		i := i
		go func() {
			defer wg.Done()
			k := makeKey(filepath.Join("pkg", "put", "file-"+itoa(i)+".go"), time.Unix(1700001000+int64(i), 0), int64(100+i), "v1", "qh-"+itoa(i))
			r := makeResult(k.RelativePath, languages.LanguageGo, []model.Tag{{Kind: model.KindDef, Symbol: "f" + itoa(i), Line: i + 1, Column: 1}}, nil)
			if err := store.Put(k, r); err != nil {
				errCh <- err
			}
		}()
	}

	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatalf("Put returned error: %v", err)
	}
}

func TestConcurrentGetsDistinctKeys(t *testing.T) {
	t.Parallel()

	store := mustStore(t)
	const n = 20

	keys := make([]cache.Key, 0, n)
	want := make(map[string]parser.FileResult, n)
	for i := range n {
		k := makeKey(filepath.Join("pkg", "get", "file-"+itoa(i)+".go"), time.Unix(1700002000+int64(i), 0), int64(200+i), "v1", "qh-"+itoa(i))
		r := makeResult(k.RelativePath, languages.LanguageGo, []model.Tag{{Kind: model.KindRef, Symbol: "g" + itoa(i), Line: i + 1, Column: 2}}, nil)
		if err := store.Put(k, r); err != nil {
			t.Fatalf("Put seed %d returned error: %v", i, err)
		}
		keys = append(keys, k)
		want[k.RelativePath] = r
	}

	var wg sync.WaitGroup
	wg.Add(n)
	errCh := make(chan error, n)

	for _, k := range keys {
		k := k
		go func() {
			defer wg.Done()
			got, ok, err := store.Get(k)
			if err != nil {
				errCh <- err
				return
			}
			if !ok {
				errCh <- errString("Get hit = false, want true")
				return
			}
			if !reflect.DeepEqual(got, want[k.RelativePath]) {
				errCh <- errString("Get result mismatch for " + k.RelativePath)
			}
		}()
	}

	wg.Wait()
	close(errCh)

	for err := range errCh {
		t.Fatalf("Concurrent Get failure: %v", err)
	}
}

func mustStore(t *testing.T) *cache.DiskStore {
	t.Helper()
	store, err := cache.NewDiskStore(t.TempDir())
	if err != nil {
		t.Fatalf("NewDiskStore returned error: %v", err)
	}
	return store
}

func isZeroResult(r parser.FileResult) bool {
	return reflect.DeepEqual(r, parser.FileResult{})
}

func makeResult(path string, lang languages.Language, tags []model.Tag, errs []string) parser.FileResult {
	return parser.FileResult{
		Path:     path,
		Language: lang,
		Tags:     tags,
		Report: model.FileReport{
			Path:     path,
			DefCount: countKind(tags, model.KindDef),
			RefCount: countKind(tags, model.KindRef),
			Errors:   errs,
		},
	}
}

func countKind(tags []model.Tag, kind model.TagKind) int {
	n := 0
	for _, tag := range tags {
		if tag.Kind == kind {
			n++
		}
	}
	return n
}

func makeKey(relativePath string, modTime time.Time, size int64, parserVersion string, queryHash string) cache.Key {
	return cache.Key{
		RelativePath:  relativePath,
		ModTime:       modTime.Round(0),
		Size:          size,
		ParserVersion: parserVersion,
		QueryHash:     queryHash,
		ContentHash:   "content:" + relativePath,
	}
}

func expectedEntryPath(dir string, k cache.Key) string {
	input := k.RelativePath + ":" + k.ParserVersion
	sum := sha256.Sum256([]byte(input))
	return filepath.Join(dir, hex.EncodeToString(sum[:])+".gob")
}

func mustGobFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir returned error: %v", err)
	}

	files := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		if filepath.Ext(entry.Name()) == ".gob" {
			files = append(files, entry.Name())
		}
	}
	sort.Strings(files)
	return files
}

type errString string

func (e errString) Error() string { return string(e) }

func itoa(v int) string {
	return fmtInt(v)
}

func fmtInt(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	buf := [20]byte{}
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + (v % 10))
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

var _ cache.Store = (*cache.DiskStore)(nil)

func TestDiskStoreLimitEvictsOldestEntries(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	store, err := cache.NewDiskStoreLimited(dir, 900)
	if err != nil {
		t.Fatalf("NewDiskStoreLimited returned error: %v", err)
	}
	if store.MaxBytes() != 900 {
		t.Fatalf("MaxBytes = %d, want 900", store.MaxBytes())
	}
	keys := make([]cache.Key, 0, 6)
	for i := 0; i < 6; i++ {
		key := makeKey("pkg/file"+string(rune('a'+i))+".go", time.Unix(1700000000+int64(i), 0), int64(100+i), cache.DefaultParserVersion, "q")
		result := makeResult(key.RelativePath, languages.LanguageGo, []model.Tag{{Kind: model.KindDef, Symbol: "Symbol" + string(rune('A'+i)), Line: i + 1, Column: 1}}, nil)
		if err := store.Put(key, result); err != nil {
			t.Fatalf("Put(%d) returned error: %v", i, err)
		}
		keys = append(keys, key)
		time.Sleep(5 * time.Millisecond)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	total := int64(0)
	for _, entry := range entries {
		info, infoErr := entry.Info()
		if infoErr != nil {
			continue
		}
		total += info.Size()
	}
	if total > 900 {
		t.Fatalf("cache dir total bytes = %d, want <= 900", total)
	}
	hits := 0
	for _, key := range keys {
		if _, ok, getErr := store.Get(key); getErr != nil {
			t.Fatalf("Get: %v", getErr)
		} else if ok {
			hits++
		}
	}
	if hits == len(keys) || hits == 0 {
		t.Fatalf("hits = %d of %d, expected partial eviction", hits, len(keys))
	}
}

func TestDiskStoreGetEntriesBatch(t *testing.T) {
	t.Parallel()

	store := mustStore(t)
	keys := make([]cache.Key, 0, 3)
	for i, rel := range []string{"pkg/a.go", "pkg/b.go", "pkg/c.go"} {
		key := makeKey(rel, time.Unix(1700000100+int64(i), 0), int64(10+i), cache.DefaultParserVersion, "q")
		if err := store.Put(key, makeResult(rel, languages.LanguageGo, []model.Tag{{Kind: model.KindDef, Symbol: "S" + string(rune('A'+i)), Line: 1, Column: 1}}, nil)); err != nil {
			t.Fatalf("Put %s: %v", rel, err)
		}
		keys = append(keys, key)
	}
	miss := makeKey("pkg/missing.go", time.Unix(1700000200, 0), 1, cache.DefaultParserVersion, "q")
	hits, errs := store.GetEntries(append(keys, miss))
	if len(errs) != 0 {
		t.Fatalf("GetEntries errors: %v", errs)
	}
	if len(hits) != 3 {
		t.Fatalf("GetEntries hits = %d, want 3", len(hits))
	}
	for _, key := range keys {
		if _, ok := hits[key.RelativePath]; !ok {
			t.Fatalf("missing batch hit for %s", key.RelativePath)
		}
	}
}
