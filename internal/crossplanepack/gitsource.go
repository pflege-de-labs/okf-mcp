package crossplanepack

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// GitSourceError is raised when a local Git source snapshot cannot satisfy a
// request.
type GitSourceError struct {
	msg string
	err error
}

func (e *GitSourceError) Error() string { return e.msg }
func (e *GitSourceError) Unwrap() error { return e.err }

func gitSourceErrorf(format string, args ...any) error {
	return &GitSourceError{msg: fmt.Sprintf(format, args...)}
}

// GitSnapshot is an immutable, locally cached provider source snapshot.
type GitSnapshot struct {
	Path   string
	Commit string
}

var repositoryComponent = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
var commitPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)

// refPattern keeps refs from being parsed as git options.
var refPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/+-]*$`)

// GitSourceCache fetches immutable provider tags once and serves files from
// local bare Git snapshots, avoiding a checkout.
//
// Snapshot locking uses an in-process mutex per snapshot path rather than a
// file lock: okf-mcp runs as a single process, so cross-process locking
// (which the ported Python used flock for) isn't needed.
type GitSourceCache struct {
	cacheDir   string
	timeout    time.Duration
	gitBaseURL string

	locksMu sync.Mutex
	locks   map[string]*sync.Mutex
}

// NewGitSourceCache returns a cache rooted at cacheDir.
func NewGitSourceCache(cacheDir string, timeout time.Duration, gitBaseURL string) *GitSourceCache {
	return &GitSourceCache{
		cacheDir:   cacheDir,
		timeout:    timeout,
		gitBaseURL: strings.TrimRight(gitBaseURL, "/"),
		locks:      make(map[string]*sync.Mutex),
	}
}

// ListFiles lists blob paths below prefix in one cached provider snapshot.
func (g *GitSourceCache) ListFiles(ctx context.Context, repository, ref, prefix string) ([]string, error) {
	snapshot, err := g.snapshot(ctx, repository, ref)
	if err != nil {
		return nil, err
	}

	out, err := g.git(ctx, snapshot.Path, "ls-tree", "-r", "--name-only", snapshot.Commit, "--", prefix)
	if err != nil {
		return nil, gitSourceErrorf("list files in %s@%s: %v", repository, ref, err)
	}

	var paths []string
	for line := range strings.SplitSeq(out, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			paths = append(paths, line)
		}
	}
	sort.Strings(paths)
	return paths, nil
}

// FileNotFoundError is returned by ReadFile when path doesn't exist in the
// snapshot.
type FileNotFoundError struct {
	Path string
}

func (e *FileNotFoundError) Error() string { return fmt.Sprintf("file not found: %s", e.Path) }

// ReadFile reads one file from a cached provider snapshot without a
// checkout.
func (g *GitSourceCache) ReadFile(ctx context.Context, repository, ref, path string) ([]byte, error) {
	snapshot, err := g.snapshot(ctx, repository, ref)
	if err != nil {
		return nil, err
	}

	out, err := g.gitBytes(ctx, snapshot.Path, "show", fmt.Sprintf("%s:%s", snapshot.Commit, path))
	if err != nil {
		if strings.Contains(err.Error(), "does not exist") || strings.Contains(err.Error(), "exists on disk, but not in") {
			return nil, &FileNotFoundError{Path: path}
		}
		return nil, gitSourceErrorf("read %s from %s@%s: %v", path, repository, ref, err)
	}
	return out, nil
}

func (g *GitSourceCache) snapshot(ctx context.Context, repository, ref string) (GitSnapshot, error) {
	owner, name, err := repositoryParts(repository)
	if err != nil {
		return GitSnapshot{}, err
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return GitSnapshot{}, gitSourceErrorf("ref must not be empty")
	}
	if !refPattern.MatchString(ref) {
		return GitSnapshot{}, gitSourceErrorf("invalid ref: %s", ref)
	}

	snapshotPath := g.snapshotPath(owner, name, ref)
	if cached, ok, err := g.readSnapshot(snapshotPath); err != nil {
		return GitSnapshot{}, err
	} else if ok {
		return cached, nil
	}

	lock := g.lockFor(snapshotPath)
	lock.Lock()
	defer lock.Unlock()

	if cached, ok, err := g.readSnapshot(snapshotPath); err != nil {
		return GitSnapshot{}, err
	} else if ok {
		return cached, nil
	}
	return g.cloneSnapshot(ctx, repository, ref, snapshotPath)
}

func (g *GitSourceCache) lockFor(snapshotPath string) *sync.Mutex {
	g.locksMu.Lock()
	defer g.locksMu.Unlock()
	lock, ok := g.locks[snapshotPath]
	if !ok {
		lock = &sync.Mutex{}
		g.locks[snapshotPath] = lock
	}
	return lock
}

func (g *GitSourceCache) cloneSnapshot(ctx context.Context, repository, ref, snapshotPath string) (GitSnapshot, error) {
	if err := os.MkdirAll(filepath.Dir(snapshotPath), 0o750); err != nil {
		return GitSnapshot{}, gitSourceErrorf("create cache dir: %v", err)
	}

	tmpDir, err := os.MkdirTemp(filepath.Dir(snapshotPath), "."+filepath.Base(snapshotPath)+".")
	if err != nil {
		return GitSnapshot{}, gitSourceErrorf("create temp dir: %v", err)
	}
	defer os.RemoveAll(tmpDir)

	sourceURL := fmt.Sprintf("%s/%s.git", g.gitBaseURL, repository)
	tagRef := "refs/tags/" + ref

	listing, err := g.git(ctx, "", "ls-remote", sourceURL, tagRef)
	if err != nil {
		return GitSnapshot{}, gitSourceErrorf("could not fetch %s@%s into the local Git cache: %v", repository, ref, err)
	}
	if strings.TrimSpace(listing) == "" {
		return GitSnapshot{}, gitSourceErrorf("provider version is not a Git tag: %s", ref)
	}

	if _, err := g.git(ctx, "", "clone", "--bare", "--branch", ref, "--depth", "1", "--single-branch", sourceURL, tmpDir); err != nil {
		return GitSnapshot{}, gitSourceErrorf("could not fetch %s@%s into the local Git cache: %v", repository, ref, err)
	}

	commit, err := g.git(ctx, tmpDir, "rev-parse", tagRef+"^{commit}")
	if err != nil {
		return GitSnapshot{}, gitSourceErrorf("could not resolve %s@%s: %v", repository, ref, err)
	}
	commit = strings.TrimSpace(commit)

	metadata, err := json.Marshal(map[string]any{
		"commit":        commit,
		"fetched_at":    time.Now().Unix(),
		"repository":    repository,
		"requested_ref": ref,
	})
	if err != nil {
		return GitSnapshot{}, gitSourceErrorf("marshal snapshot metadata: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "metadata.json"), metadata, 0o600); err != nil {
		return GitSnapshot{}, gitSourceErrorf("write snapshot metadata: %v", err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "complete"), nil, 0o600); err != nil {
		return GitSnapshot{}, gitSourceErrorf("write snapshot marker: %v", err)
	}

	if err := os.Rename(tmpDir, snapshotPath); err != nil {
		return GitSnapshot{}, gitSourceErrorf("finalize snapshot: %v", err)
	}
	return GitSnapshot{Path: snapshotPath, Commit: commit}, nil
}

func (g *GitSourceCache) readSnapshot(snapshotPath string) (GitSnapshot, bool, error) {
	if _, err := os.Stat(filepath.Join(snapshotPath, "complete")); err != nil {
		return GitSnapshot{}, false, nil
	}
	raw, err := os.ReadFile(filepath.Join(snapshotPath, "metadata.json")) // #nosec G304 -- path built from validated repository parts and a ref digest
	if err != nil {
		return GitSnapshot{}, false, nil
	}

	var metadata struct {
		Commit string `json:"commit"`
	}
	if err := json.Unmarshal(raw, &metadata); err != nil {
		return GitSnapshot{}, false, gitSourceErrorf("cached Git snapshot is invalid: %s", snapshotPath)
	}
	if !commitPattern.MatchString(metadata.Commit) {
		return GitSnapshot{}, false, gitSourceErrorf("cached Git snapshot has an invalid commit: %s", snapshotPath)
	}
	return GitSnapshot{Path: snapshotPath, Commit: metadata.Commit}, true, nil
}

func (g *GitSourceCache) snapshotPath(owner, name, ref string) string {
	digest := sha256.Sum256([]byte(ref))
	refDigest := hex.EncodeToString(digest[:])[:16]
	return filepath.Join(g.cacheDir, "provider-sources", owner, name, refDigest)
}

func (g *GitSourceCache) git(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := g.gitBytes(ctx, dir, args...)
	return string(out), err
}

func (g *GitSourceCache) gitBytes(ctx context.Context, dir string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, g.timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "git", args...) // #nosec G204 -- fixed binary, no shell; repository and ref are validated
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return nil, fmt.Errorf("git %s: %s", strings.Join(args, " "), strings.TrimSpace(string(exitErr.Stderr)))
		}
		return nil, fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return out, nil
}

func repositoryParts(repository string) (owner, name string, err error) {
	parts := strings.Split(repository, "/")
	if len(parts) != 2 || !repositoryComponent.MatchString(parts[0]) || !repositoryComponent.MatchString(parts[1]) {
		return "", "", fmt.Errorf("repository must have the form 'owner/name', got %q", repository)
	}
	return parts[0], parts[1], nil
}
