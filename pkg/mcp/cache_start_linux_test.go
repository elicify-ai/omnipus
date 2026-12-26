//go:build linux

package mcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"golang.org/x/sys/unix"
)

type cacheProgramReport struct {
	Home       string            `json:"home"`
	HomeDenied bool              `json:"home_denied"`
	Control    string            `json:"control"`
	Files      map[string]string `json:"files"`
	Failures   map[string]string `json:"failures"`
}

func init() {
	if len(os.Args) != 2 || os.Args[1] != "--stdio-cache-program" {
		return
	}
	report := cacheProgramReport{Home: os.Getenv("HOME"), Files: make(map[string]string), Failures: make(map[string]string)}
	for _, key := range cacheEnvironmentKeys {
		dir := os.Getenv(key)
		if dir == "" {
			report.Failures[key] = "cache variable missing"
			continue
		}
		f, err := os.CreateTemp(dir, "package-cache-")
		if err != nil {
			report.Failures[key] = err.Error()
			continue
		}
		_, writeErr := f.WriteString("package-cache-ready")
		closeErr := f.Close()
		if err := errors.Join(writeErr, closeErr); err != nil {
			report.Failures[key] = err.Error()
			continue
		}
		report.Files[key] = f.Name()
	}
	err := os.WriteFile(filepath.Join(report.Home, "home-write"), []byte("not-allowed"), 0o600)
	report.HomeDenied = errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EPERM)
	if err := os.WriteFile("workspace-control", []byte("program-ran"), 0o600); err != nil {
		report.Control = err.Error()
	} else {
		report.Control = "program-ran"
	}
	if err := json.NewEncoder(os.Stdout).Encode(report); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(92)
	}
	os.Exit(0)
}

func TestStdioCacheVariablesReachConfinedProgram(t *testing.T) {
	const sentinel = "OMNIPUS_TEST_STDIO_CACHE_START"
	if os.Getenv(sentinel) != "1" {
		cmd := exec.Command(os.Args[0], "-test.v", "-test.count=1", "-test.run=^TestStdioCacheVariablesReachConfinedProgram$")
		cmd.Env = append(os.Environ(), sentinel+"=1")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("confined start row failed: %v\n%s", err, out)
		}
		if !bytes.Contains(out, []byte("--- PASS: TestStdioCacheVariablesReachConfinedProgram")) || bytes.Contains(out, []byte("--- SKIP:")) {
			t.Fatalf("confined start row did not execute: %s", out)
		}
		t.Logf("confined start output:\n%s", out)
		return
	}
	abi, _, errno := unix.Syscall(unix.SYS_LANDLOCK_CREATE_RULESET, 0, 0, 1)
	if errno != 0 || abi == 0 {
		t.Fatalf("NOT RUN: kernel cache row needs Landlock; version query returned ABI %d, errno %v", abi, errno)
	}
	backend, ok := sandbox.NewLinuxBackend()
	if !ok {
		t.Fatal("kernel version query succeeded but backend is unavailable")
	}
	root, err := os.MkdirTemp("/var/tmp", "stdio-cache-start-")
	if err != nil {
		t.Fatal(err)
	}
	home, person := filepath.Join(root, "data"), filepath.Join(root, "person")
	work := filepath.Join(home, "workspaces", "alpha", "work")
	for _, dir := range []string{home, person, work} {
		if mkdirErr := os.MkdirAll(dir, 0o700); mkdirErr != nil {
			t.Fatal(mkdirErr)
		}
	}
	t.Setenv(config.EnvHome, home)
	t.Setenv("HOME", person)
	applied := make(chan error, 1)
	go func() {
		runtime.LockOSThread()
		applied <- backend.ApplyWithMode(sandbox.DefaultBootPolicyForModel(sandbox.FilesystemModelOpen, home, nil, nil, nil, nil, nil), sandbox.ModeEnforce)
	}()
	if applyErr := <-applied; applyErr != nil {
		t.Fatalf("apply enforcing start rules: %v", applyErr)
	}
	cmd, err := newStdioServerCmd("catalog", config.MCPServerConfig{Command: os.Args[0], Args: []string{"--stdio-cache-program"}})
	if err != nil {
		t.Fatal(err)
	}
	cmd.Dir = work
	cmd.Stdin = strings.NewReader("")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := sandbox.StartLocked(cmd); err != nil {
		t.Fatalf("start cache stand-in: %v, stderr=%s", err, stderr.String())
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("cache stand-in failed: %v, stderr=%s", err, stderr.String())
	}
	var report cacheProgramReport
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatalf("stand-in output is not its report: %v, stdout=%s", err, stdout.String())
	}
	if report.Control != "program-ran" {
		t.Fatalf("control did not run: %s", report.Control)
	}
	if report.Home != person || !report.HomeDenied {
		t.Errorf("HOME must stay unchanged and unwritable: got home=%q denied=%v, want %q and true", report.Home, report.HomeDenied, person)
	}
	for _, key := range cacheEnvironmentKeys {
		t.Run(key, func(t *testing.T) {
			if failure := report.Failures[key]; failure != "" {
				t.Fatalf("cache stand-in could not write through %s: %s", key, failure)
			}
			data, err := os.ReadFile(report.Files[key])
			if err != nil || string(data) != "package-cache-ready" {
				t.Fatalf("cache stand-in file for %s: bytes=%q err=%v", key, data, err)
			}
		})
	}
}
