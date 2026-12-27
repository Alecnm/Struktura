package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"runtime/pprof"
	"strings"
	"time"

	"github.com/alecnm/struktura/internal/version"
	"github.com/alecnm/struktura/pkg/model"
	"github.com/alecnm/struktura/pkg/repomap"
)

type stringSliceFlag []string

const defaultMaxContextWindow = 8192

var (
	runMain = run
	exitFn  = os.Exit
)

func (f *stringSliceFlag) String() string {
	return strings.Join(*f, ", ")
}

func (f *stringSliceFlag) Set(s string) error {
	*f = append(*f, s)
	return nil
}

func run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 {
		switch args[0] {
		case "version":
			fmt.Fprintln(stdout, version.String())
			return 0
		case "neighbors":
			return runNeighbors(args[1:], stdout, stderr)
		case "search":
			return runSearch(args[1:], stdout, stderr)
		case "outline":
			return runOutline(args[1:], stdout, stderr)
		case "symbol":
			return runSymbol(args[1:], stdout, stderr)
		case "map":
			args = args[1:]
		}
	}

	fs := flag.NewFlagSet("repomapper", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: repomapper [map|neighbors|search|outline|symbol] [flags]")
		fmt.Fprintln(stderr, "subcommands: neighbors (Level 1), search, outline, symbol (Level 2); map is the default")
		fs.PrintDefaults()
	}

	var (
		root             string
		chatFiles        stringSliceFlag
		mentionedFiles   stringSliceFlag
		otherFiles       stringSliceFlag
		mentionedIdents  stringSliceFlag
		tokenLimit       int
		maxContextWindow int
		maxFileSize      int64
		excludeUnranked  bool
		forceRefresh     bool
		cacheDir         string
		queryOverrideDir string
		ignoreDirs       stringSliceFlag
		changedFiles     stringSliceFlag
		gitChanged       bool
		maxLineLength    int
		workers          int
		verbose          bool
		showVersion      bool
		cpuProfile       string
		memProfile       string
	)

	fs.StringVar(&root, "root", ".", "repository root directory (default: .)")
	fs.Var(&chatFiles, "chat-files", "file path with highest ranking boost (repeatable)")
	fs.Var(&mentionedFiles, "mentioned-files", "explicitly mentioned file path with mid-level ranking boost (repeatable)")
	fs.Var(&otherFiles, "other-files", "other relevant file path with mid-level ranking boost, distinct from --mentioned-files (repeatable)")
	fs.Var(&mentionedIdents, "mentioned-idents", "symbol name whose defining file receives a boost (repeatable)")
	fs.IntVar(&tokenLimit, "token-limit", 0, "maximum tokens in rendered map (0 means fallback to --max-context-window)")
	fs.IntVar(&maxContextWindow, "max-context-window", 0, "fallback token limit when --token-limit is 0")
	fs.Int64Var(&maxFileSize, "max-file-size", 0, "maximum bytes read per file (0 uses default 1 MiB)")
	fs.BoolVar(&excludeUnranked, "exclude-unranked", false, "omit files with near-zero ranking score")
	fs.BoolVar(&forceRefresh, "force-refresh", false, "bypass cache reads and re-parse all files")
	fs.StringVar(&cacheDir, "cache-dir", "", "directory for parse cache (empty disables caching)")
	fs.StringVar(&queryOverrideDir, "query-override-dir", "", "trusted query override directory (empty uses embedded queries)")
	fs.Var(&ignoreDirs, "ignore-dir", "additional directory name or root-relative directory prefix to ignore during discovery (repeatable)")
	fs.Var(&changedFiles, "changed-files", "repo-relative changed file path receiving a context rank boost (repeatable)")
	fs.BoolVar(&gitChanged, "git-changed", false, "detect local git working-tree changes and boost them as changed files")
	fs.IntVar(&maxLineLength, "max-line-length", 0, "skip files with any line longer than this many bytes (0 disables the check)")
	fs.IntVar(&workers, "workers", 0, "concurrent file parsing workers (0 uses NumCPU, 1 is sequential)")
	fs.BoolVar(&verbose, "verbose", false, "print all warning messages to stderr")
	fs.BoolVar(&showVersion, "version", false, "print version information and exit")
	fs.StringVar(&cpuProfile, "cpuprofile", "", "write CPU profile to file (empty: disabled)")
	fs.StringVar(&memProfile, "memprofile", "", "write heap memory profile to file (empty: disabled)")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}

	if showVersion {
		fmt.Fprintln(stdout, version.String())
		return 0
	}

	if tokenLimit <= 0 && maxContextWindow <= 0 {
		maxContextWindow = defaultMaxContextWindow
	}

	if cpuProfile != "" {
		f, err := os.Create(cpuProfile)
		if err != nil {
			fmt.Fprintf(stderr, "repomapper: create cpuprofile: %v\n", err)
		} else {
			if err := pprof.StartCPUProfile(f); err != nil {
				fmt.Fprintf(stderr, "repomapper: start cpuprofile: %v\n", err)
				_ = f.Close()
			} else {
				defer func() {
					pprof.StopCPUProfile()
					_ = f.Close()
				}()
			}
		}
	}

	input := repomap.Input{
		Root:             root,
		ChatFiles:        []string(chatFiles),
		MentionedFiles:   []string(mentionedFiles),
		OtherFiles:       []string(otherFiles),
		MentionedIdents:  []string(mentionedIdents),
		TokenLimit:       tokenLimit,
		MaxContextWindow: maxContextWindow,
		MaxFileSize:      maxFileSize,
		ExcludeUnranked:  excludeUnranked,
		ForceRefresh:     forceRefresh,
		CacheDir:         cacheDir,
		QueryOverrideDir: queryOverrideDir,
		IgnoreDirs:       []string(ignoreDirs),
		ChangedFiles:     []string(changedFiles),
		GitChanged:       gitChanged,
		MaxLineLength:    maxLineLength,
		Workers:          workers,
		DetailedWarnings: verbose,
	}

	_, report, err := repomap.GenerateRepoMap(context.Background(), input)
	if err != nil {
		fmt.Fprintf(stderr, "repomapper: error: %v\n", err)
		return 1
	}

	if memProfile != "" {
		f, err := os.Create(memProfile)
		if err != nil {
			fmt.Fprintf(stderr, "repomapper: create memprofile: %v\n", err)
		} else {
			runtime.GC()
			if err := pprof.WriteHeapProfile(f); err != nil {
				fmt.Fprintf(stderr, "repomapper: write memprofile: %v\n", err)
			}
			_ = f.Close()
		}
	}

	fmt.Fprint(stdout, report.RenderedMap)
	fmt.Fprintf(stderr, "repomapper: tags=%d tokens=%d/%d warnings=%d duration=%s\n",
		report.TagCount,
		report.TokenCount,
		report.TokenLimit,
		len(report.Warnings),
		report.Duration.Round(time.Millisecond),
	)

	if verbose {
		for _, warning := range report.Warnings {
			fmt.Fprintf(stderr, "repomapper: warning: %s\n", warning)
		}
	}

	return 0
}

func runNeighbors(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("repomapper neighbors", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		root             string
		target           string
		hops             int
		tokenBudget      int
		maxFileSize      int64
		queryOverrideDir string
		ignoreDirs       stringSliceFlag
		chatFiles        stringSliceFlag
		changedFiles     stringSliceFlag
		gitChanged       bool
		cacheDir         string
		showVersion      bool
	)
	fs.StringVar(&root, "root", ".", "repository root directory (default: .)")
	fs.StringVar(&target, "target", "", "target symbol name, repo-relative file path, or repo-relative-file:Symbol (required)")
	fs.IntVar(&hops, "hops", 1, "neighborhood hop count (1 or 2)")
	fs.IntVar(&tokenBudget, "token-budget", 8192, "maximum tokens in neighborhood output")
	fs.Int64Var(&maxFileSize, "max-file-size", 0, "maximum bytes read per file for neighbor queries (0 uses default 1 MiB)")
	fs.StringVar(&queryOverrideDir, "query-override-dir", "", "trusted query override directory (empty uses embedded queries)")
	fs.Var(&ignoreDirs, "ignore-dir", "additional directory name or root-relative directory prefix to ignore during discovery (repeatable)")
	fs.Var(&chatFiles, "chat-files", "repo-relative chat file path with a strong context boost (repeatable)")
	fs.Var(&changedFiles, "changed-files", "repo-relative changed file path receiving a context boost (repeatable)")
	fs.BoolVar(&gitChanged, "git-changed", false, "detect local git working-tree changes and boost them as changed files")
	fs.StringVar(&cacheDir, "cache-dir", "", "directory for parse cache (empty disables caching)")
	fs.BoolVar(&showVersion, "version", false, "print version information and exit")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if showVersion {
		fmt.Fprintln(stdout, version.String())
		return 0
	}
	if strings.TrimSpace(target) == "" {
		fmt.Fprintln(stderr, "repomapper: error: --target is required")
		return 2
	}

	idx, err := repomap.NewIndex(root, repomap.IndexOptions{
		MaxFileSize:      maxFileSize,
		QueryOverrideDir: queryOverrideDir,
		IgnoreDirs:       []string(ignoreDirs),
		CacheDir:         cacheDir,
	})
	if err != nil {
		fmt.Fprintf(stderr, "repomapper: error: %v\n", err)
		return 1
	}
	defer idx.Close()

	resp, err := idx.NeighborhoodWithRequest(context.Background(), model.NeighborhoodRequest{
		Root:         root,
		Target:       target,
		Hops:         hops,
		TokenBudget:  tokenBudget,
		ChatFiles:    []string(chatFiles),
		ChangedFiles: []string(changedFiles),
		GitChanged:   gitChanged,
	})
	if err != nil {
		fmt.Fprintf(stderr, "repomapper: error: %v\n", err)
		return 1
	}

	for _, item := range resp.Items {
		fmt.Fprintf(stdout, "%s\t%s:%d\t%s\tweight=%.4f\thops=%d\n",
			item.Direction, item.File, item.Line, item.Symbol, item.Weight, item.Hops)
	}
	fmt.Fprintf(stderr, "repomapper: neighbors=%d truncated=%t tokens=%d/%d target=%s\n",
		len(resp.Items), resp.Truncated, resp.TokenCount, tokenBudget, resp.Target)
	return 0
}

func runSearch(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("repomapper search", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		root              string
		query             string
		tokenBudget       int
		includeReferences bool
		mode              string
		maxFileSize       int64
		queryOverrideDir  string
		ignoreDirs        stringSliceFlag
		cacheDir          string
		showVersion       bool
	)
	fs.StringVar(&root, "root", ".", "repository root directory (default: .)")
	fs.StringVar(&query, "query", "", "lexical symbol or file query (required)")
	fs.IntVar(&tokenBudget, "token-budget", 4096, "maximum tokens in search output")
	fs.BoolVar(&includeReferences, "include-references", false, "include reference tags in addition to definitions")
	fs.StringVar(&mode, "mode", "lexical", "search mode: lexical or vector")
	fs.Int64Var(&maxFileSize, "max-file-size", 0, "maximum bytes read per file for search (0 uses default 1 MiB)")
	fs.StringVar(&queryOverrideDir, "query-override-dir", "", "trusted query override directory (empty uses embedded queries)")
	fs.Var(&ignoreDirs, "ignore-dir", "additional directory name or root-relative directory prefix to ignore during discovery (repeatable)")
	fs.StringVar(&cacheDir, "cache-dir", "", "directory for parse cache and persistent index snapshots (empty disables caching)")
	fs.BoolVar(&showVersion, "version", false, "print version information and exit")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if showVersion {
		fmt.Fprintln(stdout, version.String())
		return 0
	}
	if strings.TrimSpace(query) == "" {
		fmt.Fprintln(stderr, "repomapper: error: --query is required")
		return 2
	}

	idx, err := repomap.NewIndex(root, repomap.IndexOptions{
		MaxFileSize:      maxFileSize,
		QueryOverrideDir: queryOverrideDir,
		IgnoreDirs:       []string(ignoreDirs),
		CacheDir:         cacheDir,
	})
	if err != nil {
		fmt.Fprintf(stderr, "repomapper: error: %v\n", err)
		return 1
	}
	defer idx.Close()

	resp, err := idx.SearchSymbolsWithMode(context.Background(), query, tokenBudget, includeReferences, model.SearchMode(mode))
	if err != nil {
		fmt.Fprintf(stderr, "repomapper: error: %v\n", err)
		return 1
	}
	for _, item := range resp.Items {
		if item.Kind == model.SearchMatchFile {
			fmt.Fprintf(stdout, "file\t%s\n", item.File)
			continue
		}
		fmt.Fprintf(stdout, "symbol\t%s:%d\t%s\t%s\n", item.File, item.Line, item.Symbol, item.TagKind)
	}
	fmt.Fprintf(stderr, "repomapper: results=%d truncated=%t tokens=%d/%d query=%s\n",
		len(resp.Items), resp.Truncated, resp.TokenCount, tokenBudget, resp.Query)
	return 0
}

func runOutline(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("repomapper outline", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		root             string
		file             string
		tokenBudget      int
		maxFileSize      int64
		queryOverrideDir string
		showVersion      bool
	)
	fs.StringVar(&root, "root", ".", "repository root directory (default: .)")
	fs.StringVar(&file, "file", "", "repo-relative source file path (required)")
	fs.IntVar(&tokenBudget, "token-budget", 4096, "maximum tokens in outline output")
	fs.Int64Var(&maxFileSize, "max-file-size", 0, "maximum bytes read per file for outline (0 uses default 1 MiB)")
	fs.StringVar(&queryOverrideDir, "query-override-dir", "", "trusted query override directory (empty uses embedded queries)")
	fs.BoolVar(&showVersion, "version", false, "print version information and exit")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if showVersion {
		fmt.Fprintln(stdout, version.String())
		return 0
	}
	if strings.TrimSpace(file) == "" {
		fmt.Fprintln(stderr, "repomapper: error: --file is required")
		return 2
	}

	idx, err := repomap.NewIndex(root, repomap.IndexOptions{
		MaxFileSize:      maxFileSize,
		QueryOverrideDir: queryOverrideDir,
	})
	if err != nil {
		fmt.Fprintf(stderr, "repomapper: error: %v\n", err)
		return 1
	}
	defer idx.Close()

	resp, err := idx.FileOutline(context.Background(), file, tokenBudget)
	if err != nil {
		fmt.Fprintf(stderr, "repomapper: error: %v\n", err)
		return 1
	}
	for _, item := range resp.Items {
		fmt.Fprintf(stdout, "%s\t%d-%d\t%s", item.Kind, item.Line, item.EndLine, item.Symbol)
		if item.Receiver != "" {
			fmt.Fprintf(stdout, "\treceiver=%s", item.Receiver)
		}
		if item.Interface {
			fmt.Fprint(stdout, "\tinterface=true")
		}
		fmt.Fprintln(stdout)
	}
	fmt.Fprintf(stderr, "repomapper: outline=%d truncated=%t tokens=%d/%d file=%s\n",
		len(resp.Items), resp.Truncated, resp.TokenCount, tokenBudget, resp.File)
	return 0
}

func runSymbol(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("repomapper symbol", flag.ContinueOnError)
	fs.SetOutput(stderr)

	var (
		root             string
		file             string
		symbol           string
		maxLines         int
		maxFileSize      int64
		queryOverrideDir string
		showVersion      bool
	)
	fs.StringVar(&root, "root", ".", "repository root directory (default: .)")
	fs.StringVar(&file, "file", "", "repo-relative source file path (required)")
	fs.StringVar(&symbol, "symbol", "", "symbol name to extract (required)")
	fs.IntVar(&maxLines, "max-lines", 200, "maximum body lines to return (0 means no line cap)")
	fs.Int64Var(&maxFileSize, "max-file-size", 0, "maximum bytes read per file for symbol queries (0 uses default 1 MiB)")
	fs.StringVar(&queryOverrideDir, "query-override-dir", "", "trusted query override directory (empty uses embedded queries)")
	fs.BoolVar(&showVersion, "version", false, "print version information and exit")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if showVersion {
		fmt.Fprintln(stdout, version.String())
		return 0
	}
	if strings.TrimSpace(file) == "" || strings.TrimSpace(symbol) == "" {
		fmt.Fprintln(stderr, "repomapper: error: --file and --symbol are required")
		return 2
	}

	idx, err := repomap.NewIndex(root, repomap.IndexOptions{
		MaxFileSize:      maxFileSize,
		QueryOverrideDir: queryOverrideDir,
	})
	if err != nil {
		fmt.Fprintf(stderr, "repomapper: error: %v\n", err)
		return 1
	}
	defer idx.Close()

	resp, err := idx.SymbolBody(context.Background(), file, symbol, maxLines)
	if err != nil {
		fmt.Fprintf(stderr, "repomapper: error: %v\n", err)
		return 1
	}

	if len(resp.Lines) > 0 {
		fmt.Fprintln(stdout, strings.Join(resp.Lines, "\n"))
	}
	fmt.Fprintf(stderr, "repomapper: symbol=%s lines=%d-%d truncated=%t tokens=%d\n",
		resp.Symbol, resp.StartLine, resp.EndLine, resp.Truncated, resp.TokenCount)
	return 0
}

func main() {
	exitFn(runMain(os.Args[1:], os.Stdout, os.Stderr))
}
