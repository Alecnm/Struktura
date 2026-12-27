package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func runWith(t *testing.T, args []string) (stdout, stderr string, code int) {
	t.Helper()

	var sb, eb bytes.Buffer
	code = run(args, &sb, &eb)
	return sb.String(), eb.String(), code
}

func TestHelp(t *testing.T) {
	stdout, stderr, code := runWith(t, []string{"--help"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if stdout != "" {
		t.Fatalf("expected empty stdout for help, got %q", stdout)
	}

	for _, flagName := range []string{
		"-root",
		"-chat-files",
		"-mentioned-files",
		"-other-files",
		"-mentioned-idents",
		"-token-limit",
		"-max-context-window",
		"-max-file-size",
		"-exclude-unranked",
		"-force-refresh",
		"-cache-dir",
		"-query-override-dir",
		"-ignore-dir",
		"-changed-files",
		"-git-changed",
		"-max-line-length",
		"-workers",
		"-verbose",
		"-cpuprofile",
		"-memprofile",
	} {
		if !strings.Contains(stderr, flagName) {
			t.Fatalf("help output missing %q\n%s", flagName, stderr)
		}
	}
	if !strings.Contains(stderr, "distinct from --mentioned-files") {
		t.Fatalf("help output missing --other-files distinction: %q", stderr)
	}
	if !strings.Contains(stderr, "default: .") {
		t.Fatalf("help output missing root default text: %q", stderr)
	}
	for _, subcommand := range []string{"search", "outline"} {
		if !strings.Contains(stderr, subcommand) {
			t.Fatalf("help output missing subcommand %q: %q", subcommand, stderr)
		}
	}
}

func TestMaxLineLengthFlagSkipsLongLineFile(t *testing.T) {
	dir := t.TempDir()
	longLine := `var LongHidden = "` + strings.Repeat("x", 80) + `"`
	repomapWriteFile(t, filepath.Join(dir, "short.go"), "package main\nfunc ShortVisible() {}\n")
	repomapWriteFile(t, filepath.Join(dir, "long.go"), "package main\n"+longLine+"\n")

	stdout, stderr, code := runWith(t, []string{"--root", dir, "--max-line-length", "60", "--verbose"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr=%q)", code, stderr)
	}
	if strings.Contains(stdout, "LongHidden") {
		t.Fatalf("expected long-line symbol to be skipped, got %q", stdout)
	}
	if !strings.Contains(stdout, "ShortVisible") {
		t.Fatalf("expected normal symbol in map, got %q", stdout)
	}
	if !strings.Contains(stderr, "long.go") || !strings.Contains(stderr, "exceeds limit 60") {
		t.Fatalf("expected long-line warning in verbose output, got %q", stderr)
	}
}

func TestVersionFlag(t *testing.T) {
	for _, args := range [][]string{
		{"--version"},
		{"version"},
		{"map", "--version"},
		{"neighbors", "--version"},
		{"search", "--version"},
		{"outline", "--version"},
		{"symbol", "--version"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			stdout, stderr, code := runWith(t, args)
			if code != 0 {
				t.Fatalf("exit code = %d, want 0 (stderr=%q)", code, stderr)
			}
			line := strings.TrimSpace(stdout)
			if !strings.HasPrefix(line, "struktura ") || !strings.Contains(line, "commit ") || !strings.Contains(line, "built ") {
				t.Fatalf("version output %q missing expected metadata", line)
			}
		})
	}
}

func TestInvalidRootExitsOne(t *testing.T) {
	stdout, stderr, code := runWith(t, []string{"--root", "/absolutely-nonexistent-path-abc123"})
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if strings.TrimSpace(stderr) == "" {
		t.Fatalf("expected non-empty stderr")
	}
	if stdout != "" {
		t.Fatalf("expected empty stdout, got %q", stdout)
	}
}

func TestUnknownFlagExitsTwo(t *testing.T) {
	_, _, code := runWith(t, []string{"--totally-unknown-flag-xyz"})
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
}

func TestValidRootExitsZero(t *testing.T) {
	dir := t.TempDir()
	repomapWriteFile(t, filepath.Join(dir, "main.go"), "package main\nfunc Foo() {}\n")

	stdout, stderr, code := runWith(t, []string{"--root", dir})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if strings.TrimSpace(stdout) == "" {
		t.Fatalf("expected non-empty stdout map for valid root, got %q", stdout)
	}
	if strings.Contains(stdout, "repomapper:") {
		t.Fatalf("stdout should contain only rendered map, got %q", stdout)
	}
	if !strings.Contains(stderr, "repomapper:") {
		t.Fatalf("expected summary line in stderr, got %q", stderr)
	}
	if strings.Contains(stderr, "func Foo") {
		t.Fatalf("stderr should not contain rendered map content, got %q", stderr)
	}
}

func TestNoArgsUsesDefaultRootAndSucceeds(t *testing.T) {
	dir := t.TempDir()
	repomapWriteFile(t, filepath.Join(dir, "main.go"), "package main\nfunc DefaultRoot() {}\n")

	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir %q: %v", dir, err)
	}
	t.Cleanup(func() {
		if chdirErr := os.Chdir(wd); chdirErr != nil {
			t.Fatalf("restore wd %q: %v", wd, chdirErr)
		}
	})

	stdout, stderr, code := runWith(t, nil)
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if strings.TrimSpace(stdout) == "" {
		t.Fatalf("expected non-empty stdout map for default invocation, got %q", stdout)
	}
	if !strings.Contains(stderr, "repomapper:") {
		t.Fatalf("expected summary in stderr, got %q", stderr)
	}
}

func TestEmptyMapContract_NoParseableFiles(t *testing.T) {
	dir := t.TempDir()
	repomapWriteFile(t, filepath.Join(dir, "a.xyz"), "x")
	repomapWriteFile(t, filepath.Join(dir, "b.xyz"), "y")

	stdout, stderr, code := runWith(t, []string{"--root", dir})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if stdout != "" {
		t.Fatalf("expected empty stdout for empty map contract, got %q", stdout)
	}
	if !strings.Contains(stderr, "warnings=1") {
		t.Fatalf("expected summarized warning count for unsupported files, got %q", stderr)
	}
}

func TestVerboseOutputOnStderr(t *testing.T) {
	dir := t.TempDir()
	repomapWriteFile(t, filepath.Join(dir, "main.go"), "package main\nfunc Foo() {}\n")
	repomapWriteFile(t, filepath.Join(dir, "unknown.xyz"), "x")
	repomapWriteFile(t, filepath.Join(dir, "second.xyz"), "y")

	_, stderr, code := runWith(t, []string{"--root", dir, "--verbose"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if !strings.Contains(stderr, "repomapper: warning:") {
		t.Fatalf("expected warning output on stderr in verbose mode, got %q", stderr)
	}

	wantWarnings, err := summaryWarningCount(stderr)
	if err != nil {
		t.Fatalf("parse summary warning count: %v\nstderr=%q", err, stderr)
	}
	gotLines := warningLineCount(stderr)
	if gotLines != wantWarnings {
		t.Fatalf("verbose should emit every warning: got lines=%d want=%d\nstderr=%q", gotLines, wantWarnings, stderr)
	}
}

func TestWithoutVerboseSuppressesWarningLines(t *testing.T) {
	dir := t.TempDir()
	repomapWriteFile(t, filepath.Join(dir, "main.go"), "package main\nfunc Foo() {}\n")
	repomapWriteFile(t, filepath.Join(dir, "unknown.xyz"), "x")
	repomapWriteFile(t, filepath.Join(dir, "second.xyz"), "y")

	_, stderr, code := runWith(t, []string{"--root", dir})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if warningLineCount(stderr) != 0 {
		t.Fatalf("expected warning lines to be suppressed without --verbose, got %q", stderr)
	}

	wantWarnings, err := summaryWarningCount(stderr)
	if err != nil {
		t.Fatalf("parse summary warning count: %v\nstderr=%q", err, stderr)
	}
	if wantWarnings == 0 {
		t.Fatalf("expected summary to include warning count > 0, got %q", stderr)
	}
}

func TestMaxFileSizeFlagSkipsOversizedFile(t *testing.T) {
	dir := t.TempDir()
	repomapWriteFile(t, filepath.Join(dir, "small.go"), "package main\nfunc SmallVisible() {}\n")
	repomapWriteFile(t, filepath.Join(dir, "big.go"), "package main\nfunc BigHidden() {}\n"+strings.Repeat("// padding\n", 16))

	stdout, stderr, code := runWith(t, []string{"--root", dir, "--max-file-size", "64", "--verbose"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if strings.Contains(stdout, "BigHidden") {
		t.Fatalf("expected oversized symbol to be skipped, got %q", stdout)
	}
	if !strings.Contains(stdout, "SmallVisible") {
		t.Fatalf("expected small file symbol in map, got %q", stdout)
	}
	if !strings.Contains(stderr, "exceeds limit 64") {
		t.Fatalf("expected oversized warning in verbose output, got %q", stderr)
	}
}

func TestMultiValueFlags(t *testing.T) {
	dir := t.TempDir()
	repomapWriteFile(t, filepath.Join(dir, "a.go"), "package main\nfunc A() {}\n")
	repomapWriteFile(t, filepath.Join(dir, "b.go"), "package main\nfunc B() {}\n")

	_, _, code := runWith(t, []string{
		"--root", dir,
		"--chat-files", "a.go",
		"--chat-files", "b.go",
		"--mentioned-files", "a.go",
		"--other-files", "b.go",
		"--mentioned-idents", "A",
	})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
}

func TestProfilingFlagsCreateProfileFiles(t *testing.T) {
	dir := t.TempDir()
	repomapWriteFile(t, filepath.Join(dir, "main.go"), "package main\nfunc Profiled() {}\n")

	cpuProfile := filepath.Join(t.TempDir(), "cpu.prof")
	memProfile := filepath.Join(t.TempDir(), "mem.prof")

	_, _, code := runWith(t, []string{
		"--root", dir,
		"--cpuprofile", cpuProfile,
		"--memprofile", memProfile,
	})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}

	for _, profilePath := range []string{cpuProfile, memProfile} {
		info, err := os.Stat(profilePath)
		if err != nil {
			t.Fatalf("stat profile %q: %v", profilePath, err)
		}
		if info.Size() == 0 {
			t.Fatalf("expected non-empty profile file %q", profilePath)
		}
	}
}

func TestStringSliceFlag_AppendsWithoutCommaSplit(t *testing.T) {
	var values stringSliceFlag
	if err := values.Set("a,b.go"); err != nil {
		t.Fatalf("first set error: %v", err)
	}
	if err := values.Set("c.go"); err != nil {
		t.Fatalf("second set error: %v", err)
	}

	if len(values) != 2 {
		t.Fatalf("len(values) = %d, want 2", len(values))
	}
	if values[0] != "a,b.go" {
		t.Fatalf("values[0] = %q, want %q", values[0], "a,b.go")
	}
	if values[1] != "c.go" {
		t.Fatalf("values[1] = %q, want %q", values[1], "c.go")
	}
}

func TestStringSliceFlag_OmittedStaysEmpty(t *testing.T) {
	var values stringSliceFlag
	if got := len(values); got != 0 {
		t.Fatalf("len(values) = %d, want 0", got)
	}
}

func TestStringSliceFlag_SingleEntryYieldsLengthOne(t *testing.T) {
	var values stringSliceFlag
	if err := values.Set("only.go"); err != nil {
		t.Fatalf("set error: %v", err)
	}

	if got := len(values); got != 1 {
		t.Fatalf("len(values) = %d, want 1", got)
	}
	if values[0] != "only.go" {
		t.Fatalf("values[0] = %q, want %q", values[0], "only.go")
	}
}

func TestMain_DelegatesToRunOnly(t *testing.T) {
	originalRunMain := runMain
	originalExitFn := exitFn
	originalArgs := os.Args
	t.Cleanup(func() {
		runMain = originalRunMain
		exitFn = originalExitFn
		os.Args = originalArgs
	})

	var (
		runCalled  bool
		exitCalled bool
		exitCode   int
	)

	os.Args = []string{"repomapper", "--root", "custom-root"}

	runMain = func(args []string, stdout, stderr io.Writer) int {
		runCalled = true
		if len(args) != 2 || args[0] != "--root" || args[1] != "custom-root" {
			t.Fatalf("run args = %v, want [--root custom-root]", args)
		}
		if stdout != os.Stdout {
			t.Fatalf("stdout writer mismatch")
		}
		if stderr != os.Stderr {
			t.Fatalf("stderr writer mismatch")
		}
		return 17
	}

	exitFn = func(code int) {
		exitCalled = true
		exitCode = code
	}

	main()

	if !runCalled {
		t.Fatal("expected main to call runMain")
	}
	if !exitCalled {
		t.Fatal("expected main to call exitFn")
	}
	if exitCode != 17 {
		t.Fatalf("exit code = %d, want 17", exitCode)
	}
}

func repomapWriteFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir %q: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %q: %v", path, err)
	}
}

func summaryWarningCount(stderr string) (int, error) {
	const marker = " warnings="
	idx := strings.Index(stderr, marker)
	if idx == -1 {
		return 0, fmt.Errorf("missing %q marker", marker)
	}
	start := idx + len(marker)
	end := strings.Index(stderr[start:], " ")
	if end == -1 {
		end = len(stderr[start:])
	}
	value := stderr[start : start+end]
	count, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0, fmt.Errorf("parse warning count %q: %w", value, err)
	}
	return count, nil
}

func warningLineCount(stderr string) int {
	count := 0
	for _, line := range strings.Split(stderr, "\n") {
		if strings.HasPrefix(line, "repomapper: warning:") {
			count++
		}
	}
	return count
}

func TestNeighborsSubcommand(t *testing.T) {
	dir := t.TempDir()
	repomapWriteFile(t, filepath.Join(dir, "target.go"), "package main\nfunc Target() {}\n")
	repomapWriteFile(t, filepath.Join(dir, "caller.go"), "package main\nfunc Caller() { Target() }\n")

	stdout, stderr, code := runWith(t, []string{"neighbors", "--root", dir, "--target", "Target", "--hops", "1", "--token-budget", "4096"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0, stderr=%q", code, stderr)
	}
	if !strings.Contains(stdout, "caller\tcaller.go:2\tTarget") {
		t.Fatalf("neighbors stdout missing caller item: %q", stdout)
	}
	if !strings.Contains(stderr, "neighbors=1") || !strings.Contains(stderr, "truncated=false") {
		t.Fatalf("unexpected neighbors summary: %q", stderr)
	}
}

func TestNeighborsSubcommandRequiresTarget(t *testing.T) {
	_, stderr, code := runWith(t, []string{"neighbors", "--root", t.TempDir()})
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr, "--target is required") {
		t.Fatalf("stderr missing required-target message: %q", stderr)
	}
}

func TestMapChangedFilesFlag(t *testing.T) {
	dir := t.TempDir()
	repomapWriteFile(t, filepath.Join(dir, "a.go"), "package main\nfunc Alpha() { Beta() }\n")
	repomapWriteFile(t, filepath.Join(dir, "b.go"), "package main\nfunc Beta() { Alpha() }\n")

	stdout, stderr, code := runWith(t, []string{"map", "--root", dir, "--changed-files", "b.go", "--token-limit", "8192"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr=%q)", code, stderr)
	}
	if strings.Index(stdout, "b.go:") > strings.Index(stdout, "a.go:") {
		t.Fatalf("changed b.go should render before a.go:\n%s", stdout)
	}

	_, _, gitCode := runWith(t, []string{"map", "--root", dir, "--git-changed", "--token-limit", "8192"})
	if gitCode == 0 {
		t.Fatal("expected non-zero exit for --git-changed outside git repository")
	}
}

func TestNeighborsChatAndChangedFilesFlags(t *testing.T) {
	dir := t.TempDir()
	repomapWriteFile(t, filepath.Join(dir, "target.go"), "package main\nfunc Target() {}\n")
	repomapWriteFile(t, filepath.Join(dir, "a_caller.go"), "package main\nfunc CallerA() { Target() }\n")
	repomapWriteFile(t, filepath.Join(dir, "b_caller.go"), "package main\nfunc CallerB() { Target() }\n")

	changedOut, changedErr, code := runWith(t, []string{
		"neighbors", "--root", dir, "--target", "Target", "--changed-files", "b_caller.go", "--token-budget", "10000",
	})
	if code != 0 {
		t.Fatalf("changed neighbors exit code = %d (stderr=%q)", code, changedErr)
	}
	if strings.Index(changedOut, "b_caller.go") == -1 || strings.Index(changedOut, "b_caller.go") > strings.Index(changedOut, "a_caller.go") {
		t.Fatalf("changed caller should be ordered first:\n%s", changedOut)
	}

	chatOut, chatErr, code := runWith(t, []string{
		"neighbors", "--root", dir, "--target", "Target", "--chat-files", "a_caller.go", "--token-budget", "10000",
	})
	if code != 0 {
		t.Fatalf("chat neighbors exit code = %d (stderr=%q)", code, chatErr)
	}
	if strings.Index(chatOut, "a_caller.go") == -1 || strings.Index(chatOut, "a_caller.go") > strings.Index(chatOut, "b_caller.go") {
		t.Fatalf("chat caller should be ordered first:\n%s", chatOut)
	}
}

func TestSearchSubcommand(t *testing.T) {
	dir := t.TempDir()
	repomapWriteFile(t, filepath.Join(dir, "target.go"), "package main\n\nfunc Target() {\n\tHelper()\n}\n")
	repomapWriteFile(t, filepath.Join(dir, "caller.go"), "package main\n\nfunc Caller() {\n\tTarget()\n}\n")

	stdout, stderr, code := runWith(t, []string{"search", "--root", dir, "--query", "Target", "--token-budget", "1000"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr=%q)", code, stderr)
	}
	if !strings.Contains(stdout, "symbol\ttarget.go:3\tTarget\tdef") {
		t.Fatalf("search output missing definition row: %q", stdout)
	}
	if !strings.Contains(stdout, "file\ttarget.go") {
		t.Fatalf("search output missing file row: %q", stdout)
	}
	if !strings.Contains(stderr, "repomapper: results=") || !strings.Contains(stderr, "tokens=") {
		t.Fatalf("search stderr missing summary: %q", stderr)
	}

	refsOut, _, refsCode := runWith(t, []string{"search", "--root", dir, "--query", "Target", "--token-budget", "1000", "--include-references"})
	if refsCode != 0 {
		t.Fatalf("include-references exit code = %d, want 0", refsCode)
	}
	if !strings.Contains(refsOut, "symbol\tcaller.go:4\tTarget\tref") {
		t.Fatalf("include-references output missing caller ref: %q", refsOut)
	}
}

func TestSearchSubcommandVectorMode(t *testing.T) {
	dir := t.TempDir()
	repomapWriteFile(t, filepath.Join(dir, "inventory", "tenant_cache.go"), "package inventory\n\ntype TenantCache struct{}\n")

	lexicalOut, _, lexicalCode := runWith(t, []string{"search", "--root", dir, "--query", "tenant cache", "--token-budget", "1000"})
	if lexicalCode != 0 {
		t.Fatalf("lexical search exit code = %d, want 0", lexicalCode)
	}
	if !strings.Contains(lexicalOut, "TenantCache") || !strings.Contains(lexicalOut, "inventory/tenant_cache.go") {
		t.Fatalf("tokenized lexical search missing tenant cache match: %q", lexicalOut)
	}

	vectorOut, vectorErr, vectorCode := runWith(t, []string{"search", "--root", dir, "--query", "tenant cache", "--mode", "vector", "--token-budget", "1000"})
	if vectorCode != 0 {
		t.Fatalf("vector search exit code = %d (stderr=%q)", vectorCode, vectorErr)
	}
	if !strings.Contains(vectorOut, "TenantCache") || !strings.Contains(vectorOut, "inventory/tenant_cache.go") {
		t.Fatalf("vector search output missing tenant cache match: %q", vectorOut)
	}

	_, invalidErr, invalidCode := runWith(t, []string{"search", "--root", dir, "--query", "tenant", "--mode", "bogus"})
	if invalidCode == 0 {
		t.Fatal("expected invalid search mode to fail")
	}
	if !strings.Contains(invalidErr, "invalid search mode") {
		t.Fatalf("invalid mode stderr missing explanation: %q", invalidErr)
	}
}

func TestSearchSubcommandRequiresQuery(t *testing.T) {
	_, stderr, code := runWith(t, []string{"search", "--root", t.TempDir()})
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr, "--query is required") {
		t.Fatalf("stderr missing query requirement: %q", stderr)
	}
}

func TestOutlineSubcommand(t *testing.T) {
	dir := t.TempDir()
	repomapWriteFile(t, filepath.Join(dir, "main.go"), "package main\n\nfunc Foo() {}\n\ntype Bar struct{}\n\nfunc (b *Bar) Baz() {}\n")

	stdout, stderr, code := runWith(t, []string{"outline", "--root", dir, "--file", "main.go"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (stderr=%q)", code, stderr)
	}
	for _, want := range []string{"def\t3-3\tFoo", "def\t5-5\tBar", "def\t7-7\tBaz\treceiver=Bar"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("outline output missing %q:\n%s", want, stdout)
		}
	}
	if !strings.Contains(stderr, "repomapper: outline=") || !strings.Contains(stderr, "tokens=") {
		t.Fatalf("outline stderr missing summary: %q", stderr)
	}
}

func TestOutlineSubcommandRequiresFile(t *testing.T) {
	_, stderr, code := runWith(t, []string{"outline", "--root", t.TempDir()})
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr, "--file is required") {
		t.Fatalf("stderr missing file requirement: %q", stderr)
	}
}

func TestSymbolSubcommand(t *testing.T) {
	dir := t.TempDir()
	repomapWriteFile(t, filepath.Join(dir, "target.go"), "package main\nfunc Target() {\n\treturn\n}\n")

	stdout, stderr, code := runWith(t, []string{"symbol", "--root", dir, "--file", "target.go", "--symbol", "Target", "--max-lines", "2"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0, stderr=%q", code, stderr)
	}
	wantStdout := "func Target() {\n\treturn\n"
	if stdout != wantStdout {
		t.Fatalf("symbol stdout = %q, want %q", stdout, wantStdout)
	}
	if !strings.Contains(stderr, "lines=2-3") || !strings.Contains(stderr, "truncated=true") {
		t.Fatalf("unexpected symbol summary: %q", stderr)
	}
}

func TestSymbolSubcommandRequiresFileAndSymbol(t *testing.T) {
	_, stderr, code := runWith(t, []string{"symbol", "--root", t.TempDir()})
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr, "--file and --symbol are required") {
		t.Fatalf("stderr missing required-flags message: %q", stderr)
	}
}

func TestMapSubcommandAlias(t *testing.T) {
	dir := t.TempDir()
	repomapWriteFile(t, filepath.Join(dir, "main.go"), "package main\nfunc Main() {}\n")

	stdout, stderr, code := runWith(t, []string{"map", "--root", dir})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0, stderr=%q", code, stderr)
	}
	if !strings.Contains(stdout, "Main") {
		t.Fatalf("map stdout missing symbol: %q", stdout)
	}
	if !strings.Contains(stderr, "repomapper: tags=") {
		t.Fatalf("map summary missing: %q", stderr)
	}
}

func writeCustomQuery(t *testing.T, language, query string) string {
	t.Helper()

	dir := t.TempDir()
	path := filepath.Join(dir, language+".scm")
	if err := os.WriteFile(path, []byte(query), 0o644); err != nil {
		t.Fatalf("write query %q: %v", path, err)
	}
	return dir
}

func TestMapQueryOverrideDirFlag(t *testing.T) {
	dir := t.TempDir()
	repomapWriteFile(t, filepath.Join(dir, "main.go"), "package main\nfunc Main() {}\n")
	queryDir := writeCustomQuery(t, "go", "(not_a_go_node) @name.definition.function")

	stdout, stderr, code := runWith(t, []string{"--root", dir, "--query-override-dir", queryDir})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0, stderr=%q", code, stderr)
	}
	if stdout != "" {
		t.Fatalf("expected empty stdout with invalid override query, got %q", stdout)
	}
	if !strings.Contains(stderr, "warnings=1") {
		t.Fatalf("expected query compile warning in summary, got %q", stderr)
	}
}

func TestMapIgnoreDirFlag(t *testing.T) {
	dir := t.TempDir()
	repomapWriteFile(t, filepath.Join(dir, "main.go"), "package main\nfunc Main() {}\n")
	repomapWriteFile(t, filepath.Join(dir, "vendor", "hidden.go"), "package vendor\nfunc VendorHidden() {}\n")

	stdout, stderr, code := runWith(t, []string{"--root", dir, "--ignore-dir", "vendor"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0, stderr=%q", code, stderr)
	}
	if strings.Contains(stdout, "VendorHidden") {
		t.Fatalf("ignored vendor symbol leaked into map: %q", stdout)
	}
	if !strings.Contains(stdout, "Main") {
		t.Fatalf("expected Main symbol in map, got %q", stdout)
	}
}

func TestNeighborsQualifiedTargetSubcommand(t *testing.T) {
	dir := t.TempDir()
	repomapWriteFile(t, filepath.Join(dir, "a", "target.go"), "package a\nfunc Target() {}\n")
	repomapWriteFile(t, filepath.Join(dir, "a", "caller.go"), "package a\nfunc CallerA() { Target() }\n")
	repomapWriteFile(t, filepath.Join(dir, "b", "target.go"), "package b\nfunc Target() {}\n")
	repomapWriteFile(t, filepath.Join(dir, "b", "caller.go"), "package b\nfunc CallerB() { Target() }\n")

	stdout, stderr, code := runWith(t, []string{"neighbors", "--root", dir, "--target", "a/target.go:Target", "--hops", "1", "--token-budget", "4096"})
	if code != 0 {
		t.Fatalf("exit code = %d, want 0, stderr=%q", code, stderr)
	}
	if !strings.Contains(stdout, "a/caller.go") || strings.Contains(stdout, "b/caller.go") {
		t.Fatalf("qualified neighbors stdout = %q, want only a/caller.go", stdout)
	}
}

func TestNeighborsQueryFlags(t *testing.T) {
	dir := t.TempDir()
	repomapWriteFile(t, filepath.Join(dir, "target.go"), "package main\nfunc Target() {}\n")
	repomapWriteFile(t, filepath.Join(dir, "caller.go"), "package main\nfunc Caller() { Target() }\n")

	t.Run("query override dir removes references", func(t *testing.T) {
		queryDir := writeCustomQuery(t, "go", `(function_declaration name: (identifier) @name.definition.function) @definition.function`)
		stdout, stderr, code := runWith(t, []string{
			"neighbors", "--root", dir, "--target", "Target",
			"--query-override-dir", queryDir,
		})
		if code != 0 {
			t.Fatalf("exit code = %d, want 0, stderr=%q", code, stderr)
		}
		if stdout != "" || !strings.Contains(stderr, "neighbors=0") {
			t.Fatalf("expected no neighbor edges with definitions-only query, stdout=%q stderr=%q", stdout, stderr)
		}
	})

	t.Run("ignore dir skips vendor caller", func(t *testing.T) {
		ignoreDir := t.TempDir()
		repomapWriteFile(t, filepath.Join(ignoreDir, "target.go"), "package main\nfunc Target() {}\n")
		repomapWriteFile(t, filepath.Join(ignoreDir, "vendor", "caller.go"), "package vendor\nfunc Caller() { Target() }\n")
		stdout, stderr, code := runWith(t, []string{
			"neighbors", "--root", ignoreDir, "--target", "Target",
			"--ignore-dir", "vendor",
		})
		if code != 0 {
			t.Fatalf("exit code = %d, want 0, stderr=%q", code, stderr)
		}
		if strings.Contains(stdout, "vendor/caller.go") {
			t.Fatalf("ignored vendor caller appeared in stdout: %q", stdout)
		}
		if !strings.Contains(stderr, "neighbors=0") {
			t.Fatalf("expected zero neighbors after ignore dir, got %q", stderr)
		}
	})

	t.Run("max file size skips oversized caller", func(t *testing.T) {
		repomapWriteFile(t, filepath.Join(dir, "small.go"), "package main\nfunc Small() {}\n")
		repomapWriteFile(t, filepath.Join(dir, "big.go"), "package main\nfunc Big() { Target() }\n"+strings.Repeat("// padding\n", 16))
		stdout, stderr, code := runWith(t, []string{
			"neighbors", "--root", dir, "--target", "Target",
			"--max-file-size", "64",
		})
		if code != 0 {
			t.Fatalf("exit code = %d, want 0, stderr=%q", code, stderr)
		}
		if strings.Contains(stdout, "big.go") {
			t.Fatalf("expected oversized caller omitted from stdout, got %q", stdout)
		}
		if !strings.Contains(stderr, "neighbors=") {
			t.Fatalf("missing neighbors summary: %q", stderr)
		}
	})
}

func TestSymbolQueryFlags(t *testing.T) {
	dir := t.TempDir()
	body := "package main\nfunc Target() {\n\treturn\n}\n" + strings.Repeat("// padding\n", 16)
	repomapWriteFile(t, filepath.Join(dir, "target.go"), body)

	t.Run("query override dir propagates compile failure", func(t *testing.T) {
		queryDir := writeCustomQuery(t, "go", "(not_a_go_node) @name.definition.function")
		_, stderr, code := runWith(t, []string{
			"symbol", "--root", dir, "--file", "target.go", "--symbol", "Target",
			"--query-override-dir", queryDir,
		})
		if code != 1 {
			t.Fatalf("exit code = %d, want 1, stderr=%q", code, stderr)
		}
		if !strings.Contains(stderr, "compile query") {
			t.Fatalf("stderr missing query compile failure: %q", stderr)
		}
	})

	t.Run("max file size rejects oversized file", func(t *testing.T) {
		_, stderr, code := runWith(t, []string{
			"symbol", "--root", dir, "--file", "target.go", "--symbol", "Target",
			"--max-file-size", "64",
		})
		if code != 1 {
			t.Fatalf("exit code = %d, want 1, stderr=%q", code, stderr)
		}
		if !strings.Contains(stderr, "exceeds limit 64") {
			t.Fatalf("stderr missing size limit failure: %q", stderr)
		}
	})
}
