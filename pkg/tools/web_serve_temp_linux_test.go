//go:build linux

package tools

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/documentruntime"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/fspolicy"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
)

type devTempReport struct {
	TempDir          string `json:"temp_dir"`
	TempFile         string `json:"temp_file"`
	TempError        string `json:"temp_error"`
	ExpectedPrepared bool   `json:"expected_prepared"`
	DirectTmpDenied  bool   `json:"direct_tmp_denied"`
	OtherReadDenied  bool   `json:"other_read_denied"`
}

func init() {
	if len(os.Args) < 4 || os.Args[1] != "--dev-temp-program" {
		return
	}
	report := devTempReport{TempDir: os.Getenv("TMPDIR")}
	if len(os.Args) == 5 {
		if err := os.WriteFile(os.Args[4], []byte("started"), 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(93)
		}
	}
	info, err := os.Lstat(os.Args[3])
	report.ExpectedPrepared = err == nil && info.IsDir()
	f, err := os.CreateTemp("", "dev-temp-")
	if err != nil {
		report.TempError = err.Error()
	} else {
		report.TempFile = f.Name()
		_, writeErr := f.WriteString("dev-temp-ready")
		if joinErr := errors.Join(writeErr, f.Close()); joinErr != nil {
			report.TempError = joinErr.Error()
		}
	}
	direct, directErr := os.CreateTemp("/tmp", "dev-direct-")
	report.DirectTmpDenied = errors.Is(directErr, os.ErrPermission) || errors.Is(directErr, syscall.EPERM)
	if directErr == nil {
		if closeErr := direct.Close(); closeErr != nil {
			fmt.Fprintln(os.Stderr, closeErr)
		}
	}
	_, otherErr := os.ReadFile(os.Args[2])
	report.OtherReadDenied = errors.Is(otherErr, os.ErrPermission) || errors.Is(otherErr, syscall.EPERM)
	listener, err := net.Listen("tcp", "127.0.0.1:"+os.Getenv("PORT"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(94)
	}
	server := &http.Server{ReadHeaderTimeout: 5 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if err := json.NewEncoder(w).Encode(report); err != nil {
			fmt.Fprintln(os.Stderr, err)
		}
	})}
	if err := server.Serve(listener); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(95)
	}
	os.Exit(0)
}

func devTempGit(t *testing.T, work string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", work}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fixture git %v: %v, %s", args, err, out)
	}
	return string(out)
}

func devTempPaths(home string) (own, other, untouched string) {
	base := filepath.Join(home, "cache", "documents", "workspaces")
	return filepath.Join(base, "alpha", "work"), filepath.Join(base, "beta", "work"), filepath.Join(base, "gamma", "work")
}

func devTempFixture(t *testing.T, home, work string, linked bool) (own, other, untouched, site string) {
	t.Helper()
	own, other, untouched = devTempPaths(home)
	site = filepath.Join(work, "site")
	cacheToolWrite(t, filepath.Join(other, "private.txt"), "other-workspace-private")
	if err := os.MkdirAll(filepath.Join(home, "workspaces", "beta", "work"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, "workspaces", "gamma", "work"), 0o700); err != nil {
		t.Fatal(err)
	}
	if linked {
		if err := os.MkdirAll(filepath.Dir(own), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(other, own); err != nil {
			t.Fatal(err)
		}
	}
	args := fmt.Sprintf("%q --dev-temp-program %q %q", os.Args[0], filepath.Join(other, "private.txt"), own)
	if linked {
		args += fmt.Sprintf(" %q", filepath.Join(site, "started"))
	}
	cacheToolWrite(t, filepath.Join(site, "run-temp.sh"), "exec "+args+"\n")
	// The server log is a pre-existing, tracked file, so an unrelated log
	// creation cannot hide a new temp folder in the working tree.
	cacheToolWrite(t, filepath.Join(site, ".dev-server.log"), "")
	return own, other, untouched, site
}

func devTempSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	got := make(map[string]string)
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == filepath.Join(root, ".git") {
			return filepath.SkipDir
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if entry.IsDir() {
			got[rel] = "directory"
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		got[rel] = fmt.Sprintf("%x", sha256.Sum256(data))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func devTempTool(t *testing.T, work string) *WebServeTool {
	t.Helper()
	reg := sandbox.NewDevServerRegistry()
	t.Cleanup(reg.Close)
	return NewWebServeTool(work, "self", testGetConfig("http://127.0.0.1:5001", nil), &stubServedSubdirs{}, reg,
		WebServeDevConfig{PortRange: [2]int32{18000, 18999}, MaxConcurrent: 2, Tier3Commands: []string{"sh run-temp.sh"}}, nil, nil, 60, 86400)
}

func devTempReadReport(t *testing.T, result *ToolResult) devTempReport {
	t.Helper()
	if result == nil || result.IsError {
		t.Fatalf("web_serve must start the temp-using server: %+v", result)
	}
	var payload map[string]any
	if err := json.Unmarshal([]byte(result.ForLLM), &payload); err != nil {
		t.Fatal(err)
	}
	port, ok := payload["port"].(float64)
	if !ok || port < 18000 || port > 18999 {
		t.Fatalf("missing dev-server port: %v", payload)
	}
	client := &http.Client{Timeout: 5 * time.Second}
	response, err := client.Get("http://127.0.0.1:" + strconv.Itoa(int(port)))
	if err != nil {
		t.Fatalf("read live temp stand-in: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("stand-in HTTP status=%d, want 200", response.StatusCode)
	}
	var report devTempReport
	if err := json.NewDecoder(response.Body).Decode(&report); err != nil {
		t.Fatal(err)
	}
	return report
}

func TestWebServePreparesOnlyOwnTempBeforeStarting(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	t.Setenv("TMPDIR", "")
	home, work, agentHome := cacheToolFixture(t)
	linkRuleRegisterBase(t, home)
	own, other, untouched, _ := devTempFixture(t, home, work, false)
	for _, path := range []string{own, untouched} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("fixture expected absent temp folder: %s, err=%v", path, err)
		}
	}
	// A ready document layer names the shell's TMPDIR without creating it.
	layout, err := documentruntime.ResolveLayout(home, documentruntime.ManifestRevision, "shared")
	if err != nil {
		t.Fatal(err)
	}
	cacheToolWrite(t, layout.Manifest, fmt.Sprintf(`{"revision":%q}`, documentruntime.ManifestRevision))
	layout.Cache = own
	composed := composeExecutionEnv(sandbox.ScrubGatewayEnv(), documentEnvLayer{ok: true, layout: layout}, environmentsetup.RuntimeEnv{})
	shellTMP, ok := envValue(composed, "TMPDIR")
	if !ok || shellTMP != own {
		t.Fatalf("shell TMPDIR=%q, want own document cache %q", shellTMP, own)
	}
	devTempGit(t, work, "init", "-q")
	devTempGit(t, work, "add", "--all")
	before, gitBefore := devTempSnapshot(t, work), devTempGit(t, work, "status", "--porcelain=v1", "--untracked-files=all")
	report := devTempReadReport(t, devTempTool(t, work).Execute(cacheToolContext(work), map[string]any{"path": "site", "command": "sh run-temp.sh"}))
	if report.TempDir != shellTMP {
		t.Errorf("dev-server TMPDIR=%q, want shell TMPDIR %q", report.TempDir, shellTMP)
	}
	if !report.ExpectedPrepared {
		t.Error("own temp folder was absent when the dev server began")
	}
	if report.TempError != "" {
		t.Errorf("dev server temp write must succeed: %s", report.TempError)
	} else {
		if filepath.Dir(report.TempFile) != own {
			t.Errorf("temp file=%q, want a file directly in %q", report.TempFile, own)
		}
		cacheToolBytes(t, report.TempFile, "dev-temp-ready")
	}
	if !report.DirectTmpDenied || !report.OtherReadDenied {
		t.Errorf("kernel controls: /tmp write denied=%v, other-workspace read denied=%v; want both true", report.DirectTmpDenied, report.OtherReadDenied)
	}
	if got := devTempSnapshot(t, work); !reflect.DeepEqual(got, before) {
		t.Errorf("temp preparation changed work folder: before=%v after=%v", before, got)
	}
	if got := devTempGit(t, work, "status", "--porcelain=v1", "--untracked-files=all"); got != gitBefore {
		t.Errorf("temp preparation changed git status: before=%q after=%q", gitBefore, got)
	}
	if _, statErr := os.Lstat(untouched); !errors.Is(statErr, os.ErrNotExist) {
		t.Errorf("another work folder's temp folder was created: %s, err=%v", untouched, statErr)
	}
	cacheToolBytes(t, filepath.Join(other, "private.txt"), "other-workspace-private")
	// Drive the actual shell after checking pre-start creation, so the shell
	// cannot create the missing folder on the dev server's behalf.
	bash, err := NewExecToolWithDeps(agentHome, true, nil, ExecToolDeps{})
	if err != nil {
		t.Fatal(err)
	}
	bash.SetDocumentRuntime(layout)
	result := bash.ExecuteAsync(cacheToolContext(work), map[string]any{"command": `printf 'SHELL_TMPDIR=%s\n' "$TMPDIR"`, "timeout_seconds": float64(30)}, nil)
	if result == nil || result.IsError || !strings.Contains(result.ForLLM, "SHELL_TMPDIR="+own) {
		t.Errorf("actual shell must receive the same TMPDIR: %+v", result)
	}
}

func TestWebServeRefusesLinkedTempBeforeStarting(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	home, work, _ := cacheToolFixture(t)
	linkRuleRegisterBase(t, home)
	_, other, _, site := devTempFixture(t, home, work, true)
	before := devTempSnapshot(t, other)
	result := devTempTool(t, work).Execute(cacheToolContext(work), map[string]any{"path": "site", "command": "sh run-temp.sh"})
	if result == nil || !result.IsError || !strings.Contains(strings.ToLower(result.ForLLM), "symlink") {
		t.Errorf("linked temp folder must refuse start with a symlink error: %+v", result)
	}
	if _, err := os.Lstat(filepath.Join(site, "started")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("linked temp folder must be refused before the child executes: err=%v", err)
	}
	if after := devTempSnapshot(t, other); !reflect.DeepEqual(before, after) {
		t.Errorf("linked target changed: before=%v after=%v", before, after)
	}
}

func TestPreviewPolicyDoesNotCreateDocumentCacheControl(t *testing.T) {
	home, work, _ := cacheToolFixture(t)
	linkRuleRegisterBase(t, home)
	own, _, untouched := devTempPaths(home)
	policy, err := devServerKernelPolicy(fspolicy.FSPolicy{WorkDir: work, Scope: fspolicy.FSScopeConfined}, nil)
	if err != nil || policy == nil {
		t.Fatalf("preview policy must derive without materializing a cache: policy=%v err=%v", policy, err)
	}
	for _, path := range []string{own, untouched} {
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("preview policy created a document cache: %s, err=%v", path, err)
		}
	}
}

func TestWebServeKeepsExplicitAndInheritedTempControl(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	for _, source := range []string{"explicit", "inherited"} {
		t.Run(source, func(t *testing.T) {
			home, work, _ := cacheToolFixture(t)
			linkRuleRegisterBase(t, home)
			chosen := filepath.Join(work, "chosen-temp")
			if err := os.MkdirAll(chosen, 0o700); err != nil {
				t.Fatal(err)
			}
			cacheToolWrite(t, filepath.Join(work, "read-temp.sh"), `printf '%s' "$TMPDIR" > observed-temp`+"\n")
			var childEnv []string
			if source == "explicit" {
				childEnv = []string{"TMPDIR=" + chosen}
			} else {
				t.Setenv("TMPDIR", chosen)
			}
			policy, err := devServerKernelPolicy(fspolicy.FSPolicy{WorkDir: work, Scope: fspolicy.FSScopeConfined}, nil)
			if err != nil {
				t.Fatal(err)
			}
			cmd, err := (&WebServeTool{}).spawnDevChild("sh read-temp.sh", work, childEnv, 0, policy)
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Wait(); err != nil {
				t.Fatal(err)
			}
			cacheToolBytes(t, filepath.Join(work, "observed-temp"), chosen)
		})
	}
}

func TestWebServePreparedChildUsesGatewayTMPDIROrWorkFolderDefault(t *testing.T) {
	if linkRuleSandboxedTool(t) {
		return
	}
	if !sandbox.StartLockedConfines() {
		t.Fatal("the preview child must start with kernel confinement active")
	}
	for _, tc := range []struct {
		name       string
		gatewaySet bool
	}{
		{name: "gateway_temp_inherited_and_writable", gatewaySet: true},
		{name: "unset_gateway_temp_gets_work_folder_default"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, work, _ := cacheToolFixture(t)
			linkRuleRegisterBase(t, home)
			want, _, _ := devTempPaths(home)
			script := `printf '%s' "${TMPDIR-}" > observed-temp` + "\n"
			const marker, markerBytes = "preview-temp-proof", "dev-temp-ready"
			if tc.gatewaySet {
				want = filepath.Join(work, "chosen-temp")
				if err := os.Mkdir(want, 0o700); err != nil {
					t.Fatal(err)
				}
				t.Setenv("TMPDIR", want)
				// Write only when the child receives the requested fixture path.
				script += fmt.Sprintf("if [ \"${TMPDIR-}\" = %q ]; then printf '%%s' %q > \"$TMPDIR/%s\"; fi\n",
					want, markerBytes, marker)
			} else {
				t.Setenv("TMPDIR", "") // Preserve the original value for cleanup.
				if err := os.Unsetenv("TMPDIR"); err != nil {
					t.Fatal(err)
				}
			}
			cacheToolWrite(t, filepath.Join(work, "read-prepared-temp.sh"), script)
			tempEnv, policy, err := prepareDevServer(fspolicy.FSPolicy{WorkDir: work, Scope: fspolicy.FSScopeConfined}, nil)
			if err != nil || policy == nil {
				t.Fatalf("prepare confined preview: policy=%v err=%v", policy != nil, err)
			}
			const port int32 = 18000
			env := append([]string{fmt.Sprintf("PORT=%d", port), "HOST=127.0.0.1"}, tempEnv...)
			cmd, err := (&WebServeTool{}).spawnDevChild("sh read-prepared-temp.sh", work, env, port, policy)
			if err != nil {
				t.Fatalf("start prepared preview child: %v", err)
			}
			if err = cmd.Wait(); err != nil {
				t.Fatalf("prepared preview child failed: %v", err)
			}
			got, err := os.ReadFile(filepath.Join(work, "observed-temp"))
			if err != nil {
				t.Fatalf("read TMPDIR reported by preview child: %v", err)
			}
			if string(got) != want {
				t.Fatalf("dev-server TMPDIR = %q, want %q", got, want)
			}
			if tc.gatewaySet {
				if len(tempEnv) != 0 {
					t.Errorf("configured TMPDIR must be inherited without a prepared override, got %q", tempEnv)
				}
				cacheToolBytes(t, filepath.Join(want, marker), markerBytes)
			}
		})
	}
}
