//go:build linux

package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"testing"
	"time"
	"unsafe"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"golang.org/x/sys/unix"
)

const cacheModeChildKey = "OMNIPUS_TEST_CACHE_MODE_CHILD"
const cacheModeKey = "OMNIPUS_TEST_CACHE_MODE"

type cacheModeReport struct {
	Inside string            `json:"inside"`
	Home   string            `json:"home"`
	Vars   map[string]string `json:"vars"`
}

func cacheModeProcessEnv() []string {
	return []string{"PATH=" + os.Getenv("PATH"), "LANG=C", "TZ=UTC"}
}

func cacheEnvironmentChild(t *testing.T) bool {
	t.Helper()
	return cacheModeChild(t, "enforce")
}

func cacheModeChild(t *testing.T, mode string) bool {
	t.Helper()
	if os.Getenv(cacheModeChildKey) == t.Name() {
		if got := os.Getenv(cacheModeKey); got != mode {
			t.Fatalf("child mode=%q, want %q", got, mode)
		}
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.v", "-test.count=1", "-test.run=^"+regexp.QuoteMeta(t.Name())+"$")
	cmd.Env = append(cacheModeProcessEnv(), cacheModeChildKey+"="+t.Name(), cacheModeKey+"="+mode)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("cache environment child failed: %v\n%s", err, out)
	}
	pass := regexp.MustCompile(`(?m)^--- PASS: ` + regexp.QuoteMeta(t.Name()) + ` \(`)
	if !pass.Match(out) || bytes.Contains(out, []byte("--- SKIP:")) {
		t.Fatalf("cache environment child did not execute its assertions: %s", out)
	}
	t.Logf("cache environment child output:\n%s", out)
	return true
}

func cacheModeDisableLandlock() error {
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return fmt.Errorf("set no-new-privileges for unavailable-kernel fixture: %w", err)
	}
	filter := []unix.SockFilter{
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 0},
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.SYS_LANDLOCK_CREATE_RULESET, Jf: 1},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ERRNO | uint32(unix.ENOSYS)},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
	}
	prog := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	result, _, errno := unix.Syscall(unix.SYS_SECCOMP, unix.SECCOMP_SET_MODE_FILTER, unix.SECCOMP_FILTER_FLAG_TSYNC, uintptr(unsafe.Pointer(&prog)))
	runtime.KeepAlive(filter)
	if errno != 0 || result != 0 {
		return fmt.Errorf("install unavailable-kernel fixture: result=%d errno=%w", result, errno)
	}
	_, _, probeErr := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, 1)
	if probeErr != unix.ENOSYS {
		return fmt.Errorf("Landlock probe errno=%w, want ENOSYS", probeErr)
	}
	if backend, ok := sandbox.NewLinuxBackend(); ok || backend != nil {
		return fmt.Errorf("Landlock refused by kernel but backend remained available")
	}
	return nil
}

func cacheModeApply(home, mode string) error {
	if mode == "off" {
		return nil
	}
	if mode == "unavailable" {
		return cacheModeDisableLandlock()
	}
	abi, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, 1)
	if errno != 0 || abi == 0 {
		return fmt.Errorf("NOT RUN: cache environment row needs Landlock; ABI=%d errno=%w", abi, errno)
	}
	backend, ok := sandbox.NewLinuxBackend()
	if !ok {
		return fmt.Errorf("Landlock version query succeeded but backend is unavailable")
	}
	policy := sandbox.DefaultBootPolicyForModel(sandbox.FilesystemModelOpen, home, nil, nil, nil, nil, nil)
	var selected sandbox.Mode
	switch mode {
	case "enforce":
		selected = sandbox.ModeEnforce
	case "permissive":
		selected = sandbox.ModePermissive
	default:
		return fmt.Errorf("unknown cache environment fixture mode %q", mode)
	}
	applied := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		applied <- backend.ApplyWithMode(policy, selected)
	}()
	return <-applied
}

func cacheModeProgram(home, person string) cacheModeReport {
	report := cacheModeReport{Vars: make(map[string]string)}
	for _, key := range append(append([]string(nil), cacheEnvironmentKeys...), "NPM_CONFIG_CACHE") {
		if value, found := os.LookupEnv(key); found {
			report.Vars[key] = value
		}
	}
	write := func(path string) string {
		err := os.WriteFile(path, []byte("control-ready"), 0o600)
		if err == nil {
			return "allowed"
		}
		if errors.Is(err, os.ErrPermission) || errors.Is(err, unix.EPERM) {
			return "denied"
		}
		return err.Error()
	}
	report.Inside = write(filepath.Join(home, "workspaces", "cache-mode", "work", "cache-mode-inside-control"))
	report.Home = write(filepath.Join(person, "cache-mode-home-control"))
	return report
}

func cacheModeRunProgram(home, person string, configured bool) (cacheModeReport, error) {
	var report cacheModeReport
	cmd := exec.Command(os.Args[0], "--cache-mode-program", home, person)
	if configured {
		var err error
		cmd, err = newStdioServerCmd("catalog", config.MCPServerConfig{Command: os.Args[0], Args: []string{"--cache-mode-program", home, person}})
		if err != nil {
			return report, err
		}
	} else {
		cmd.Env = sandbox.ScrubGatewayEnv()
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := sandbox.StartLocked(cmd); err != nil {
		return report, fmt.Errorf("start control: %w; stderr=%s", err, stderr.String())
	}
	if err := cmd.Wait(); err != nil {
		return report, fmt.Errorf("wait control: %w; stderr=%s", err, stderr.String())
	}
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		return report, fmt.Errorf("decode control: %w; stdout=%s", err, stdout.String())
	}
	return report, nil
}

func init() {
	if len(os.Args) != 4 {
		return
	}
	home, person := os.Args[2], os.Args[3]
	switch os.Args[1] {
	case "--cache-mode-program":
		if err := json.NewEncoder(os.Stdout).Encode(cacheModeProgram(home, person)); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(96)
		}
		os.Exit(0)
	case "--cache-mode-seed":
		if err := cacheModeApply(home, "enforce"); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(97)
		}
		report, err := cacheModeRunProgram(home, person, true)
		if err != nil || report.Inside != "allowed" || report.Home != "denied" || len(report.Vars) != 4 {
			fmt.Fprintf(os.Stderr, "enforcing cache producer: report=%+v err=%v\n", report, err)
			os.Exit(98)
		}
		if err := json.NewEncoder(os.Stdout).Encode(report); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(99)
		}
		os.Exit(0)
	}
}

func cacheEnvironmentEnforce(t *testing.T, home string) {
	t.Helper()
	if os.Getenv(cacheModeChildKey) != t.Name() || os.Getenv(cacheModeKey) != "enforce" {
		t.Fatal("enforcing cache setup must run in its dedicated child process")
	}
	cacheModePrepare(t, home, "enforce")
}

func cacheModePrepare(t *testing.T, home, mode string) {
	t.Helper()
	person := filepath.Join(filepath.Dir(home), "person")
	work := filepath.Join(home, "workspaces", "cache-mode", "work")
	for _, dir := range []string{person, work} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", person)
	if err := cacheModeApply(home, mode); err != nil {
		t.Fatal(err)
	}
	wantConfined := mode == "enforce"
	if got := sandbox.StartLockedConfines(); got != wantConfined {
		t.Fatalf("StartLockedConfines=%v, want %v for %s", got, wantConfined, mode)
	}
	report, err := cacheModeRunProgram(home, person, false)
	wantHome := "allowed"
	if wantConfined {
		wantHome = "denied"
	}
	if err != nil || report.Inside != "allowed" || report.Home != wantHome {
		t.Fatalf("real child mode control: report=%+v err=%v; want inside allowed, HOME %s", report, err, wantHome)
	}
	t.Logf("mode=%s; real StartLocked child: inside=%s HOME=%s", mode, report.Inside, report.Home)
}

func cacheModeFixture(t *testing.T, mode string) string {
	t.Helper()
	root, err := os.MkdirTemp("/var/tmp", "stdio-cache-mode-")
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "data")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv(config.EnvHome, home)
	cacheModePrepare(t, home, mode)
	return home
}

func cacheModeAssertNoDefaults(t *testing.T, home string) {
	t.Helper()
	env := cacheEnv(t, "catalog", config.MCPServerConfig{Command: "local-server"})
	if want := envSliceToMap(sandbox.ScrubGatewayEnv()); !reflect.DeepEqual(env, want) {
		t.Errorf("unconfined environment changed: got=%v want=%v", env, want)
	}
	for _, key := range append(append([]string(nil), cacheEnvironmentKeys...), "NPM_CONFIG_CACHE") {
		if value, found := env[key]; found {
			t.Errorf("unconfined server must have no cache default: %s=%q", key, value)
		}
	}
	report, err := cacheModeRunProgram(home, filepath.Join(filepath.Dir(home), "person"), true)
	if err != nil || len(report.Vars) != 0 || report.Inside != "allowed" || report.Home != "allowed" {
		t.Errorf("unconfined server must start without cache defaults: report=%+v err=%v", report, err)
	}
}

func TestStdioCachePermissiveAddsNoDefaultsOrFolder(t *testing.T) {
	if cacheModeChild(t, "permissive") {
		return
	}
	home := cacheModeFixture(t, "permissive")
	cacheModeAssertNoDefaults(t, home)
	if _, err := os.Lstat(filepath.Join(home, "cache", "mcp")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Permissive must not create cache/mcp: %v", err)
	}
}

func TestStdioCacheOffAddsNoDefaultsOrFolder(t *testing.T) {
	if cacheModeChild(t, "off") {
		return
	}
	home := cacheModeFixture(t, "off")
	cacheModeAssertNoDefaults(t, home)
	if _, err := os.Lstat(filepath.Join(home, "cache", "mcp")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("disabled sandbox must not create cache/mcp: %v", err)
	}
}

func TestStdioCacheUnavailableLandlockAddsNoDefaultsOrFolder(t *testing.T) {
	if cacheModeChild(t, "unavailable") {
		return
	}
	home := cacheModeFixture(t, "unavailable")
	cacheModeAssertNoDefaults(t, home)
	if _, err := os.Lstat(filepath.Join(home, "cache", "mcp")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unavailable Landlock must not create cache/mcp: %v", err)
	}
}

func TestStdioCachePermissiveLinkedRootStartsWithoutTouchingTarget(t *testing.T) {
	if cacheModeChild(t, "permissive") {
		return
	}
	home := cacheModeFixture(t, "permissive")
	target := filepath.Join(filepath.Dir(home), "cache-link-target")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(target, "marker")
	if err := os.WriteFile(marker, []byte("unchanged"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(home, "cache", "mcp")
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	before, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	cacheModeAssertNoDefaults(t, home)
	after, err := os.Lstat(link)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("Permissive changed the unused cache link: %v", err)
	}
	if got, linkErr := os.Readlink(link); linkErr != nil || got != target {
		t.Errorf("cache link target=%q err=%v, want %q", got, linkErr, target)
	}
	entries, err := os.ReadDir(target)
	if err != nil || len(entries) != 1 || entries[0].Name() != "marker" {
		t.Fatalf("unused link target changed: entries=%v err=%v", entries, err)
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "unchanged" {
		t.Errorf("unused link target marker changed: data=%q err=%v", data, err)
	}
}

func TestStdioCachePermissiveRemovalClearsPreviousCache(t *testing.T) {
	if cacheModeChild(t, "permissive") {
		return
	}
	home := cacheModeFixture(t, "permissive")
	person := filepath.Join(filepath.Dir(home), "person")
	cmd := exec.Command(os.Args[0], "--cache-mode-seed", home, person)
	cmd.Env = append(cacheModeProcessEnv(), config.EnvHome+"="+home, "HOME="+person)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("earlier enforcing server did not create its cache: %v; stderr=%s", err, stderr.String())
	}
	var previous cacheModeReport
	if err := json.Unmarshal(stdout.Bytes(), &previous); err != nil {
		t.Fatalf("enforcing producer report: %v; stdout=%s", err, stdout.String())
	}
	own := cacheServerFolder(t, home, previous.Vars)
	other, err := environmentsetup.EnsureServerCache(home, "another-server")
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(other.NPM, "marker")
	if err := os.WriteFile(marker, []byte("other-cache-kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	if sandbox.StartLockedConfines() {
		t.Fatal("removal fixture must remain Permissive after the enforcing producer exits")
	}
	if err := environmentsetup.RemoveServerCache(home, "catalog"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(own); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("cache left from Enforce remains after Permissive removal: %v", err)
	}
	if data, err := os.ReadFile(marker); err != nil || string(data) != "other-cache-kept" {
		t.Errorf("another server's cache changed: bytes=%q err=%v", data, err)
	}
	cacheModeAssertNoDefaults(t, home)
}
