package gitcontext

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
)

func runGitCommand(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, output)
	}
}

func setupGitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git executable not available")
	}
	root := t.TempDir()
	runGitCommand(t, root, "init", "-q")
	runGitCommand(t, root, "config", "user.email", "test@example.com")
	runGitCommand(t, root, "config", "user.name", "Test")
	write := func(rel, content string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("mkdir %s: %v", rel, err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatalf("write %s: %v", rel, err)
		}
	}
	write("a.txt", "a\n")
	write("b.txt", "b\n")
	write("deleted.txt", "gone\n")
	runGitCommand(t, root, "add", ".")
	runGitCommand(t, root, "commit", "-qm", "init")
	return root
}

func TestChangedFilesListsStagedUnstagedAndUntracked(t *testing.T) {
	root := setupGitRepo(t)
	if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte("changed\n"), 0o644); err != nil {
		t.Fatalf("modify a: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "b.txt"), []byte("staged\n"), 0o644); err != nil {
		t.Fatalf("modify b: %v", err)
	}
	runGitCommand(t, root, "add", "b.txt")
	if err := os.MkdirAll(filepath.Join(root, "sub"), 0o755); err != nil {
		t.Fatalf("mkdir sub: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "sub", "c.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatalf("write sub/c: %v", err)
	}
	if err := os.Remove(filepath.Join(root, "deleted.txt")); err != nil {
		t.Fatalf("remove deleted: %v", err)
	}

	got, err := ChangedFiles(context.Background(), root)
	if err != nil {
		t.Fatalf("ChangedFiles returned error: %v", err)
	}
	want := []string{"a.txt", "b.txt", "sub/c.txt"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ChangedFiles = %v, want %v", got, want)
	}

	subGot, err := ChangedFiles(context.Background(), filepath.Join(root, "sub"))
	if err != nil {
		t.Fatalf("ChangedFiles(sub) returned error: %v", err)
	}
	if !reflect.DeepEqual(subGot, []string{"c.txt"}) {
		t.Fatalf("ChangedFiles(sub) = %v, want [c.txt]", subGot)
	}
}

func TestChangedFilesOutsideRepositoryErrors(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git executable not available")
	}
	_, err := ChangedFiles(context.Background(), t.TempDir())
	if err == nil {
		t.Fatal("expected error outside git repository")
	}
}

func TestChangedFilesCancelledContext(t *testing.T) {
	root := setupGitRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ChangedFiles(ctx, root); err == nil {
		t.Fatal("expected error for cancelled context")
	}
}
