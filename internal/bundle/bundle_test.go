package bundle

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseSpec(t *testing.T) {
	spec, err := ParseSpec("xp=https://github.com/o/r.git//catalog?ref=main")
	if err != nil {
		t.Fatalf("ParseSpec: %v", err)
	}
	if spec.Name != "xp" || spec.Source != "https://github.com/o/r.git//catalog?ref=main" {
		t.Errorf("spec = %+v", spec)
	}

	for _, s := range []string{"", "xp", "=src", "xp="} {
		if _, err := ParseSpec(s); err == nil {
			t.Errorf("ParseSpec(%q) succeeded, want error", s)
		}
	}
}

func TestParseGitSource(t *testing.T) {
	cases := []struct {
		in   string
		want gitSource
		git  bool
		err  bool
	}{
		{in: "/bundles/xp"},
		{in: "relative/dir"},
		{in: "https://github.com/o/r.git//catalog?ref=v1.0", git: true, want: gitSource{repo: "https://github.com/o/r.git", ref: "v1.0", subdir: "catalog"}},
		{in: "https://github.com/o/r.git", git: true, want: gitSource{repo: "https://github.com/o/r.git", ref: "HEAD"}},
		{in: "https://github.com/o/r.git//../../etc?ref=main", git: true, want: gitSource{repo: "https://github.com/o/r.git", ref: "main", subdir: "etc"}},
		{in: "https://github.com/o/r.git?ref=--upload-pack=x", git: true, err: true},
		{in: "http://github.com/o/r.git", git: true, err: true},
		{in: "file:///tmp/r", git: true, err: true},
	}
	for _, tc := range cases {
		got, git, err := parseGitSource(tc.in)
		if git != tc.git || (err != nil) != tc.err || (!tc.err && got != tc.want) {
			t.Errorf("parseGitSource(%q) = %+v, %v, %v; want %+v, %v, err=%v", tc.in, got, git, err, tc.want, tc.git, tc.err)
		}
	}
}

func TestSpecLocation(t *testing.T) {
	cases := []struct{ in, repo, subdir, ref string }{
		{"/bundles/xp", "/bundles/xp", "", ""},
		{"https://github.com/o/r.git//catalog?ref=v1.0", "https://github.com/o/r.git", "catalog", "v1.0"},
		// Credentials must never reach the landing page.
		{"https://user:secret@github.com/o/r.git?ref=main", "https://github.com/o/r.git", "", "main"},
		{"http://github.com/o/r.git", "", "", ""},
	}
	for _, tc := range cases {
		repo, subdir, ref := Spec{Name: "xp", Source: tc.in}.Location()
		if repo != tc.repo || subdir != tc.subdir || ref != tc.ref {
			t.Errorf("Location(%q) = %q, %q, %q; want %q, %q, %q", tc.in, repo, subdir, ref, tc.repo, tc.subdir, tc.ref)
		}
	}
}

func TestResolve_LocalPath(t *testing.T) {
	f := &Fetcher{CacheDir: t.TempDir(), Timeout: time.Minute}
	dir, err := f.Resolve(context.Background(), Spec{Name: "xp", Source: "/bundles/xp"})
	if err != nil || dir != "/bundles/xp" {
		t.Fatalf("Resolve = %q, %v; want /bundles/xp", dir, err)
	}
}

// setupRepo creates a git repo with catalog/doc.md and returns its path and HEAD commit.
func setupRepo(t *testing.T) (string, string) {
	t.Helper()
	repo := t.TempDir()
	run := func(args ...string) string {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=test", "GIT_COMMITTER_EMAIL=test@example.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}

	run("init", "-q", "-b", "main")
	if err := os.MkdirAll(filepath.Join(repo, "catalog"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "catalog", "doc.md"), []byte("---\ntype: concept\n---\nbody\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	run("add", ".")
	run("commit", "-q", "-m", "initial")
	return repo, run("rev-parse", "HEAD")
}

func TestCheckout(t *testing.T) {
	repo, commit := setupRepo(t)
	f := &Fetcher{CacheDir: t.TempDir(), Timeout: time.Minute}
	ctx := context.Background()

	for _, ref := range []string{"main", commit} {
		dir, err := f.checkout(ctx, gitSource{repo: repo, ref: ref})
		if err != nil {
			t.Fatalf("checkout(%s): %v", ref, err)
		}
		if _, err := os.Stat(filepath.Join(dir, "catalog", "doc.md")); err != nil {
			t.Fatalf("checkout(%s): %v", ref, err)
		}
	}

	// A pinned commit is served from the cache, even if the remote is gone.
	if err := os.RemoveAll(repo); err != nil {
		t.Fatal(err)
	}
	if _, err := f.checkout(ctx, gitSource{repo: repo, ref: commit}); err != nil {
		t.Fatalf("cached checkout: %v", err)
	}
	if _, err := f.checkout(ctx, gitSource{repo: repo, ref: "main"}); err == nil {
		t.Fatal("branch checkout without remote succeeded, want refetch error")
	}
}
