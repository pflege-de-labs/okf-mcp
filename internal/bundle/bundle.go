// Package bundle resolves OKF bundle specifications to local directories,
// fetching git-hosted bundles into a local cache.
package bundle

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// refPattern keeps refs from being parsed as git options.
var refPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/+-]*$`)

var commitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

// Spec names a bundle and where to load it from.
//
// Source is either a local directory or a git URL in go-getter style:
// https://github.com/owner/repo.git//sub/dir?ref=<commit, tag, or branch>.
type Spec struct {
	Name   string
	Source string
}

// ParseSpec parses "name=source".
func ParseSpec(s string) (Spec, error) {
	name, source, ok := strings.Cut(s, "=")
	if !ok || name == "" || source == "" {
		return Spec{}, fmt.Errorf("invalid bundle %q, want name=source", s)
	}
	return Spec{Name: name, Source: source}, nil
}

// Location describes the source for display: repository without credentials,
// bundle directory, and ref for git sources, or just the directory otherwise.
func (s Spec) Location() (repo, subdir, ref string) {
	src, isGit, err := parseGitSource(s.Source)
	if !isGit {
		return s.Source, "", ""
	}
	if err != nil {
		return "", "", ""
	}
	u, err := url.Parse(src.repo)
	if err != nil {
		return "", "", ""
	}
	u.User = nil
	return u.String(), src.subdir, src.ref
}

// gitSource is a parsed git bundle source.
type gitSource struct {
	repo   string
	ref    string
	subdir string
}

func parseGitSource(source string) (gitSource, bool, error) {
	if !strings.Contains(source, "://") {
		return gitSource{}, false, nil
	}
	u, err := url.Parse(source)
	if err != nil {
		return gitSource{}, true, fmt.Errorf("parse %q: %w", source, err)
	}
	if u.Scheme != "https" && u.Scheme != "ssh" {
		return gitSource{}, true, fmt.Errorf("unsupported scheme %q in %q, want https or ssh", u.Scheme, source)
	}

	ref := u.Query().Get("ref")
	if ref == "" {
		ref = "HEAD"
	}
	if !refPattern.MatchString(ref) {
		return gitSource{}, true, fmt.Errorf("invalid ref %q", ref)
	}

	repoPath, subdir, _ := strings.Cut(u.Path, "//")
	subdir = path.Clean("/" + subdir)[1:]
	u.Path = repoPath
	u.RawQuery = ""
	u.Fragment = ""
	return gitSource{repo: u.String(), ref: ref, subdir: subdir}, true, nil
}

// Fetcher resolves specs, caching git checkouts under CacheDir.
type Fetcher struct {
	CacheDir string
	Timeout  time.Duration
}

// Resolve returns the local directory holding the bundle's documents.
func (f *Fetcher) Resolve(ctx context.Context, spec Spec) (string, error) {
	src, isGit, err := parseGitSource(spec.Source)
	if err != nil {
		return "", fmt.Errorf("bundle %s: %w", spec.Name, err)
	}
	if !isGit {
		return spec.Source, nil
	}

	checkout, err := f.checkout(ctx, src)
	if err != nil {
		return "", fmt.Errorf("bundle %s: %w", spec.Name, err)
	}
	dir := filepath.Join(checkout, filepath.FromSlash(src.subdir))
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return "", fmt.Errorf("bundle %s: %q not found in %s@%s", spec.Name, src.subdir, src.repo, src.ref)
	}
	return dir, nil
}

// checkout returns a working tree of src, reusing the cache for pinned commits.
func (f *Fetcher) checkout(ctx context.Context, src gitSource) (string, error) {
	digest := sha256.Sum256([]byte(src.repo + "\x00" + src.ref))
	base := filepath.Join(f.CacheDir, "okf-bundles", hex.EncodeToString(digest[:])[:16])
	dir := filepath.Join(base, "tree")
	marker := filepath.Join(base, "complete")

	// Commits are immutable; branches and tags are refetched on every start.
	if commitPattern.MatchString(src.ref) {
		if _, err := os.Stat(marker); err == nil {
			return dir, nil
		}
	}

	if err := os.MkdirAll(base, 0o750); err != nil {
		return "", fmt.Errorf("create cache dir: %w", err)
	}
	tmp, err := os.MkdirTemp(base, ".fetch-")
	if err != nil {
		return "", fmt.Errorf("create temp dir: %w", err)
	}
	defer os.RemoveAll(tmp)

	steps := [][]string{
		{"init", "-q"},
		{"remote", "add", "origin", src.repo},
		{"fetch", "-q", "--depth", "1", "origin", src.ref},
		{"-c", "advice.detachedHead=false", "checkout", "-q", "--detach", "FETCH_HEAD"},
	}
	for _, args := range steps {
		if err := f.git(ctx, tmp, args...); err != nil {
			return "", err
		}
	}

	if err := os.Remove(marker); err != nil && !os.IsNotExist(err) {
		return "", fmt.Errorf("reset cache marker: %w", err)
	}
	if err := os.RemoveAll(dir); err != nil {
		return "", fmt.Errorf("replace cached checkout: %w", err)
	}
	if err := os.Rename(tmp, dir); err != nil {
		return "", fmt.Errorf("finalize checkout: %w", err)
	}
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		return "", fmt.Errorf("write cache marker: %w", err)
	}
	return dir, nil
}

func (f *Fetcher) git(ctx context.Context, dir string, args ...string) error {
	ctx, cancel := context.WithTimeout(ctx, f.Timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "git", args...) // #nosec G204 -- fixed binary, no shell; URL scheme and ref are validated
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("git %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}
