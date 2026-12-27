package repomap

import (
	"crypto/sha256"
	"encoding/gob"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/alecnm/struktura/pkg/cache"
	"github.com/alecnm/struktura/pkg/graph"
	"github.com/alecnm/struktura/pkg/parser"
)

const indexSnapshotVersion = "v3"

type snapshotConfig struct {
	Root             string
	MaxFileSize      int64
	IgnoreDirs       []string
	QueryOverrideDir string
	DetailedWarnings bool
	PrecisionHash    string
}

type indexSnapshotFile struct {
	RelativePath string
	RealPath     string
	Size         int64
	ModTime      time.Time
	ContentHash  string
	Result       parser.FileResult
}

type neighborhoodSnapshotData struct {
	Graph     graph.Graph
	RefLines  map[string]map[string][]int
	DefRanges map[string]map[string][2]int
}

type indexSnapshot struct {
	Version          string
	ParserVersion    string
	Root             string
	MaxFileSize      int64
	IgnoreDirs       []string
	QueryOverrideDir string
	DetailedWarnings bool
	PrecisionHash    string
	Files            []indexSnapshotFile
	FileOrder        []string
	Warnings         []string
	Snapshot         neighborhoodSnapshotData
	SearchIndex      *searchIndex
	SavedAt          time.Time
}

type indexSnapshotStore struct {
	path string
}

func newIndexSnapshotStore(cacheDir string, cfg snapshotConfig) *indexSnapshotStore {
	hash := snapshotKey(cfg)
	path := filepath.Join(cacheDir, "index-snapshots", hash+".gob")
	return &indexSnapshotStore{path: path}
}

func snapshotKey(cfg snapshotConfig) string {
	ignoreDirs := sortedIgnoreDirs(cfg.IgnoreDirs)
	h := sha256.New()
	parts := []string{
		indexSnapshotVersion,
		cache.DefaultParserVersion,
		cfg.Root,
		strconv.FormatInt(cfg.MaxFileSize, 10),
		strings.Join(ignoreDirs, "\x00"),
		cfg.QueryOverrideDir,
		strconv.FormatBool(cfg.DetailedWarnings),
		cfg.PrecisionHash,
	}
	for _, part := range parts {
		_, _ = h.Write([]byte(part))
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func sortedIgnoreDirs(ignoreDirs []string) []string {
	if len(ignoreDirs) == 0 {
		return nil
	}
	out := slices.Clone(ignoreDirs)
	slices.Sort(out)
	return out
}

func (s *indexSnapshotStore) Load(cfg snapshotConfig) (indexSnapshot, bool, error) {
	f, err := os.Open(s.path)
	if err != nil {
		if os.IsNotExist(err) {
			return indexSnapshot{}, false, nil
		}
		return indexSnapshot{}, false, fmt.Errorf("open index snapshot: %w", err)
	}
	defer f.Close()

	var snap indexSnapshot
	if err := gob.NewDecoder(f).Decode(&snap); err != nil {
		return indexSnapshot{}, false, fmt.Errorf("decode index snapshot: %w", err)
	}
	if !snapshotMatches(snap, cfg) {
		return indexSnapshot{}, false, nil
	}
	return snap, true, nil
}

func snapshotMatches(snap indexSnapshot, cfg snapshotConfig) bool {
	return snap.Version == indexSnapshotVersion &&
		snap.ParserVersion == cache.DefaultParserVersion &&
		snap.Root == cfg.Root &&
		snap.MaxFileSize == cfg.MaxFileSize &&
		slices.Equal(sortedIgnoreDirs(snap.IgnoreDirs), sortedIgnoreDirs(cfg.IgnoreDirs)) &&
		snap.QueryOverrideDir == cfg.QueryOverrideDir &&
		snap.DetailedWarnings == cfg.DetailedWarnings &&
		snap.PrecisionHash == cfg.PrecisionHash
}

func (s *indexSnapshotStore) Save(snap indexSnapshot) error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create index snapshot dir: %w", err)
	}
	tmp, err := os.CreateTemp(dir, "snapshot-*.gob.tmp")
	if err != nil {
		return fmt.Errorf("create temp index snapshot: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = os.Remove(tmpName)
	}

	if err := gob.NewEncoder(tmp).Encode(snap); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("encode index snapshot: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("close temp index snapshot: %w", err)
	}
	if err := os.Rename(tmpName, s.path); err != nil {
		cleanup()
		return fmt.Errorf("rename index snapshot: %w", err)
	}
	return nil
}

func (idx *Index) loadPersistentSnapshotLocked() {
	if idx.snapshots == nil || idx.snapshotAttempted {
		return
	}
	idx.snapshotAttempted = true

	snap, ok, err := idx.snapshots.Load(idx.snapshotConfig)
	if err != nil {
		idx.snapshotLoadWarning = fmt.Sprintf("snapshot load: %v", err)
		return
	}
	if !ok {
		return
	}

	byPath := make(map[string]indexSnapshotFile, len(snap.Files))
	for _, file := range snap.Files {
		byPath[file.RelativePath] = file
	}
	order := snap.FileOrder
	if len(order) != len(snap.Files) {
		order = make([]string, 0, len(snap.Files))
		for _, file := range snap.Files {
			order = append(order, file.RelativePath)
		}
	}

	files := make(map[string]*indexedFile, len(order))
	results := make([]parser.FileResult, 0, len(order))
	for _, relPath := range order {
		file, exists := byPath[relPath]
		if !exists {
			continue
		}
		entry := &indexedFile{
			realPath:    file.RealPath,
			size:        file.Size,
			modTime:     file.ModTime,
			contentHash: file.ContentHash,
			result:      file.Result,
		}
		files[relPath] = entry
		results = append(results, entry.result)
	}

	idx.files = files
	idx.warnings = slices.Clone(snap.Warnings)
	if idx.warnings == nil {
		idx.warnings = []string{}
	}
	idx.lastRefresh = snap.SavedAt
	idx.snapshot = &neighborhoodSnapshot{
		results:        results,
		graph:          snap.Snapshot.Graph,
		refLines:       snap.Snapshot.RefLines,
		defRanges:      snap.Snapshot.DefRanges,
		precisionEdges: idx.precisionEdges,
		exact:          buildExactEdgeMap(idx.precisionEdges),
	}
	idx.searchCache = snap.SearchIndex
}

func (idx *Index) buildIndexSnapshotLocked(results []parser.FileResult, warnings []string) indexSnapshot {
	snapWarnings := make([]string, 0, len(warnings))
	for _, warning := range warnings {
		if strings.HasPrefix(warning, "snapshot load: ") {
			continue
		}
		snapWarnings = append(snapWarnings, warning)
	}
	snap := indexSnapshot{
		Version:          indexSnapshotVersion,
		ParserVersion:    cache.DefaultParserVersion,
		Root:             idx.snapshotConfig.Root,
		MaxFileSize:      idx.snapshotConfig.MaxFileSize,
		IgnoreDirs:       slices.Clone(idx.snapshotConfig.IgnoreDirs),
		QueryOverrideDir: idx.snapshotConfig.QueryOverrideDir,
		DetailedWarnings: idx.snapshotConfig.DetailedWarnings,
		PrecisionHash:    idx.snapshotConfig.PrecisionHash,
		FileOrder:        make([]string, 0, len(results)),
		Files:            make([]indexSnapshotFile, 0, len(results)),
		Warnings:         snapWarnings,
		SearchIndex:      buildSearchIndex(results),
		SavedAt:          idx.now(),
	}
	for _, result := range results {
		file := idx.files[result.Path]
		if file == nil {
			continue
		}
		snap.FileOrder = append(snap.FileOrder, result.Path)
		snap.Files = append(snap.Files, indexSnapshotFile{
			RelativePath: result.Path,
			RealPath:     file.realPath,
			Size:         file.size,
			ModTime:      file.modTime,
			ContentHash:  file.contentHash,
			Result:       file.result,
		})
	}
	if idx.snapshot != nil {
		snap.Snapshot = neighborhoodSnapshotData{
			Graph:     idx.snapshot.graph,
			RefLines:  idx.snapshot.refLines,
			DefRanges: idx.snapshot.defRanges,
		}
	}
	return snap
}

func (idx *Index) persistSnapshotLocked(results []parser.FileResult, warnings []string) error {
	if idx.snapshots == nil {
		return nil
	}
	return idx.snapshots.Save(idx.buildIndexSnapshotLocked(results, warnings))
}
