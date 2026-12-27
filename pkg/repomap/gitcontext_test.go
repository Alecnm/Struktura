package repomap

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/alecnm/struktura/pkg/model"
)

func fileTagRank(result model.MapResult, file string) float64 {
	for _, ranked := range result.RankedTags {
		if ranked.File == file {
			return ranked.Rank
		}
	}
	return 0
}

func TestGenerateRepoMapChangedFilesBoostAndDeterminism(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "a.go"), "package main\nfunc Alpha() { Beta() }\n")
	writeFile(t, filepath.Join(root, "b.go"), "package main\nfunc Beta() { Alpha() }\n")

	base, baseReport, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("baseline GenerateRepoMap returned error: %v", err)
	}
	if len(baseReport.ChangedFiles) != 0 {
		t.Fatalf("baseline ChangedFiles = %v, want empty", baseReport.ChangedFiles)
	}
	if baseRankA, baseRankB := fileTagRank(base, "a.go"), fileTagRank(base, "b.go"); baseRankA != baseRankB {
		t.Fatalf("baseline fixture ranks should be equal: a=%.12f b=%.12f", baseRankA, baseRankB)
	}

	input := Input{
		Root:         root,
		TokenLimit:   8192,
		ChangedFiles: []string{" b.go ", "./b.go", "b.go"},
	}
	input.Tokenizer = stubTokenizer{}
	changed, changedReport, err := GenerateRepoMap(context.Background(), input)
	if err != nil {
		t.Fatalf("changed GenerateRepoMap returned error: %v", err)
	}
	wantChanged := []string{"b.go"}
	if !reflect.DeepEqual(changedReport.ChangedFiles, wantChanged) || !reflect.DeepEqual(changed.ChangedFiles, wantChanged) {
		t.Fatalf("ChangedFiles mismatch: report=%v result=%v want=%v", changedReport.ChangedFiles, changed.ChangedFiles, wantChanged)
	}
	if fileTagRank(changed, "b.go") <= fileTagRank(changed, "a.go") {
		t.Fatalf("changed b.go should outrank a.go: a=%.12f b=%.12f", fileTagRank(changed, "a.go"), fileTagRank(changed, "b.go"))
	}
	if fileTagRank(changed, "b.go") <= fileTagRank(base, "b.go") {
		t.Fatalf("changed b.go rank did not increase: base=%.12f changed=%.12f", fileTagRank(base, "b.go"), fileTagRank(changed, "b.go"))
	}
	if strings.Index(changedReport.RenderedMap, "b.go:") > strings.Index(changedReport.RenderedMap, "a.go:") {
		t.Fatalf("changed b.go should render before a.go:\n%s", changedReport.RenderedMap)
	}
	if changedReport.RenderedMap == baseReport.RenderedMap {
		t.Fatal("expected changed-file map output to differ from baseline")
	}

	repeat, repeatReport, err := GenerateRepoMap(context.Background(), input)
	if err != nil {
		t.Fatalf("repeat GenerateRepoMap returned error: %v", err)
	}
	if !reflect.DeepEqual(changed, repeat) || changedReport.RenderedMap != repeatReport.RenderedMap {
		t.Fatal("changed-file map output is not deterministic")
	}

	unchanged, unchangedReport, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		TokenLimit: 8192,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("unchanged GenerateRepoMap returned error: %v", err)
	}
	if !reflect.DeepEqual(unchanged, base) || unchangedReport.RenderedMap != baseReport.RenderedMap {
		t.Fatal("empty changed inputs should preserve baseline output")
	}
}

func setupRepomapGitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git executable not available")
	}
	root := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", root}, args...)...)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, output)
		}
	}
	run("init", "-q")
	run("config", "user.email", "test@example.com")
	run("config", "user.name", "Test")
	writeFile(t, filepath.Join(root, "a.go"), "package main\nfunc Alpha() {}\n")
	writeFile(t, filepath.Join(root, "b.go"), "package main\nfunc Beta() {}\n")
	run("add", ".")
	run("commit", "-qm", "init")
	return root
}

func TestGenerateRepoMapGitChangedMatchesExplicitChangedFiles(t *testing.T) {
	t.Parallel()

	root := setupRepomapGitRepo(t)
	writeFile(t, filepath.Join(root, "b.go"), "package main\nfunc BetaChanged() {}\n")

	gitResult, gitReport, err := GenerateRepoMap(context.Background(), Input{
		Root:       root,
		TokenLimit: 8192,
		GitChanged: true,
		Tokenizer:  stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("git-changed GenerateRepoMap returned error: %v", err)
	}
	if !reflect.DeepEqual(gitReport.ChangedFiles, []string{"b.go"}) {
		t.Fatalf("git ChangedFiles = %v, want [b.go]", gitReport.ChangedFiles)
	}
	explicitResult, explicitReport, err := GenerateRepoMap(context.Background(), Input{
		Root:         root,
		TokenLimit:   8192,
		ChangedFiles: []string{"b.go"},
		Tokenizer:    stubTokenizer{},
	})
	if err != nil {
		t.Fatalf("explicit-changed GenerateRepoMap returned error: %v", err)
	}
	if gitReport.RenderedMap != explicitReport.RenderedMap || !reflect.DeepEqual(gitResult.RankedTags, explicitResult.RankedTags) {
		t.Fatal("git-changed map should match explicit changed-files map")
	}

	nonGitRoot := t.TempDir()
	writeFile(t, filepath.Join(nonGitRoot, "a.go"), "package main\nfunc Alpha() {}\n")
	if _, _, err := GenerateRepoMap(context.Background(), Input{
		Root:       nonGitRoot,
		TokenLimit: 1000,
		GitChanged: true,
		Tokenizer:  stubTokenizer{},
	}); err == nil {
		t.Fatal("expected error for GitChanged outside git repository")
	}
}

func TestNeighborhoodChatAndChangedHints(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "target.go"), "package main\nfunc Target() {}\n")
	writeFile(t, filepath.Join(root, "a_caller.go"), "package main\nfunc CallerA() { Target() }\n")
	writeFile(t, filepath.Join(root, "b_caller.go"), "package main\nfunc CallerB() { Target() }\n")

	base, err := NeighborhoodWithRequest(context.Background(), model.NeighborhoodRequest{
		Root:        root,
		Target:      "Target",
		Hops:        1,
		TokenBudget: 10000,
	})
	if err != nil {
		t.Fatalf("baseline NeighborhoodWithRequest returned error: %v", err)
	}
	if len(base.Items) != 2 || base.Items[0].Weight != base.Items[1].Weight {
		t.Fatalf("baseline caller weights should be equal: %#v", base.Items)
	}

	changedReq := model.NeighborhoodRequest{
		Root:         root,
		Target:       "Target",
		Hops:         1,
		TokenBudget:  10000,
		ChangedFiles: []string{" b_caller.go ", "./b_caller.go"},
	}
	changed, err := NeighborhoodWithRequest(context.Background(), changedReq)
	if err != nil {
		t.Fatalf("changed NeighborhoodWithRequest returned error: %v", err)
	}
	if !reflect.DeepEqual(changed.ChangedFiles, []string{"b_caller.go"}) {
		t.Fatalf("ChangedFiles = %v, want [b_caller.go]", changed.ChangedFiles)
	}
	if changed.Items[0].File != "b_caller.go" || changed.Items[0].Weight <= changed.Items[1].Weight {
		t.Fatalf("changed caller should be first and boosted: %#v", changed.Items)
	}
	if changed.Items[0].Weight <= changed.Items[1].Weight*1.0 {
		t.Fatalf("changed caller weight should exceed unchanged caller: %#v", changed.Items)
	}

	chat, err := NeighborhoodWithRequest(context.Background(), model.NeighborhoodRequest{
		Root:        root,
		Target:      "Target",
		Hops:        1,
		TokenBudget: 10000,
		ChatFiles:   []string{"a_caller.go"},
	})
	if err != nil {
		t.Fatalf("chat NeighborhoodWithRequest returned error: %v", err)
	}
	if chat.Items[0].File != "a_caller.go" || chat.Items[0].Weight <= changed.Items[0].Weight {
		t.Fatalf("chat caller should outrank changed caller: chat=%#v changed=%#v", chat.Items, changed.Items)
	}

	idx, err := NewIndex(root, IndexOptions{})
	if err != nil {
		t.Fatalf("NewIndex returned error: %v", err)
	}
	defer idx.Close()
	indexed, err := idx.NeighborhoodWithRequest(context.Background(), changedReq)
	if err != nil {
		t.Fatalf("Index.NeighborhoodWithRequest returned error: %v", err)
	}
	if !reflect.DeepEqual(indexed, changed) {
		t.Fatalf("indexed hint response mismatch\n got: %#v\nwant: %#v", indexed, changed)
	}
	repeat, err := idx.NeighborhoodWithRequest(context.Background(), changedReq)
	if err != nil {
		t.Fatalf("repeat Index.NeighborhoodWithRequest returned error: %v", err)
	}
	if !reflect.DeepEqual(repeat, indexed) {
		t.Fatal("neighborhood hint output is not deterministic")
	}
}

func TestNeighborhoodGitChangedErrorOnNonRepository(t *testing.T) {
	t.Parallel()

	root := t.TempDir()
	writeFile(t, filepath.Join(root, "target.go"), "package main\nfunc Target() {}\n")
	_, err := NeighborhoodWithRequest(context.Background(), model.NeighborhoodRequest{
		Root:        root,
		Target:      "Target",
		Hops:        1,
		TokenBudget: 1000,
		GitChanged:  true,
	})
	if err == nil {
		t.Fatal("expected error for GitChanged outside git repository")
	}
	if _, statErr := os.Stat(root); statErr != nil {
		t.Fatalf("root disappeared: %v", statErr)
	}
}
