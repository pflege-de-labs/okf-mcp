package crossplanepack

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// setupLocalRepo creates owner/repo.git under baseDir with one file and one
// tag, so tests can exercise GitSourceCache without network access.
func setupLocalRepo(t *testing.T, baseDir string) {
	t.Helper()
	repoDir := filepath.Join(baseDir, "owner", "repo.git")
	if err := os.MkdirAll(filepath.Join(repoDir, "package", "crds"), 0o755); err != nil {
		t.Fatal(err)
	}

	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repoDir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}

	run("init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repoDir, "package", "crds", "example.yaml"), []byte("kind: CustomResourceDefinition\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-q", "-m", "initial")
	run("tag", "-a", "v1.2.3", "-m", "v1.2.3")
}

func TestGitSourceCache_ListAndReadFile(t *testing.T) {
	baseDir := t.TempDir()
	setupLocalRepo(t, baseDir)

	cache := NewGitSourceCache(t.TempDir(), 10*time.Second, baseDir)
	ctx := context.Background()

	files, err := cache.ListFiles(ctx, "owner/repo", "v1.2.3", "package/crds/")
	if err != nil {
		t.Fatalf("ListFiles: %v", err)
	}
	if len(files) != 1 || files[0] != "package/crds/example.yaml" {
		t.Fatalf("ListFiles = %v, want [package/crds/example.yaml]", files)
	}

	content, err := cache.ReadFile(ctx, "owner/repo", "v1.2.3", "package/crds/example.yaml")
	if err != nil {
		t.Fatalf("ReadFile: %v", err)
	}
	if string(content) != "kind: CustomResourceDefinition\n" {
		t.Fatalf("ReadFile = %q", content)
	}

	// Second call should hit the cached snapshot rather than re-cloning.
	if _, err := cache.ReadFile(ctx, "owner/repo", "v1.2.3", "package/crds/example.yaml"); err != nil {
		t.Fatalf("ReadFile (cached): %v", err)
	}
}

func TestGitSourceCache_ReadFile_NotFound(t *testing.T) {
	baseDir := t.TempDir()
	setupLocalRepo(t, baseDir)

	cache := NewGitSourceCache(t.TempDir(), 10*time.Second, baseDir)
	ctx := context.Background()

	_, err := cache.ReadFile(ctx, "owner/repo", "v1.2.3", "does/not/exist.yaml")
	if _, ok := errors.AsType[*FileNotFoundError](err); !ok {
		t.Fatalf("ReadFile error = %v, want FileNotFoundError", err)
	}
}

func TestGitSourceCache_ReadFile_InvalidRef(t *testing.T) {
	cache := NewGitSourceCache(t.TempDir(), 10*time.Second, t.TempDir())

	for _, ref := range []string{"--upload-pack=touch /tmp/pwned", "-v1", "v1 v2", "../v1"} {
		_, err := cache.ReadFile(context.Background(), "owner/repo", ref, "x")
		if err == nil || !strings.Contains(err.Error(), "invalid ref") {
			t.Errorf("ReadFile(ref=%q) error = %v, want invalid ref", ref, err)
		}
	}
}
