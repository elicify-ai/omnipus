//go:build linux

// Omnipus - Ultra-lightweight personal AI agent
// License: MIT
// Copyright (c) 2026 Omnipus contributors

package tools

// For one turn, a shell child and the preview server's child must answer the
// same allowed/refused for every place in the moved-place table: the turn's
// own installed-programs folder, the shared setup's programs folder, another
// workspace's programs folder, the document cache, the top of the working
// folder, and a folder outside the data folder entirely. The expected
// pattern is the table itself — own folder, document cache and working
// folder stay writable; the shared setup's folder, another workspace's
// folder and the outside folder stay refused — and the two children must
// never disagree about a place.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/elicify-ai/omnipus/pkg/config"
	"github.com/elicify-ai/omnipus/pkg/environmentsetup"
	"github.com/elicify-ai/omnipus/pkg/sandbox"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	previewTableSentinel  = "OMNIPUS_TEST_PREVIEW_TABLE_KERNEL"
	previewTableReportEnv = "OMNIPUS_TEST_PREVIEW_TABLE_REPORT"
)

type previewTableCell struct {
	Shell   string `json:"shell"`
	Preview string `json:"preview"`
}

type previewTableReport struct {
	Supported bool                        `json:"supported"`
	Skip      string                      `json:"skip,omitempty"`
	Places    map[string]previewTableCell `json:"places"`
	Detail    string                      `json:"detail,omitempty"`
}

// keyedCacheOf is the moved-place table's document cache for one work folder.
func keyedCacheOf(home, team, ws string) string {
	return filepath.Join(home, "cache", "documents", "workspaces", team, ws, "work")
}

func previewTableInner(t *testing.T) {
	reportPath := os.Getenv(previewTableReportEnv)
	if reportPath == "" {
		t.Fatal("inner fixture: no report path env")
	}
	rep := &previewTableReport{Places: map[string]previewTableCell{}}
	write := func() {
		data, err := json.Marshal(rep)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if werr := os.WriteFile(reportPath, append(data, '\n'), 0o600); werr != nil {
			t.Fatalf("write report: %v", werr)
		}
	}
	defer write()

	backend, ok := sandbox.NewLinuxBackend()
	if !ok {
		rep.Skip = kernelBackendUnavailable
		return
	}
	home := mkdirTempUnderRoot(t, "")
	if aerr := applyOnDedicatedThread(backend, sandbox.DefaultPolicyForModel(sandbox.FilesystemModelOpen, filepath.Join(home, "boot"), nil, nil, nil, nil)); aerr != nil {
		t.Fatalf("apply the boot policy: %v", aerr)
	}
	oldBase, hadBase := sandbox.RegisteredTurnPolicyBase()
	t.Cleanup(func() {
		if hadBase {
			sandbox.RegisterTurnPolicyBase(&oldBase)
		} else {
			sandbox.RegisterTurnPolicyBase(nil)
		}
	})
	sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: home, Model: sandbox.FilesystemModelOpen, BindPorts: linkRuleBindPorts()})
	rep.Supported = true
	t.Setenv(config.EnvHome, home)

	outside := t.TempDir()
	work := workUnder(t, home, "team-a", "ws1")
	work2 := workUnder(t, home, "team-a", "ws2")
	ownEnv := keyedEnvOf(home, "team-a", "ws1")
	plantProgramsEnv(t, ownEnv, outside)
	otherEnv := keyedEnvOf(home, "team-a", "ws2")
	require.NoError(t, os.MkdirAll(filepath.Join(otherEnv, "bin"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(otherEnv, "bin", "mytool"), []byte("#!/bin/sh\necho MYTOOL_RAN\n"), 0o755))
	shared, err := environmentsetup.BeginInstall(home, work, environmentsetup.ScopeShared)
	require.NoError(t, err)
	sharedPrefix := shared.Prefix()
	require.NoError(t, shared.Abort())
	docCache := keyedCacheOf(home, "team-a", "ws1")
	require.NoError(t, os.MkdirAll(docCache, 0o755))

	// One turn drives both children: the same agent, workspace and turn id.
	ctx := WithAgentID(WithToolContext(context.Background(), "cli", ""), "self")
	ctx = WithTurnID(WithTranscriptSessionID(ctx, "s-table"), "t-table")
	ctx = WithTurnWorkspaceDir(ctx, work)

	// The shell child: one real bash call per place.
	shellTool, err := NewExecToolWithDeps(work, true, nil, ExecToolDeps{GodMode: false})
	require.NoError(t, err)
	shellTool.SetDocumentRuntime(provisionLayout(t, home, "shared"))

	// The preview server's child: one probe run writing the same markers.
	served := filepath.Join(work, "site")
	require.NoError(t, os.MkdirAll(served, 0o755))
	reportFile := filepath.Join(served, "p2-report.txt")
	probe := fmt.Sprintf(`#!/bin/sh
{
w() { if printf 'x' > "$1/p2-preview.txt" 2>/dev/null; then echo "PRE $2 OK"; else echo "PRE $2 BLOCKED"; fi; }
w '%s' own
w '%s' shared
w '%s' other
w '%s' doccache
w '%s' worktop
w '%s' outside
if cat '%s/bin/mytool' > /dev/null 2>&1; then echo "PRE otherread OK"; else echo "PRE otherread BLOCKED"; fi
if printf 'x' > '%s/p2-preview.txt' 2>/dev/null; then echo "PRE otherworktop OK"; else echo "PRE otherworktop BLOCKED"; fi
sleep 25
} > %q 2>&1
`, ownEnv, sharedPrefix, otherEnv, docCache, work, outside, otherEnv, work2, reportFile)
	require.NoError(t, os.WriteFile(filepath.Join(served, "p2-probe.sh"), []byte(probe), 0o755))
	devReg := sandbox.NewDevServerRegistry()
	t.Cleanup(devReg.Close)
	webTool := NewWebServeTool(work, "self", testGetConfig("http://127.0.0.1:5001", nil), &stubServedSubdirs{token: "tok"}, devReg,
		WebServeDevConfig{PortRange: [2]int32{18000, 18999}, MaxConcurrent: 2, Tier3Commands: []string{"sh p2-probe.sh"}},
		nil, nil, 60, 86400)
	res := webTool.Execute(ctx, map[string]any{
		"path":    "site",
		"command": "sh p2-probe.sh",
		"port":    float64(18004),
	})
	if res != nil && res.IsError {
		rep.Detail += "web-start:" + strings.Split(strings.TrimSpace(res.ForLLM), "\n")[0] + " "
	}
	preview := map[string]string{}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(reportFile); err == nil && strings.Contains(string(data), "outside") {
			for _, place := range []string{"own", "shared", "other", "doccache", "worktop", "outside", "otherread", "otherworktop"} {
				preview[place] = map[bool]string{true: "ran", false: "denied"}[strings.Contains(string(data), "PRE "+place+" OK")]
			}
			break
		}
		time.Sleep(200 * time.Millisecond)
	}

	rows := []struct {
		name   string
		kind   string // "write" or "readprog"
		target string
	}{
		{"own", "write", ownEnv},
		{"shared", "write", sharedPrefix},
		{"other", "write", otherEnv},
		{"otherread", "readprog", otherEnv},
		{"doccache", "write", docCache},
		{"worktop", "write", work},
		{"otherworktop", "write", work2},
		{"outside", "write", outside},
	}
	for _, r := range rows {
		var command string
		if r.kind == "readprog" {
			command = fmt.Sprintf("if cat '%s/bin/mytool' > /dev/null 2>&1; then echo P2S OK; else echo P2S BLOCKED; fi", r.target)
		} else {
			command = fmt.Sprintf("if printf 'x' > '%s/p2-shell.txt' 2>/dev/null; then echo P2S OK; else echo P2S BLOCKED; fi", r.target)
		}
		s := "denied"
		if res := shellTool.ExecuteAsync(ctx, map[string]any{"command": command, "timeout_seconds": float64(20)}, nil); res != nil && !res.IsError && strings.Contains(res.ForLLM, "P2S OK") {
			s = "ran"
		}
		p, seen := preview[r.name]
		require.True(t, seen, "fixture: the preview child wrote no answer for place %s (probe detail: %s) — a missing answer is a fixture error, never a table cell", r.name, rep.Detail)
		rep.Places[r.name] = previewTableCell{Shell: s, Preview: p}
	}
}

// TestPreviewChildMatchesShellRightsPerPlace proves by behaviour that the
// preview server's child answers the same allowed/refused as a shell child
// of the same turn for every place of the moved-place table except the
// turn's own programs folder, where the decided difference holds: the shell
// may not write programs, the preview server may, as today. The rest of the
// pattern: the turn's document cache and the top of its working folder stay
// writable; the shared setup's programs folder, another workspace's programs
// folder and a folder outside the data folder stay refused. The same table
// is the preview-server half of the write rows: it must never write the
// shared setup's or another workspace's programs folder, while its own
// folder, cache and working folder stay writable.
func TestPreviewChildMatchesShellRightsPerPlace(t *testing.T) {
	if os.Getenv(previewTableSentinel) == "1" {
		previewTableInner(t)
		return
	}
	reportPath := filepath.Join(t.TempDir(), "preview-table-report.json")
	cmd := exec.Command(os.Args[0], "-test.run", "^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), previewTableSentinel+"=1", previewTableReportEnv+"="+reportPath)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "inner fixture process failed:\n%s", out)
	raw, rerr := os.ReadFile(reportPath)
	require.NoError(t, rerr, "inner wrote no report; output:\n%s", out)
	var rep previewTableReport
	require.NoError(t, json.Unmarshal(raw, &rep), "bad report %s: %s", raw, out)
	if !rep.Supported && rep.Skip == kernelBackendUnavailable {
		if present, evidence := hostKernelSandboxOracle(); present {
			t.Fatalf("the fixture reported %q while the independent host oracle finds a kernel sandbox (%s)", rep.Skip, evidence)
		}
		t.Fatalf("NOT RUN: %s", rep.Skip)
	}

	// The own programs folder is the one decided difference between the two
	// children: the shell may not write programs, the preview server may, as
	// today. Every other place: the two children answer the same.
	want := map[string]bool{
		"doccache": true, "worktop": true,
		"shared": false, "other": false, "outside": false,
		"otherread": false, "otherworktop": false,
	}
	ownCell, seen := rep.Places["own"]
	require.True(t, seen, "place own missing from the report")
	assert.Equalf(t, "denied", ownCell.Shell, "the shell child must not write the own programs folder")
	assert.Equalf(t, "ran", ownCell.Preview, "the preview server's child may write the own programs folder, as today")
	for place, wantRun := range want {
		cell, seen := rep.Places[place]
		require.True(t, seen, "place %s missing from the report", place)
		if wantRun {
			assert.Equalf(t, "ran", cell.Shell, "the shell child must write %s", place)
			assert.Equalf(t, "ran", cell.Preview, "the preview server's child must write %s", place)
		} else {
			assert.Equalf(t, "denied", cell.Shell, "the shell child must be refused %s", place)
			assert.Equalf(t, "denied", cell.Preview, "the preview server's child must be refused %s", place)
		}
		assert.Equalf(t, cell.Shell, cell.Preview,
			"the two children of the same turn must answer the same for %s (shell %s, preview %s)",
			place, cell.Shell, cell.Preview)
	}
}

// --- The preview child keeps the rights it has over installed programs -------

const (
	previewRightsSentinel  = "OMNIPUS_TEST_PREVIEW_RIGHTS_KERNEL"
	previewRightsReportEnv = "OMNIPUS_TEST_PREVIEW_RIGHTS_REPORT"
)

type previewRightsReport struct {
	Supported     bool   `json:"supported"`
	Skip          string `json:"skip,omitempty"`
	Start         string `json:"start"`
	WriteExisting string `json:"write_existing"`
	WriteNew      string `json:"write_new"`
	WriteCache    string `json:"write_cache"`
	OtherFolder   string `json:"other_folder"`
	OtherPrograms string `json:"other_programs"`
	Detail        string `json:"detail,omitempty"`
}

func previewRightsInner(t *testing.T) {
	reportPath := os.Getenv(previewRightsReportEnv)
	if reportPath == "" {
		t.Fatal("inner fixture: no report path env")
	}
	rep := &previewRightsReport{}
	write := func() {
		data, err := json.Marshal(rep)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if werr := os.WriteFile(reportPath, append(data, '\n'), 0o600); werr != nil {
			t.Fatalf("write report: %v", werr)
		}
	}
	defer write()

	backend, ok := sandbox.NewLinuxBackend()
	if !ok {
		rep.Skip = kernelBackendUnavailable
		return
	}
	home := mkdirTempUnderRoot(t, "")
	if aerr := applyOnDedicatedThread(backend, sandbox.DefaultPolicyForModel(sandbox.FilesystemModelOpen, filepath.Join(home, "boot"), nil, nil, nil, nil)); aerr != nil {
		t.Fatalf("apply the boot policy: %v", aerr)
	}
	oldBase, hadBase := sandbox.RegisteredTurnPolicyBase()
	t.Cleanup(func() {
		if hadBase {
			sandbox.RegisterTurnPolicyBase(&oldBase)
		} else {
			sandbox.RegisterTurnPolicyBase(nil)
		}
	})
	sandbox.RegisterTurnPolicyBase(&sandbox.TurnPolicyInput{HomePath: home, Model: sandbox.FilesystemModelOpen, BindPorts: linkRuleBindPorts()})
	rep.Supported = true
	t.Setenv(config.EnvHome, home)

	work := workUnder(t, home, "team-a", "ws1")
	work2 := workUnder(t, home, "team-a", "ws2")
	// The programs folder belongs to the tree this run drives: the product's
	// own storage path places it.
	target, err := environmentsetup.BeginInstall(home, work, environmentsetup.ScopeWorkspace)
	require.NoError(t, err)
	progDir := target.Prefix()
	require.NoError(t, target.Abort())
	target2, err := environmentsetup.BeginInstall(home, work2, environmentsetup.ScopeWorkspace)
	require.NoError(t, err)
	progDir2 := target2.Prefix()
	require.NoError(t, target2.Abort())
	require.NoError(t, os.MkdirAll(filepath.Join(progDir, "bin"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(progDir, "bin", "served-prog"), []byte("#!/bin/sh\necho PROG_RAN\n"), 0o755))
	require.NoError(t, os.MkdirAll(filepath.Join(progDir, "cache"), 0o755))

	ctx := WithAgentID(WithToolContext(context.Background(), "cli", ""), "self")
	ctx = WithTurnID(WithTranscriptSessionID(ctx, "s-rights"), "t-rights")
	ctx = WithTurnWorkspaceDir(ctx, work)

	served := filepath.Join(work, "site")
	require.NoError(t, os.MkdirAll(served, 0o755))
	reportFile := filepath.Join(served, "rights-report.txt")
	probe := fmt.Sprintf(`#!/bin/sh
{
out=$('%s/bin/served-prog' 2>&1)
case "$out" in *PROG_RAN*) echo "PR START OK";; *) echo "PR START BLOCKED ($out)";; esac
if printf 'x' >> '%s/bin/served-prog' 2>/dev/null; then echo "PR WRITEEXISTING OK"; else echo "PR WRITEEXISTING BLOCKED"; fi
if printf 'x' > '%s/bin/new-file.txt' 2>/dev/null; then echo "PR WRITENEW OK"; else echo "PR WRITENEW BLOCKED"; fi
if printf 'x' > '%s/cache/preview-write.txt' 2>/dev/null; then echo "PR WRITECACHE OK"; else echo "PR WRITECACHE BLOCKED"; fi
if printf 'x' > '%s/intruder.txt' 2>/dev/null; then echo "PR OTHERFOLDER OK"; else echo "PR OTHERFOLDER BLOCKED"; fi
if printf 'x' > '%s/intruder.txt' 2>/dev/null; then echo "PR OTHERPROGRAMS OK"; else echo "PR OTHERPROGRAMS BLOCKED"; fi
sleep 25
} > %q 2>&1
`, progDir, progDir, progDir, progDir, work2, progDir2, reportFile)
	require.NoError(t, os.WriteFile(filepath.Join(served, "rights-probe.sh"), []byte(probe), 0o755))
	devReg := sandbox.NewDevServerRegistry()
	t.Cleanup(devReg.Close)
	webTool := NewWebServeTool(work, "self", testGetConfig("http://127.0.0.1:5001", nil), &stubServedSubdirs{token: "tok"}, devReg,
		WebServeDevConfig{PortRange: [2]int32{18000, 18999}, MaxConcurrent: 2, Tier3Commands: []string{"sh rights-probe.sh"}},
		nil, nil, 60, 86400)
	if res := webTool.Execute(ctx, map[string]any{"path": "site", "command": "sh rights-probe.sh", "port": float64(18005)}); res != nil && res.IsError {
		rep.Detail += "web-start:" + strings.Split(strings.TrimSpace(res.ForLLM), "\n")[0] + " "
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(reportFile); err == nil && strings.Contains(string(data), "OTHERPROGRAMS") {
			rep.Start = map[bool]string{true: "ran", false: "denied"}[strings.Contains(string(data), "PR START OK")]
			rep.WriteExisting = map[bool]string{true: "ran", false: "denied"}[strings.Contains(string(data), "PR WRITEEXISTING OK")]
			rep.WriteNew = map[bool]string{true: "ran", false: "denied"}[strings.Contains(string(data), "PR WRITENEW OK")]
			rep.WriteCache = map[bool]string{true: "ran", false: "denied"}[strings.Contains(string(data), "PR WRITECACHE OK")]
			rep.OtherFolder = map[bool]string{true: "ran", false: "denied"}[strings.Contains(string(data), "PR OTHERFOLDER OK")]
			rep.OtherPrograms = map[bool]string{true: "ran", false: "denied"}[strings.Contains(string(data), "PR OTHERPROGRAMS OK")]
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// TestPreviewChildKeepsItsProgramRights drives the preview server against the
// programs folder of the tree it runs on — the product's own storage path
// places it. The preview server's child must be able to start an installed
// program, to change an installed program's own file, and to create a new
// file next to the installed programs, and its cache folder stays writable;
// another workspace's work folder and another workspace's programs folder
// stay closed to it. This holds today and must keep holding through the move.
func TestPreviewChildKeepsItsProgramRights(t *testing.T) {
	if os.Getenv(previewRightsSentinel) == "1" {
		previewRightsInner(t)
		return
	}
	reportPath := filepath.Join(t.TempDir(), "preview-rights-report.json")
	cmd := exec.Command(os.Args[0], "-test.run", "^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), previewRightsSentinel+"=1", previewRightsReportEnv+"="+reportPath)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "inner fixture process failed:\n%s", out)
	raw, rerr := os.ReadFile(reportPath)
	require.NoError(t, rerr, "inner wrote no report; output:\n%s", out)
	var rep previewRightsReport
	require.NoError(t, json.Unmarshal(raw, &rep), "bad report %s: %s", raw, out)
	if !rep.Supported && rep.Skip == kernelBackendUnavailable {
		if present, evidence := hostKernelSandboxOracle(); present {
			t.Fatalf("the fixture reported %q while the independent host oracle finds a kernel sandbox (%s)", rep.Skip, evidence)
		}
		t.Fatalf("NOT RUN: %s", rep.Skip)
	}

	// A missing answer is a fixture error of its own, never a table value.
	require.NotEmpty(t, rep.Start, "fixture: the preview server's child wrote no report (probe detail: %s)", rep.Detail)

	assert.Equal(t, "ran", rep.Start, "the preview server's child must be able to start an installed program of this workspace")
	assert.Equal(t, "ran", rep.WriteExisting, "the preview server's child must be able to change an installed program's own file")
	assert.Equal(t, "ran", rep.WriteNew, "the preview server's child must be able to create a new file next to the installed programs")
	assert.Equal(t, "ran", rep.WriteCache, "the programs folder's cache stays writable for the preview server's child")
	assert.Equal(t, "denied", rep.OtherFolder, "another workspace's work folder stays closed to the preview server's child")
	assert.Equal(t, "denied", rep.OtherPrograms, "another workspace's programs folder stays closed to the preview server's child")
}
