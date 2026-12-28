package cli

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alecthomas/kong"
)

// hermetic keeps Options from reading the developer's real config and cache
// dirs. Calling it again within the same test keeps the existing directories.
func hermetic(t *testing.T) {
	t.Helper()
	if os.Getenv("OKF_MCP_TEST_HOME") != "" {
		return
	}
	dir := t.TempDir()
	t.Setenv("OKF_MCP_TEST_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(dir, "cache"))
	t.Setenv("GITHUB_TOKEN", "")
}

func parse(t *testing.T, args ...string) (*CLI, *kong.Context, error) {
	t.Helper()
	hermetic(t)

	var app CLI
	parser, err := kong.New(&app, Options()...)
	if err != nil {
		t.Fatalf("kong.New: %v", err)
	}
	kctx, err := parser.Parse(args)
	return &app, kctx, err
}

func TestParse_ServeIsDefaultCommand(t *testing.T) {
	// The container image and Helm chart invoke okf-mcp without a subcommand.
	for _, args := range [][]string{
		{"--transport=http", "--addr=:9000", "--packs=okf,crossplane", "--bundle=a=https://h/r.git//c?ref=x,y", "--bundle=b=/dir"},
		{"serve", "--transport=http", "--addr=:9000", "--packs=okf,crossplane", "--bundle=a=https://h/r.git//c?ref=x,y", "--bundle=b=/dir"},
	} {
		app, kctx, err := parse(t, args...)
		if err != nil {
			t.Fatalf("Parse(%v): %v", args, err)
		}
		if kctx.Command() != "serve" {
			t.Errorf("Command() = %q, want serve", kctx.Command())
		}
		if app.Serve.Transport != "http" || app.Serve.Addr != ":9000" {
			t.Errorf("Serve = %+v, want transport http on :9000", app.Serve)
		}
		if !slices.Equal(app.Serve.Packs, []string{"okf", "crossplane"}) {
			t.Errorf("Packs = %v", app.Serve.Packs)
		}
		// Commas inside a git URL must not split the value.
		want := []string{"a=https://h/r.git//c?ref=x,y", "b=/dir"}
		if !slices.Equal(app.Serve.Bundles, want) {
			t.Errorf("Bundles = %v, want %v", app.Serve.Bundles, want)
		}
	}
}

func TestParse_Defaults(t *testing.T) {
	app, _, err := parse(t)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if app.Serve.Transport != "stdio" || app.Serve.Addr != ":8000" || !slices.Equal(app.Serve.Packs, []string{"crossplane"}) {
		t.Errorf("Serve = %+v, want stdio, :8000, [crossplane]", app.Serve)
	}
	if !strings.HasSuffix(app.Serve.CacheDir, "okf-mcp") {
		t.Errorf("CacheDir = %q, want a path ending in okf-mcp", app.Serve.CacheDir)
	}
}

func TestLandingInfo(t *testing.T) {
	s := ServeCmd{Packs: []string{"okf"}, Bundles: []string{"xp=https://u:secret@h/r.git//catalog?ref=abc", "local=/dir"}}
	got := s.landingInfo().Bundles
	if len(got) != 2 || got[0].Repo != "https://h/r.git" || got[0].Ref != "abc" || got[1].Repo != "/dir" {
		t.Errorf("Bundles = %+v", got)
	}
	s.Packs = []string{"crossplane"}
	if got := s.landingInfo().Bundles; len(got) != 0 {
		t.Errorf("Bundles without okf pack = %+v, want none", got)
	}
}

func TestParse_Validate(t *testing.T) {
	if _, _, err := parse(t, "--packs=okf"); err == nil || !strings.Contains(err.Error(), "requires at least one --bundle") {
		t.Errorf("Parse(--packs=okf) error = %v, want bundle requirement", err)
	}
	if _, _, err := parse(t, "--packs=okf", "--bundle=x=/dir"); err != nil {
		t.Errorf("Parse with bundle: %v", err)
	}
}

// writeConfig writes a YAML config file and returns its path.
func writeConfig(t *testing.T, path, content string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func defaultConfigPath() string {
	return filepath.Join(configHome(), appName, "config.yaml")
}

func TestParse_ConfigFile(t *testing.T) {
	hermetic(t)
	// kong-yaml nests subcommand flags under the command name.
	writeConfig(t, defaultConfigPath(), "serve:\n  transport: http\n  addr: \":7000\"\n  packs: [okf, crossplane]\n  bundle:\n    - c=/dir\n")

	var app CLI
	parser, err := kong.New(&app, Options()...)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := parser.Parse([]string{"--addr=:7001"}); err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if app.Serve.Transport != "http" || !slices.Equal(app.Serve.Bundles, []string{"c=/dir"}) || !slices.Equal(app.Serve.Packs, []string{"okf", "crossplane"}) {
		t.Errorf("Serve = %+v, want values from the config file", app.Serve)
	}
	if app.Serve.Addr != ":7001" {
		t.Errorf("Addr = %q, want the flag to override the config file", app.Serve.Addr)
	}
}

func TestParse_ConfigFlag(t *testing.T) {
	hermetic(t)
	home := os.Getenv("HOME")
	writeConfig(t, defaultConfigPath(), "serve:\n  transport: http\n  addr: \":1111\"\n  packs: [crossplane]\n")
	explicit := writeConfig(t, filepath.Join(home, "explicit.yaml"), "serve:\n  addr: \":2222\"\n")

	// Absolute and relative paths.
	t.Chdir(home)
	for _, path := range []string{explicit, "explicit.yaml"} {
		// No subcommand: --config next to the default command must still run serve.
		app, kctx, err := parse(t, "--config", path)
		if err != nil {
			t.Fatalf("Parse(--config %s): %v", path, err)
		}
		if kctx.Command() != "serve" {
			t.Errorf("--config %s: Command() = %q, want serve", path, kctx.Command())
		}
		// Explicit file overrides the default file; unset keys fall through to it.
		if app.Serve.Addr != ":2222" || app.Serve.Transport != "http" {
			t.Errorf("--config %s: Serve = %+v, want addr :2222 and transport http", path, app.Serve)
		}
	}

	// A flag beats both files.
	app, _, err := parse(t, "--config", explicit, "--addr", ":3333")
	if err != nil {
		t.Fatal(err)
	}
	if app.Serve.Addr != ":3333" {
		t.Errorf("Addr = %q, want the flag to win over both config files", app.Serve.Addr)
	}
}

func TestParse_ConfigFlagExpandsHome(t *testing.T) {
	hermetic(t)
	// kong expands ~ against the account's home directory, not $HOME.
	u, err := user.Current()
	if err != nil {
		t.Skipf("no current user: %v", err)
	}
	_, _, err = parse(t, "--config", "~/okf-mcp-no-such-config.yaml")
	if err == nil || !strings.Contains(err.Error(), filepath.Join(u.HomeDir, "okf-mcp-no-such-config.yaml")) {
		t.Errorf("Parse error = %v, want ~ expanded to %s", err, u.HomeDir)
	}
}

func TestParse_MissingConfig(t *testing.T) {
	// A missing default file is fine (no file in the hermetic dirs).
	if _, _, err := parse(t); err != nil {
		t.Fatalf("Parse without config: %v", err)
	}
	// An explicitly requested file must exist.
	if _, _, err := parse(t, "--config", filepath.Join(t.TempDir(), "nope.yaml")); err == nil {
		t.Error("Parse with a missing --config succeeded, want error")
	}
}

func TestParse_ConfigFileSatisfiesValidate(t *testing.T) {
	hermetic(t)
	cfg := writeConfig(t, filepath.Join(t.TempDir(), "c.yaml"), "serve:\n  packs: [okf]\n  bundle:\n    - x=/dir\n")
	if _, _, err := parse(t, "--config", cfg); err != nil {
		t.Errorf("Parse: %v, want the config file's bundle to satisfy the okf validation", err)
	}
}

func TestParse_GeneratorsSkipServeValidation(t *testing.T) {
	hermetic(t)
	// The okf pack without bundles is invalid for serve, but not for other commands.
	cfg := writeConfig(t, filepath.Join(t.TempDir(), "c.yaml"), "serve:\n  packs: [okf]\n")
	for _, args := range [][]string{{"--config", cfg, "man"}, {"--config", cfg, "completion", "zsh"}} {
		if _, _, err := parse(t, args...); err != nil {
			t.Errorf("Parse(%v): %v", args, err)
		}
	}
	if _, _, err := parse(t, "--config", cfg, "serve"); err == nil {
		t.Error("Parse(serve) with okf and no bundle succeeded, want error")
	}
}

// generate runs a command through kong and returns what it wrote to stdout.
func generate(t *testing.T, args ...string) string {
	t.Helper()
	hermetic(t)

	var out strings.Builder
	var app CLI
	parser, err := kong.New(&app, append(Options(), kong.Writers(&out, io.Discard))...)
	if err != nil {
		t.Fatal(err)
	}
	kctx, err := parser.Parse(args)
	if err != nil {
		t.Fatalf("Parse(%v): %v", args, err)
	}
	if err := kctx.Run(); err != nil {
		t.Fatalf("Run(%v): %v", args, err)
	}
	return out.String()
}

func TestMan(t *testing.T) {
	out := generate(t, "man")
	for _, want := range []string{".TH OKF-MCP 1", "serve", "completion", "--config", "--bundle"} {
		if !strings.Contains(out, want) {
			t.Errorf("man page lacks %q", want)
		}
	}
}

func TestVersion(t *testing.T) {
	if out := generate(t, "version"); out != Version+"\n" {
		t.Errorf("version = %q, want %q", out, Version+"\n")
	}
}

func TestCompletion(t *testing.T) {
	for _, tc := range []struct {
		shell, marker string
		wants         []string
	}{
		{"bash", "# bash completion for okf-mcp", []string{"serve", "--bundle", "--config"}},
		{"zsh", "#compdef okf-mcp", []string{"serve", "--bundle", "--config"}},
		// fish spells long flags as "-l name".
		{"fish", "complete -c okf-mcp", []string{"serve", "-l bundle", "-l config"}},
	} {
		out := generate(t, "completion", tc.shell)
		for _, want := range append([]string{tc.marker}, tc.wants...) {
			if !strings.Contains(out, want) {
				t.Errorf("%s completion lacks %q", tc.shell, want)
			}
		}
	}

	if _, _, err := parse(t, "completion", "powershell"); err == nil {
		t.Error("completion powershell succeeded, want error for an unsupported shell")
	}
}

func TestXDGDirs(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("XDG variables are not used on Windows")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)

	t.Setenv("XDG_CONFIG_HOME", "/custom/config")
	t.Setenv("XDG_CACHE_HOME", "/custom/cache")
	if got := configHome(); got != "/custom/config" {
		t.Errorf("configHome() = %q, want XDG_CONFIG_HOME", got)
	}
	if got := cacheHome(); got != "/custom/cache" {
		t.Errorf("cacheHome() = %q, want XDG_CACHE_HOME", got)
	}

	// Relative values must be ignored, as must unset ones.
	t.Setenv("XDG_CONFIG_HOME", "relative/config")
	t.Setenv("XDG_CACHE_HOME", "")
	if got, want := configHome(), filepath.Join(home, ".config"); got != want {
		t.Errorf("configHome() = %q, want %q", got, want)
	}
	if got, want := cacheHome(), filepath.Join(home, ".cache"); got != want {
		t.Errorf("cacheHome() = %q, want %q", got, want)
	}
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().String()
}

// TestRun_BindsContextAndShutsDownGracefully runs the command through kong, so
// it covers the context and logger bindings main sets up.
func TestRun_BindsContextAndShutsDownGracefully(t *testing.T) {
	hermetic(t)
	addr := freeAddr(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var app CLI
	opts := append(Options(),
		kong.BindTo(ctx, (*context.Context)(nil)),
		kong.Bind(slog.New(slog.NewTextHandler(io.Discard, nil))),
	)
	parser, err := kong.New(&app, opts...)
	if err != nil {
		t.Fatal(err)
	}
	kctx, err := parser.Parse([]string{"serve", "--transport=http", "--addr=" + addr, "--cache-dir=" + t.TempDir()})
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- kctx.Run() }()

	url := fmt.Sprintf("http://%s/readyz", addr)
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, err := http.Get(url) //nolint:gosec,noctx // local test server
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("server not ready: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}

	// The landing page sits at the root only; other paths must still 404.
	for path, want := range map[string]int{"/": http.StatusOK, "/nope": http.StatusNotFound} {
		resp, err := http.Get(fmt.Sprintf("http://%s%s", addr, path)) //nolint:gosec,noctx // local test server
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("GET %s = %d, want %d", path, resp.StatusCode, want)
		}
	}

	// Spare client connections that never sent a request stall Shutdown for 5s.
	http.DefaultClient.CloseIdleConnections()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run after cancel = %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after context cancel")
	}
}
