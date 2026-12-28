//go:build linux

package mcp

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

var cacheEnvironmentKeys = []string{"npm_config_cache", "UV_CACHE_DIR", "UV_TOOL_DIR", "UV_PYTHON_INSTALL_DIR"}

func cacheFixture(t *testing.T) string {
	t.Helper()
	root, err := os.MkdirTemp("/var/tmp", "stdio-cache-test-")
	if err != nil {
		t.Fatal(err)
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "data")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.EnvHome, home)
	cacheEnvironmentEnforce(t, home)
	return home
}

func cacheEnv(t *testing.T, name string, cfg config.MCPServerConfig) map[string]string {
	t.Helper()
	env, err := buildStdioServerEnv(name, cfg)
	if err != nil {
		t.Fatalf("build environment: %v", err)
	}
	seen := make(map[string]bool)
	for _, entry := range env {
		key, _, ok := strings.Cut(entry, "=")
		if !ok || seen[key] {
			t.Fatalf("environment has malformed or duplicate key %q", key)
		}
		seen[key] = true
	}
	return envSliceToMap(env)
}

func cacheServerFolder(t *testing.T, home string, env map[string]string) string {
	t.Helper()
	base := filepath.Join(home, "cache", "mcp")
	server := ""
	for _, key := range cacheEnvironmentKeys {
		value := env[key]
		if value == "" {
			t.Fatalf("%s is missing; want a private per-server cache folder", key)
		}
		rel, err := filepath.Rel(base, value)
		if err != nil || !filepath.IsAbs(value) || !filepath.IsLocal(rel) || rel == "." {
			t.Fatalf("%s must stay strictly below cache/mcp: %q, rel=%q, err=%v", key, value, rel, err)
		}
		first := strings.Split(filepath.ToSlash(rel), "/")[0]
		if server != "" && first != server {
			t.Fatalf("one server must have one cache subtree: %q versus %q", server, first)
		}
		server = first
		for dir := filepath.Clean(value); dir != filepath.Dir(base); dir = filepath.Dir(dir) {
			info, err := os.Lstat(dir)
			if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
				t.Fatalf("%s must name an existing plain directory: %q, err=%v", key, dir, err)
			}
			if info.Mode().Perm() != 0o700 {
				t.Errorf("cache directory %q mode=%#o, want 0700", dir, info.Mode().Perm())
			}
		}
	}
	return filepath.Join(base, server)
}

func TestStdioCacheDefaultsArePrivateAndStable(t *testing.T) {
	if cacheEnvironmentChild(t) {
		return
	}
	home := cacheFixture(t)
	cfg := config.MCPServerConfig{Command: "local-server"}
	first := cacheEnv(t, "catalog", cfg)
	server := cacheServerFolder(t, home, first)
	second := cacheEnv(t, "catalog", cfg)
	if got := cacheServerFolder(t, home, second); got != server {
		t.Errorf("same server changed cache folder: %q, want %q", got, server)
	}
	for _, key := range cacheEnvironmentKeys {
		if second[key] != first[key] {
			t.Errorf("%s changed across starts: %q, want %q", key, second[key], first[key])
		}
	}
}

func TestStdioCacheNamesHaveDistinctConfinedFolders(t *testing.T) {
	if cacheEnvironmentChild(t) {
		return
	}
	home := cacheFixture(t)
	folders := make(map[string]string)
	for _, name := range []string{"catalog", "a b", "a-b", "a/b", "a.b", "a_b", ".", "..", "../catalog", "/catalog", "catalog/../../escape"} {
		t.Run(strings.ReplaceAll(name, "/", "slash"), func(t *testing.T) {
			env := cacheEnv(t, name, config.MCPServerConfig{Command: "local-server"})
			folder := cacheServerFolder(t, home, env)
			if other, found := folders[folder]; found {
				t.Fatalf("distinct server names %q and %q share a cache folder", other, name)
			}
			folders[folder] = name
		})
	}
}

func TestStdioCacheExplicitValuesWinIndependently(t *testing.T) {
	if cacheEnvironmentChild(t) {
		return
	}
	home := cacheFixture(t)
	keys := append(append([]string(nil), cacheEnvironmentKeys...), "NPM_CONFIG_CACHE")
	for _, source := range []string{"config", "file", "config-over-file"} {
		for _, key := range keys {
			t.Run(source+"/"+key, func(t *testing.T) {
				want := filepath.Join(home, "chosen", source, key)
				cfg := config.MCPServerConfig{Command: "local-server"}
				if source != "config" {
					f, err := os.CreateTemp(home, "server-env-")
					if err != nil {
						t.Fatal(err)
					}
					fileValue := want
					if source == "config-over-file" {
						fileValue = want + "-file"
					}
					if _, err := f.WriteString(key + "=" + fileValue + "\n"); err != nil {
						t.Fatal(err)
					}
					if err := f.Close(); err != nil {
						t.Fatal(err)
					}
					cfg.EnvFile = f.Name()
				}
				if source != "file" {
					cfg.Env = map[string]string{key: want}
				}
				env := cacheEnv(t, "catalog", cfg)
				if got := env[key]; got != want {
					t.Errorf("explicit %s=%q, want %q", key, got, want)
				}
				for _, spelling := range []string{"npm_config_cache", "NPM_CONFIG_CACHE"} {
					if strings.EqualFold(key, spelling) && env[spelling] != "" && env[spelling] != want {
						t.Errorf("competing npm spelling %s=%q must not override explicit %q", spelling, env[spelling], want)
					}
				}
				for _, other := range cacheEnvironmentKeys {
					if strings.EqualFold(other, key) {
						continue
					}
					if env[other] == "" {
						t.Errorf("setting %s alone lost independent default %s", key, other)
					}
				}
			})
		}
	}
}

func TestStdioCacheAddsOnlyFourVariablesAndKeepsHome(t *testing.T) {
	if cacheEnvironmentChild(t) {
		return
	}
	cacheFixture(t)
	t.Setenv("HOME", filepath.Join(config.OmnipusHomeDir(), "person-home"))
	baseline := envSliceToMap(sandbox.ScrubGatewayEnv())
	env := cacheEnv(t, "catalog", config.MCPServerConfig{Command: "local-server"})
	for key, value := range baseline {
		if env[key] != value {
			t.Errorf("baseline %s changed: got %q, want %q", key, env[key], value)
		}
		delete(env, key)
	}
	var gotKeys []string
	for _, key := range cacheEnvironmentKeys {
		if env[key] == "" {
			t.Errorf("missing default %s", key)
		}
		if _, found := env[key]; found {
			gotKeys = append(gotKeys, key)
		}
		delete(env, key)
	}
	if !reflect.DeepEqual(gotKeys, cacheEnvironmentKeys) || len(env) != 0 {
		t.Errorf("only four defaults may be added: keys=%v extra=%v", gotKeys, env)
	}
}

func TestStdioCacheRefusesLinkedRoot(t *testing.T) {
	if cacheEnvironmentChild(t) {
		return
	}
	home := cacheFixture(t)
	target := filepath.Join(filepath.Dir(home), "link-target")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "cache"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(home, "cache", "mcp")); err != nil {
		t.Fatal(err)
	}
	_, err := buildStdioServerEnv("catalog", config.MCPServerConfig{Command: "local-server"})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "symlink") {
		t.Errorf("linked cache root must be refused with a symlink error, got %v", err)
	}
	entries, readErr := os.ReadDir(target)
	if readErr != nil || len(entries) != 0 {
		t.Errorf("linked target changed: entries=%v, err=%v", entries, readErr)
	}
}

func TestStdioCacheRefusesLinkedServerFolder(t *testing.T) {
	if cacheEnvironmentChild(t) {
		return
	}
	home := cacheFixture(t)
	cfg := config.MCPServerConfig{Command: "local-server"}
	link := cacheServerFolder(t, home, cacheEnv(t, "catalog", cfg))
	if err := os.Rename(link, filepath.Join(filepath.Dir(home), "saved-server-cache")); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(filepath.Dir(home), "server-target")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	_, err := buildStdioServerEnv("catalog", cfg)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "symlink") {
		t.Errorf("linked server folder must be refused with a symlink error, got %v", err)
	}
	entries, readErr := os.ReadDir(target)
	if readErr != nil || len(entries) != 0 {
		t.Errorf("linked target changed: entries=%v, err=%v", entries, readErr)
	}
}

// Distinct names remain distinct even when their readable folder prefixes match.
func TestStdioCacheAdditionalNamePairsNeverShareOrNestFolders(t *testing.T) {
	if cacheEnvironmentChild(t) {
		return
	}
	home := cacheFixture(t)
	pairs := [][2]string{
		{"Catalog", "catalog"},
		{"catalog", "catalog "},
		{strings.Repeat("a", 40) + "-left", strings.Repeat("a", 40) + "-right"},
		{"é", "ø"},
	}
	folders := make(map[string]string)
	for i, pair := range pairs {
		t.Run(fmt.Sprintf("pair_%d", i), func(t *testing.T) {
			one := cacheServerFolder(t, home, cacheEnv(t, pair[0], config.MCPServerConfig{Command: "local-server"}))
			two := cacheServerFolder(t, home, cacheEnv(t, pair[1], config.MCPServerConfig{Command: "local-server"}))
			if one == two {
				t.Fatalf("distinct exact names %q and %q share a server folder %q", pair[0], pair[1], one)
			}
			folders[pair[0]], folders[pair[1]] = one, two
			for _, order := range [][2]string{{one, two}, {two, one}} {
				rel, err := filepath.Rel(order[0], order[1])
				if err != nil {
					t.Fatal(err)
				}
				if filepath.IsLocal(rel) {
					t.Fatalf("one server folder contains another: %q contains %q", order[0], order[1])
				}
			}
		})
	}
	for _, name := range []string{"catalog", "a b", "a-b", "a/b", "a.b", "a_b", ".", "..", "../catalog", "/catalog", "catalog/../../escape"} {
		folders[name] = cacheServerFolder(t, home, cacheEnv(t, name, config.MCPServerConfig{Command: "local-server"}))
	}
	for name, folder := range folders {
		for other, otherFolder := range folders {
			if name != other {
				rel, err := filepath.Rel(folder, otherFolder)
				if err != nil {
					t.Fatal(err)
				}
				if filepath.IsLocal(rel) {
					t.Errorf("server %q folder contains or shares server %q folder", name, other)
				}
			}
		}
	}
}

func TestStdioCacheFourDefaultsHaveDistinctExpectedLeaves(t *testing.T) {
	if cacheEnvironmentChild(t) {
		return
	}
	home := cacheFixture(t)
	env := cacheEnv(t, "catalog", config.MCPServerConfig{Command: "local-server"})
	server := cacheServerFolder(t, home, env)
	expected := map[string]string{
		"npm_config_cache": "npm", "UV_CACHE_DIR": "uv", "UV_TOOL_DIR": "uv-tools", "UV_PYTHON_INSTALL_DIR": "uv-python",
	}
	seen := make(map[string]string)
	for _, key := range cacheEnvironmentKeys {
		value := env[key]
		if other, found := seen[value]; found {
			t.Errorf("%s and %s share the same leaf %q", key, other, value)
		}
		seen[value] = key
		if got, want := value, filepath.Join(server, expected[key]); got != want {
			t.Errorf("%s=%q, want exact server leaf %q", key, got, want)
		}
	}
	if len(seen) != 4 {
		t.Errorf("default variables use %d distinct folders, want 4", len(seen))
	}
}

func TestStdioCacheEnforceRemovalDeletesOwnAndPreservesOther(t *testing.T) {
	if cacheEnvironmentChild(t) {
		return
	}
	home := cacheFixture(t)
	if !sandbox.StartLockedConfines() {
		t.Fatal("Enforce removal requires actual child confinement")
	}
	own := cacheServerFolder(t, home, cacheEnv(t, "catalog", config.MCPServerConfig{Command: "local-server"}))
	other := cacheServerFolder(t, home, cacheEnv(t, "another-server", config.MCPServerConfig{Command: "local-server"}))
	marker := filepath.Join(other, "npm", "marker")
	if err := os.WriteFile(marker, []byte("other-cache-kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := environmentsetup.RemoveServerCache(home, "catalog"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(own); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("own server folder remains after Enforce removal: %v", err)
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "other-cache-kept" {
		t.Errorf("other server cache changed: bytes=%q err=%v", data, err)
	}
}
